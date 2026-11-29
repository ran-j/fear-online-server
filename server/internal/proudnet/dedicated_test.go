package proudnet

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"go-service-template/internal/repositories"
	"go-service-template/internal/services"
	"go-service-template/pkg/logger"

	"github.com/stretchr/testify/mock"
)

func TestParseDediAddress(t *testing.T) {
	cases := []struct {
		advertised, remote string
		host               string
		port               uint16
	}{
		{"203.0.113.9", "10.0.0.2", "203.0.113.9", 27888},
		{"203.0.113.9:27901", "10.0.0.2", "203.0.113.9", 27901},
		{"", "10.0.0.2", "10.0.0.2", 27888},
		{"0.0.0.0:27905", "10.0.0.2", "10.0.0.2", 27905},
	}
	for _, c := range cases {
		host, port := parseDediAddress(c.advertised, c.remote, 27888)
		if host != c.host || port != c.port {
			t.Errorf("parseDediAddress(%q) = %s:%d, want %s:%d", c.advertised, host, port, c.host, c.port)
		}
	}
}

func TestDediPoolClaimsAndForgets(t *testing.T) {
	pool := NewDediPool(nil, 27888)
	a, b := &Session{}, &Session{}
	pool.servers = []*dediServer{{session: a, id: 1}, {session: b, id: 2}}
	r1, r2, r3 := &Room{Number: 1}, &Room{Number: 2}, &Room{Number: 3}

	if d, ok := pool.claim(r1); !ok || d.id != 1 {
		t.Fatalf("first claim = %+v %v", d, ok)
	}
	if d, ok := pool.claim(r2); !ok || d.id != 2 {
		t.Fatalf("second claim = %+v %v", d, ok)
	}
	if _, ok := pool.claim(r3); ok {
		t.Fatal("claimed a busy server")
	}
	pool.forget(a)
	if len(pool.servers) != 1 || pool.servers[0].id != 2 {
		t.Fatalf("forget left %+v", pool.servers)
	}
	var nilPool *DediPool
	if _, ok := nilPool.claim(r3); ok || nilPool.Free() != 0 {
		t.Fatal("a nil pool must hand out nothing")
	}
}

func TestPlayersDialTheDedicatedServer(t *testing.T) {
	lobby := NewLobby(nil, nil, services.NewPlayerService(repositories.NewMemoryPlayerRepository(), nil, 0, 0), nil)
	room := &Room{Number: 4, LeaderID: 1, Host: "203.0.113.9", HostPort: 27901, Dedicated: true,
		Users: []RoomUser{{ID: 1, Team: 1}, {ID: 2, Team: 2}}}
	for _, viewer := range []uint32{1, 2} {
		for _, msg := range lobby.matchSnapshot(room, room.Members(), viewer, false) {
			switch msg.ID {
			case rmiNotifyGameInfo:
				if msg.Body[1] != 0 {
					t.Errorf("viewer %d: host seat %d, want 0 (nobody in the room hosts)", viewer, msg.Body[1])
				}
			case rmiNotifyHostServer:
				want := notifyHostServerRow("203.0.113.9", 27901, false, false)
				if !bytes.Equal(msg.Body, want) {
					t.Errorf("viewer %d: host server %x, want %x", viewer, msg.Body, want)
				}
			}
		}
	}
}

type gameStartTestConnection struct{ mailTestConnection }

func (*gameStartTestConnection) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 30003}
}

