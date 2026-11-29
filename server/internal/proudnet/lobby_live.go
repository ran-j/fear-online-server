package proudnet

import (
	"bytes"
	"encoding/binary"
	"time"

	"go-service-template/internal/models"
)

// Live lobby. Players in the lobby see rooms and other lobby players change
// as it happens instead of only on refresh:
//
//	0x8B1B NotifyRoomInfo      [Room::Info] (same row as SendRoomList)
//	0x8B21 DeleteRoom          [u16 room]
//	0x8B2B NotifyLobbyUserInfo [Lobby::User]
//	0x8B2C DeleteLobbyUser     [u32 id]
//	0x8B2A SendLobbyUserList   [scalar n][Lobby::User]...
//
// Lobby::User = [u32 id][str name][Clan::Mark 4 x u16][u8 isClan][u8 level];
// the id is the Steam account id, as in the room invite list.
//
// Rather than hooking every place a room or player changes, a loop compares
// the current state with what was last announced once a second.
const (
	rmiLobbyNotifyRoomInfo uint16 = 0x8B1B
	rmiDeleteRoom          uint16 = 0x8B21
	rmiNotifyLobbyUserInfo uint16 = 0x8B2B
	rmiDeleteLobbyUser     uint16 = 0x8B2C
	lobbyBroadcastInterval        = time.Second
)

// lobbyFeed is what the lobby was last told.
type lobbyFeed struct {
	rooms    map[uint16][]byte
	users    map[uint32][]byte
	modeMaps map[modeMapKey]int
}

func appendLobbyUser(dst []byte, player models.Player) []byte {
	dst = appendUint32(dst, steamAccountID(player.SteamID))
	dst = WriteProudString(dst, player.Name)
	dst = appendClanMark(dst, models.Clan{})
	return append(dst, boolByte(player.ClanName != ""), levelByte(player))
}

// lobbyWatchers are the lobby connections outside any room: the players
// looking at the room and user lists.
func (l *Lobby) lobbyWatchers() []*Session {
	var out []*Session
	if l.sessions == nil {
		return nil
	}
	for _, steamID := range l.sessions.Online() {
		for _, s := range l.sessions.Sessions(steamID) {
			if data, ok := sessionOf(s); ok && data.lobby && !sessionInMatch(s) && sessionRoom(s) == nil {
				out = append(out, s)
			}
		}
	}
	return out
}

// lobbyUsers are the players in the lobby, keyed by their lobby user id.
func (l *Lobby) lobbyUsers() map[uint32]models.Player {
	out := map[uint32]models.Player{}
	for _, s := range l.lobbyWatchers() {
		if player, ok := resolvePlayer(s); ok {
			out[steamAccountID(player.SteamID)] = player
		}
	}
	return out
}

func (l *Lobby) userList(session *Session, _ Message) error {
	if err := session.SendPlain(Message{ID: rmiAnswerLobbyUserList}); err != nil {
		return err
	}
	self, _ := resolvePlayer(session)
	var rows []byte
	n := 0
	for _, player := range l.lobbyUsers() {
		if player.SteamID == self.SteamID {
			continue
		}
		rows = appendLobbyUser(rows, player)
		n++
	}
	return session.SendPlain(Message{ID: rmiSendLobbyUserList, Body: append(EncodeVarInt(n), rows...)})
}

// broadcastLobby sends the changes since the last call to every lobby watcher.
func (l *Lobby) broadcastLobby(feed *lobbyFeed) {
	if feed.rooms == nil {
		feed.rooms, feed.users = map[uint16][]byte{}, map[uint32][]byte{}
	}
	var out []Message
	type userMsg struct {
		id  uint32
		msg Message
	}
	var userOut []userMsg

	rooms := map[uint16][]byte{}
	if l.rooms != nil {
		for _, room := range l.rooms.List() {
			rooms[room.Number] = roomInfo(room)
		}
	}
	for number, row := range rooms {
		if old, ok := feed.rooms[number]; !ok || !bytes.Equal(old, row) {
			out = append(out, Message{ID: rmiLobbyNotifyRoomInfo, Body: row})
		}
	}
	for number := range feed.rooms {
		if _, ok := rooms[number]; !ok {
			out = append(out, Message{ID: rmiDeleteRoom, Body: appendUint16(nil, number)})
		}
	}
	feed.rooms = rooms

	users := map[uint32][]byte{}
	for id, player := range l.lobbyUsers() {
		users[id] = appendLobbyUser(nil, player)
	}
	for id, row := range users {
		if old, ok := feed.users[id]; !ok || !bytes.Equal(old, row) {
			userOut = append(userOut, userMsg{id, Message{ID: rmiNotifyLobbyUserInfo, Body: row}})
		}
	}
	for id := range feed.users {
		if _, ok := users[id]; !ok {
			userOut = append(userOut, userMsg{id, Message{ID: rmiDeleteLobbyUser, Body: appendUint32(nil, id)}})
		}
	}
	feed.users = users

	counts := l.modeMapCounts()
	for key, n := range counts {
		if old, ok := feed.modeMaps[key]; !ok || old != n {
			out = append(out, Message{ID: rmiNotifyModeMapInfo, Body: appendModeMap(nil, key, n)})
		}
	}
	feed.modeMaps = counts

	if len(out) == 0 && len(userOut) == 0 {
		return
	}
	for _, s := range l.lobbyWatchers() {
		self, _ := resolvePlayer(s)
		me := steamAccountID(self.SteamID)
		for _, msg := range out {
			_ = s.SendPlain(msg)
		}
		for _, u := range userOut {
			if u.id != me {
				_ = s.SendPlain(u.msg)
			}
		}
	}
}

func (l *Lobby) lobbyBroadcastLoop() {
	feed := &lobbyFeed{}
	ticker := time.NewTicker(lobbyBroadcastInterval)
	defer ticker.Stop()
	for range ticker.C {
		safely(l.logger, "lobby feed", func() { l.broadcastLobby(feed) })
	}
}

// RequestRefreshRoomList 0x8AB3 is [scalar n][u16 room]...: the rooms the
// client is showing. The answer is AnswerRefreshRoomListSuccess 0x8B2F, then
// for each shown room its current NotifyRoomInfo or a DeleteRoom when it has
// closed, and a NotifyRoomInfo for every room the client does not have yet.
// (It used to get the plain room list answer 0x8B18, which a refresh does not
// wait for.)
const rmiAnswerRefreshRoomListOK uint16 = 0x8B2F

func (l *Lobby) refreshRoomList(session *Session, msg Message) error {
	if err := session.SendPlain(Message{ID: rmiAnswerRefreshRoomListOK}); err != nil {
		return err
	}
	shown := map[uint16]bool{}
	if n, off, err := DecodeVarInt(msg.Body, 0); err == nil && n >= 0 && n < 1000 {
		for i := 0; i < n && off+2 <= len(msg.Body); i++ {
			shown[binary.LittleEndian.Uint16(msg.Body[off:])] = true
			off += 2
		}
	}
	current := map[uint16]*Room{}
	if l.rooms != nil {
		for _, room := range l.rooms.List() {
			current[room.Number] = room
		}
	}
	for number := range shown {
		if _, open := current[number]; !open {
			if err := session.SendPlain(Message{ID: rmiDeleteRoom, Body: appendUint16(nil, number)}); err != nil {
				return err
			}
		}
	}
	for _, room := range current {
		if err := session.SendPlain(Message{ID: rmiLobbyNotifyRoomInfo, Body: roomInfo(room)}); err != nil {
			return err
		}
	}
	return nil
}
