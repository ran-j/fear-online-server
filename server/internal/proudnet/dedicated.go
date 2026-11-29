package proudnet

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"go-service-template/pkg/logger"
)

// Dedicated match servers (LokiServer.exe from the game's df.arch01). A
// LokiServer connects with ZNetwork's DediStartConnect_EX, which runs the
// normal ProudNet handshake and then sends DediC2S messages:
//
//	0x940D RequestJoin       [str dediIP]  -> 0x943F AnswerJoinSuccess [u32 id]
//	                                          / 0x9440 AnswerJoinFailed [u32]
//	0x940E RequestDisconnect               -> 0x9441 AnswerDisconnectSuccess
//	0x940F RequestJoinPing                 -> 0x9443 AnswerJoinPingSuccess
//
// AnswerDisconnectSuccess makes LokiServer kill its own process (its
// DEDI_DISCONNECT callback); DedicateManager.exe starts a fresh one. Each
// LokiServer therefore hosts one match. As a match host it receives the same
// match snapshot a player host gets and sends the same host reports (round
// begin, deaths, time out, captures) on its own session.
const (
	rmiDediRequestJoin        uint16 = 0x940D
	rmiDediRequestDisconnect  uint16 = 0x940E
	rmiDediRequestJoinPing    uint16 = 0x940F
	rmiDediAnswerJoinOK       uint16 = 0x943F
	rmiDediAnswerJoinFail     uint16 = 0x9440
	rmiDediAnswerDisconnectOK uint16 = 0x9441
	rmiDediAnswerJoinPingOK   uint16 = 0x9443

	// dediReleaseDelay leaves the results screen up before a used
	// LokiServer is told to exit.
	dediReleaseDelay = 15 * time.Second
)

type dediServer struct {
	session *Session
	id      uint32
	addr    string
	port    uint16
	room    *Room
	// released: its match is over and it was told to exit.
	released bool
}

// DediPool tracks connected dedicated servers and which room each hosts.
type DediPool struct {
	mu          sync.Mutex
	logger      logger.Interface
	next        uint32
	servers     []*dediServer
	defaultPort uint16
	afterFunc   func(time.Duration, func())
	// onLost runs when a server goes away (crash, closed connection or its
	// own disconnect request) while still hosting a match.
	onLost func(room *Room, server *Session)
}

// NewDediPool makes a pool; defaultPort is the LithTech port assumed when a
// LokiServer's advertised address carries none (its -port argument).
func NewDediPool(logger logger.Interface, defaultPort uint16) *DediPool {
	if defaultPort == 0 {
		defaultPort = lithTechPort
	}
	return &DediPool{logger: logger, defaultPort: defaultPort, afterFunc: func(d time.Duration, f func()) { time.AfterFunc(d, f) }}
}

// Register hooks the DediC2S messages into the server.
func (p *DediPool) Register(server *Server) {
	server.Handle(rmiDediRequestJoin, p.join)
	server.Handle(rmiDediRequestDisconnect, p.disconnect)
	server.Handle(rmiDediRequestJoinPing, p.joinPing)
	server.OnRelease(p.forget)
}

// parseDediAddress reads RequestJoin's address: "ip" or "ip:port". An empty
// or unspecified IP falls back to the address the connection came from.
func parseDediAddress(advertised, remote string, defaultPort uint16) (string, uint16) {
	host, port := strings.TrimSpace(advertised), defaultPort
	if h, ps, err := net.SplitHostPort(host); err == nil {
		if n, err := strconv.Atoi(ps); err == nil && n > 0 && n < 65536 {
			host, port = h, uint16(n)
		}
	}
	if host == "" || host == "0.0.0.0" {
		host = remote
	}
	return host, port
}

func (p *DediPool) join(session *Session, msg Message) error {
	advertised, _, _ := ReadProudString(msg.Body, 0)
	remote := ""
	if addr, ok := session.conn.RemoteAddr().(*net.TCPAddr); ok {
		remote = addr.IP.String()
	}
	host, port := parseDediAddress(advertised, remote, p.defaultPort)

	p.mu.Lock()
	p.next++
	d := &dediServer{session: session, id: p.next, addr: host, port: port}
	// A server restarted on the same address replaces an idle entry whose
	// connection has not been noticed as closed yet, so players are never
	// sent to an address two entries share.
	kept := p.servers[:0]
	for _, old := range p.servers {
		if old.addr == host && old.port == port && old.session != session {
			if old.room == nil {
				p.log(fmt.Sprintf("dedi: server %d replaced by server %d at %s:%d", old.id, d.id, host, port))
				continue
			}
			p.log(fmt.Sprintf("dedi: WARNING server %d joined at %s:%d, which server %d is still hosting room %d on", d.id, host, port, old.id, old.room.Number))
		}
		kept = append(kept, old)
	}
	p.servers = append(kept, d)
	p.mu.Unlock()
	session.State = &sessionData{dedi: true}

	p.log(fmt.Sprintf("dedi: server %d joined, hosting at %s:%d (advertised %q)", d.id, host, port, advertised))
	return session.SendPlain(Message{ID: rmiDediAnswerJoinOK, Body: appendUint32(nil, d.id)})
}

