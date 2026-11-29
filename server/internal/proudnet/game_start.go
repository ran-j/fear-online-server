package proudnet

import (
	"encoding/binary"
	"fmt"
	"net"
	"strings"
)

const (
	rmiRequestGameStart    uint16 = 0x8CA7
	rmiAnswerGameStartOK   uint16 = 0x8D1E
	rmiAnswerGameStartFail uint16 = 0x8D1F
	rmiNotifyGameStart     uint16 = 0x9057
	rmiNotifyHostServer    uint16 = 0x921C
	rmiNotifyRoomGame      uint16 = 0x8D09

	lithTechPort uint16 = 27889
	userKeyKind  uint8  = 1
)

func notifyGameStartRow(host string, port uint16, userID uint32, ticket uint16) []byte {
	body := WriteProudString(nil, host)
	body = appendUint16(body, port)
	body = appendUint32(body, userID)
	body = append(body, userKeyKind)

	key := make([]byte, guidBytes)
	binary.LittleEndian.PutUint16(key, ticket)
	return append(body, key...)
}

// notifyHostServerRow builds 0x921C. ZNetwork's stub (sub_100A3750 in the
// 2014-12-09 Steam build) unmarshals the address and then four bytes:
//
//	isHost   -> manager+0x350; when 1 the host seat is set to our own seat
//	bIntrude -> handed to the On_GAME_START / On_HOST_GAME_START callbacks
//	intrude  -> host data +3788; GameClient's game-start handler dials the
//	            LithTech address instead of hosting whenever this is non-zero
//	reserved -> host data +3789
//
// Sending only the first two leaves the last two as stack garbage, which made
// every client (host included) dial 127.0.0.1:27889 and wait forever.
func notifyHostServerRow(host string, port uint16, isHost, intrude bool) []byte {
	body := WriteProudString(nil, host)
	body = appendUint16(body, port)
	return append(body, boolByte(isHost), boolByte(intrude), boolByte(intrude), 0)
}

func (l *Lobby) gameStart(session *Session, _ Message) error {
	room := sessionRoom(session)
	if room == nil {
		l.logger.Info("lobby: game start without a room")
		return session.SendPlain(Message{ID: rmiAnswerGameStartFail, Body: appendUint32(nil, reasonNotInGame)})
	}
	if sessionRoomUser(session) != room.LeaderID {
		l.logger.Info(fmt.Sprintf("lobby: room %d start refused, only the leader starts", room.Number))
		return session.SendPlain(Message{ID: rmiAnswerGameStartFail, Body: appendUint32(nil, reasonNotHost)})
	}
	return l.beginMatch(session, room)
}

func (l *Lobby) beginMatch(leader *Session, room *Room) error {
	room.matchStartMu.Lock()
	defer room.matchStartMu.Unlock()
	if room.InMatch() {
		// The first request already sent the start response and connection info.
		return nil
	}

	host, ok := hostAddress(leader)
	if !ok {
		l.logger.Error(fmt.Sprintf("lobby: room %d has no usable host address", room.Number))
		return leader.SendPlain(Message{ID: rmiAnswerGameStartFail, Body: appendUint32(nil, reasonHostFailed)})
	}
	if missing := l.chargePvETickets(room); len(missing) > 0 {
		l.logger.Info(fmt.Sprintf("lobby: room %d PvE start refused, no Operation Plan: %v", room.Number, missing))
		l.broadcastRoom(room, Message{ID: rmiNotifyChat, Body: noticeRow("PvE needs an Operation Plan ticket. Missing: " + strings.Join(missing, ", "))})
		return leader.SendPlain(Message{ID: rmiAnswerGameStartFail, Body: appendUint32(nil, reasonNoOperationPlan)})
	}
	room.Host, room.HostPort, room.Dedicated = host, lithTechPort, false
	room.HostUser = sessionRoomUser(leader)
	dedi, onDedi := l.dedis.claim(room)
	if onDedi {
		room.Host, room.HostPort, room.Dedicated = dedi.addr, dedi.port, true
		room.HostUser = 0
		host = dedi.addr
	}
	room.ResetMatch()
	if l.wantsGunGame(room) {
		ladder := newGunGameLadder(gunGameRandom)
		room.StartGunGame(ladder)
		l.logger.Info(fmt.Sprintf("lobby: room %d plays Gun Game, ladder %v", room.Number, ladder))
	}
	if l.wantsKoth(room) {
		if room.Dedicated {
			room.StartKoth()
			l.logger.Info(fmt.Sprintf("lobby: room %d plays King of the Hill", room.Number))
		} else {
			l.logger.Info(fmt.Sprintf("lobby: room %d asked for King of the Hill but has no dedicated server, plain Team Deathmatch", room.Number))
		}
	}
	l.queue.remove(room.Number)
	matchID := l.matches.begin(room.Number)
	l.watchMatchLoad(room, matchID)
	names := []string{}
	for _, u := range room.Members() {
		names = append(names, u.Name)
	}
	l.audit.log("match_start", map[string]interface{}{"match": matchID, "room": room.Number, "map": room.MapIndex,
		"host": host, "players": names, "ranked": room.IsRanked()})

	l.broadcastRoom(room, Message{ID: rmiNotifyRoomGame, Body: []byte{1}})
	l.logger.Info(fmt.Sprintf("lobby: room %d starting %s, host %s:%d (dedicated %t), game server %s:%d",
		room.Number, room.MapName, room.Host, room.HostPort, room.Dedicated, l.gameHost, l.gamePort))
	if onDedi {
		l.hostOnDedi(room, dedi)
	}

	for _, member := range l.sessions.InRoom(room.Number) {
		clanPresence(member, rmiClanNotifyGameStart)
		seat := sessionRoomUser(member)
		ticket := l.tickets.issue(room, seat)
		if err := member.SendPlain(Message{ID: rmiAnswerGameStartOK}); err != nil {
			l.logger.Error(fmt.Sprintf("lobby: start ack for room %d: %v", room.Number, err))
			continue
		}
		if err := member.SendPlain(Message{
			ID:   rmiNotifyGameStart,
			Body: notifyGameStartRow(l.gameHost, l.gamePort, seat, ticket),
		}); err != nil {
			l.logger.Error(fmt.Sprintf("lobby: game start for room %d: %v", room.Number, err))
		}
	}
	return nil
}

func hostAddress(session *Session) (string, bool) {
	addr, ok := session.conn.RemoteAddr().(*net.TCPAddr)
	if !ok || addr.IP == nil {
		return "", false
	}
	return addr.IP.String(), true
}

// tellRoomGameOver clears the room's "game in progress" flag on every client
// in it. NotifyRoomGame 0x8D09 [u8] sets user +1085 (ZNetwork sub_10087300),
// which the room screen reads as m_bIsPlaying: while it is set, START becomes
// a join-in-progress button ("Unable to join" and disabled when the room does
// not allow it). The match start sets it to 1 and the client only clears it
// itself when leaving the room, so without this everyone back from a match
// was left with a dead START button.
func (l *Lobby) tellRoomGameOver(room *Room) {
	l.broadcastRoom(room, Message{ID: rmiNotifyRoomGame, Body: []byte{0}})
}