func TestDedicatedMatchStartAndRestart(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	lobby := NewLobby(log, loadCatalog(t), services.NewPlayerService(repositories.NewMemoryPlayerRepository(), nil, 0, 0), nil)
	lobby.sessions = NewSessionRegistry()
	lobby.dedis = NewDediPool(nil, 27888)
	lobby.dedis.afterFunc = func(time.Duration, func()) {}
	lobby.dedis.servers = []*dediServer{
		{session: &Session{conn: &mailTestConnection{}}, id: 1, addr: "127.0.0.1", port: 27901},
		{session: &Session{conn: &mailTestConnection{}}, id: 2, addr: "127.0.0.1", port: 27902},
	}
	room := &Room{Number: 4, LeaderID: 1, MapIndex: 9522, MapName: "TAM_Mansion", Users: []RoomUser{{ID: 1, Team: 1}}}
	conn := &gameStartTestConnection{}
	leader := &Session{conn: conn, State: &sessionData{room: room, roomUser: 1}}
	lobby.sessions.Bind("leader", leader)

	done := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { done <- lobby.gameStart(leader, Message{}) }()
	}
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if room.HostPort != 27901 || lobby.dedis.Free() != 1 {
		t.Fatalf("start left room on port %d with %d free workers", room.HostPort, lobby.dedis.Free())
	}
	var starts int
	for _, msg := range conn.messages(t) {
		if msg.ID == rmiNotifyGameStart {
			starts++
		}
	}
	if starts != 1 {
		t.Fatalf("sent %d match start messages, want one", starts)
	}

	player := &Session{State: &sessionData{room: room, roomUser: 1, match: true}}
	lobby.matches.join(room.Number, player)
	lobby.leaveMatch(room, player)
	if room.InMatch() || room.State != roomStateWaiting || !lobby.dedis.servers[0].released {
		t.Fatal("last player leaving must reset the room and release the worker")
	}
	var sawGameOver bool
	for _, msg := range conn.messages(t) {
		if msg.ID == rmiNotifyRoomGame && bytes.Equal(msg.Body, []byte{0}) {
			sawGameOver = true
		}
	}
	if !sawGameOver {
		t.Fatal("lobby client still thinks the old match is in progress")
	}
	if err := lobby.gameStart(leader, Message{}); err != nil {
		t.Fatal(err)
	}
	if !room.InMatch() || room.HostPort != 27902 {
		t.Fatalf("same room failed to start on the next worker, host port %d", room.HostPort)
	}
}

func readPlainMessages(t *testing.T, raw []byte) []Message {
	t.Helper()
	frames, _, err := ParseFrames(raw)
	if err != nil {
		t.Fatal(err)
	}
	var out []Message
	for _, f := range frames {
		if len(f.Payload) < 3 || f.Payload[0] != envelopePlain {
			continue
		}
		out = append(out, Message{ID: binary.LittleEndian.Uint16(f.Payload[1:]), Body: f.Payload[3:]})
	}
	return out
}

func TestDedicatedServerGetsTheHostSnapshot(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	lobby := NewLobby(log, nil, services.NewPlayerService(repositories.NewMemoryPlayerRepository(), nil, 0, 0), nil)
	room := &Room{Number: 5, LeaderID: 1, Host: "203.0.113.9", HostPort: 27901, Dedicated: true,
		Users: []RoomUser{{ID: 1, Team: 1}}}
	client, conn := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(2 * time.Second))
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	d := &dediServer{session: &Session{conn: conn}, id: 9, addr: room.Host, port: room.HostPort, room: room}

	go func() {
		lobby.hostOnDedi(room, d)
		conn.Close()
	}()
	raw, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[uint16]bool{}
	for _, msg := range readPlainMessages(t, raw) {
		seen[msg.ID] = true
		switch msg.ID {
		case rmiNotifyGameInfo:
			if msg.Body[0] != 0 || msg.Body[1] != 0 {
				t.Errorf("dedicated server seats %x, want no seat", msg.Body[:2])
			}
		case rmiNotifyHostServer:
			if want := notifyHostServerRow("203.0.113.9", 27901, true, false); !bytes.Equal(msg.Body, want) {
				t.Errorf("host server %x, want %x", msg.Body, want)
			}
		}
	}
	if seen[rmiNotifyTeamEquipList] {
		t.Error("NotifyTeamEquipList before the session starts crashes LokiServer")
	}
	for _, id := range []uint16{rmiNotifyMapInfo, rmiNotifyGameInfo, rmiNotifyGameUserList, rmiNotifyUserEquipList, rmiNotifyHostServer} {
		if !seen[id] {
			t.Errorf("snapshot to the dedicated server lacks 0x%04x", id)
		}
	}
	if !sessionIsDedi(d.session) || sessionRoom(d.session) != room || !sessionInMatch(d.session) {
		t.Error("dedicated session is not bound to the room's match")
	}
	if lobby.matches.isLive(room.Number) {
		t.Error("the dedicated server alone must not make the match live")
	}
	if lobby.matches.players(room.Number) != 0 {
		t.Error("the dedicated server counted as a player")
	}
}