func (p *DediPool) disconnect(session *Session, _ Message) error {
	p.forget(session)
	return session.SendPlain(Message{ID: rmiDediAnswerDisconnectOK})
}

func (p *DediPool) joinPing(session *Session, msg Message) error {
	return session.SendPlain(Message{ID: rmiDediAnswerJoinPingOK, Body: append([]byte(nil), msg.Body...)})
}

// forget drops a dedicated server whose connection closed.
func (p *DediPool) forget(session *Session) {
	p.mu.Lock()
	var lost []*Room
	kept := p.servers[:0]
	for _, d := range p.servers {
		if d.session == session {
			if d.room != nil && !d.released {
				p.log(fmt.Sprintf("dedi: server %d left while hosting room %d", d.id, d.room.Number))
				lost = append(lost, d.room)
			} else {
				p.log(fmt.Sprintf("dedi: server %d left", d.id))
			}
			continue
		}
		kept = append(kept, d)
	}
	p.servers = kept
	onLost := p.onLost
	p.mu.Unlock()
	if onLost != nil {
		for _, room := range lost {
			onLost(room, session)
		}
	}
}

// claim gives a free dedicated server to room, or reports none is free.
func (p *DediPool) claim(room *Room) (*dediServer, bool) {
	if p == nil {
		return nil, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, d := range p.servers {
		if d.room == nil {
			d.room = room
			return d, true
		}
	}
	return nil, false
}

// Free counts idle dedicated servers.
func (p *DediPool) Free() int {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, d := range p.servers {
		if d.room == nil {
			n++
		}
	}
	return n
}

// release tells the dedicated server hosting room to exit once the results
// screen has had time to show.
func (p *DediPool) release(room *Room) {
	if p == nil {
		return
	}
	p.mu.Lock()
	var d *dediServer
	for _, s := range p.servers {
		if s.room == room && !s.released {
			d = s
		}
	}
	if d != nil {
		d.released = true
	}
	p.mu.Unlock()
	if d == nil {
		return
	}
	// Detach it from the room now: anything it still reports while its
	// results screen shows is ignored rather than applied to the room's next
	// match. It stays claimed (d.room) until its connection closes, so it is
	// never given a second match.
	if data, ok := sessionOf(d.session); ok {
		data.mu.Lock()
		data.room, data.match = nil, false
		data.mu.Unlock()
	}
	p.log(fmt.Sprintf("dedi: server %d done with room %d", d.id, room.Number))
	p.afterFunc(dediReleaseDelay, func() {
		_ = d.session.SendPlain(Message{ID: rmiDediAnswerDisconnectOK})
	})
}

func (p *DediPool) log(s string) {
	if p.logger != nil {
		p.logger.Info(s)
	}
}

func sessionIsDedi(session *Session) bool {
	data, ok := sessionOf(session)
	if !ok {
		return false
	}
	data.mu.RLock()
	defer data.mu.RUnlock()
	return data.dedi
}

// hostOnDedi makes a dedicated server the host of room's match: it joins the
// match (counted as loaded) and gets the snapshot a player host would, with
// no player seat and the host flag set.
func (l *Lobby) hostOnDedi(room *Room, d *dediServer) {
	d.session.State = &sessionData{dedi: true, room: room, match: true}
	l.matches.join(room.Number, d.session)
	l.matches.markReady(d.session)
	for _, out := range l.matchSnapshot(room, room.Members(), 0, false) {
		switch out.ID {
		case rmiNotifyTeamEquipList:
			// On a dedicated server ZNetwork's 0x921F handler always calls
			// the TEAM_CHANGE host callback, which GameServer.dll only
			// registers once NotifyHostServer has started the session: sent
			// first, it calls a null pointer and LokiServer crashes. The
			// list is empty anyway.
			continue
		case rmiNotifyGameInfo:
			out.Body = append([]byte(nil), out.Body...)
			out.Body[0] = 0 // the dedicated server holds no seat
		case rmiNotifyMapInfo:
			if room.GunGame() && len(out.Body) > 4 {
				// [u16 map][u8 mode][u8 rounds][u8 kill limit]...
				out.Body = append([]byte(nil), out.Body...)
				out.Body[4] = gunGameHostKillLimit
			}
		case rmiNotifyHostServer:
			out.Body = notifyHostServerRow(room.Host, room.HostPort, true, false)
		}
		if err := d.session.SendPlain(out); err != nil {
			l.logger.Error(fmt.Sprintf("dedi: snapshot to server %d for room %d: %v", d.id, room.Number, err))
			return
		}
	}
	l.logger.Info(fmt.Sprintf("dedi: server %d hosts room %d (%s)", d.id, room.Number, room.MapName))
}