// Two dedicated servers, two rooms: nothing meant for one reaches the other,
// and a server that finished a match cannot touch the room's next one.
func TestDediServersStayApart(t *testing.T) {
	pool := NewDediPool(nil, 27888)
	pool.afterFunc = func(time.Duration, func()) {}
	matches := newMatchSessions()
	registry := NewSessionRegistry()
	r1, r2 := &Room{Number: 1}, &Room{Number: 2}
	d1 := &Session{State: &sessionData{dedi: true, room: r1, match: true}}
	d2 := &Session{State: &sessionData{dedi: true, room: r2, match: true}}
	player := &Session{State: &sessionData{room: r1}}
	registry.Bind("d1", d1)
	registry.Bind("d2", d2)
	registry.Bind("p", player)
	pool.servers = []*dediServer{{session: d1, id: 1, room: r1, port: 27901}, {session: d2, id: 2, room: r2, port: 27902}}
	matches.join(1, d1)
	matches.join(2, d2)

	if in := registry.InRoom(1); len(in) != 1 || in[0] != player {
		t.Fatalf("room broadcasts must reach players only, got %d sessions", len(in))
	}
	if in := matches.in(2); len(in) != 1 || in[0] != d2 {
		t.Fatal("room 2's match must only hold its own server")
	}

	pool.release(r1)
	if sessionRoom(d1) != nil {
		t.Fatal("a released server must stop reporting into its old room")
	}
	if _, ok := pool.claim(&Room{Number: 3}); ok {
		t.Fatal("a released server must not be handed a second match")
	}
	matches.begin(1) // room 1 starts again
	if len(matches.in(1)) != 0 {
		t.Fatal("the room's next match must not include the old server")
	}
	if sessionRoom(d2) != r2 || len(matches.in(2)) != 1 {
		t.Fatal("room 2 must be untouched")
	}
}

func TestDediCrashBreaksOnlyItsLiveMatch(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	lobby := &Lobby{logger: log, matches: newMatchSessions()}
	pool := NewDediPool(nil, 27888)
	pool.afterFunc = func(time.Duration, func()) {}
	lobby.UseDedicated(pool)

	room := &Room{Number: 5, Users: []RoomUser{{ID: 1, SteamID: "a"}}}
	room.ResetMatch()
	room.Dedicated = true
	dedi := &Session{State: &sessionData{dedi: true, room: room, match: true}}
	client, conn := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(2 * time.Second))
	player := &Session{conn: conn, State: &sessionData{room: room, roomUser: 1, match: true}}
	pool.servers = []*dediServer{{session: dedi, id: 1, room: room}}
	lobby.matches.join(room.Number, dedi)
	lobby.matches.join(room.Number, player)

	go func() {
		pool.forget(dedi) // crashed
		conn.Close()
	}()
	raw, _ := io.ReadAll(client)
	msgs := readPlainMessages(t, raw)
	if len(msgs) != 1 || msgs[0].ID != rmiNotifyGameBreak {
		t.Fatalf("players should get NotifyGameBreak, got %+v", msgs)
	}
	if room.InMatch() {
		t.Fatal("the room should be back to waiting")
	}

	// A server leaving after its match ended normally breaks nothing.
	room2 := &Room{Number: 6}
	room2.ResetMatch()
	room2.Dedicated = true
	done := &Session{State: &sessionData{dedi: true, room: room2}}
	pool.servers = []*dediServer{{session: done, id: 2, room: room2}}
	pool.release(room2)
	room2.ResetMatch() // the room has already started its next match elsewhere
	pool.forget(done)
	if !room2.InMatch() {
		t.Fatal("a released server's exit must not break the room's next match")
	}
}
