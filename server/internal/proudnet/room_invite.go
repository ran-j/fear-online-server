package proudnet

import (
	"encoding/binary"
	"fmt"
	"sort"
	"strconv"

	"go-service-template/internal/models"
)

// Inviting lobby players from the room screen, and the lobby's mode/map room
// counter.
//
//	0x8CA8 RequestInviteUserList (empty) -> 0x8D20 [scalar n][Room::InviteUser]...
//	       Room::InviteUser = [u32 id][str name][str clan][Clan::Mark 4 x u16][u8 isClan][u8 level]
//	0x8CA9 RequestInviteRoom [u32 id] -> 0x8D22 [u32 id] / 0x8D23 [u32]; the
//	       invitee gets 0x8D24 SendInviteRoom [Room::Invite]
//	0x8CAA RequestModeMap [u8 mode][u16 map] -> 0x8D27 [u8 mode][u16 map][u16 rooms]
//
// Players outside a room have no room seat id, so the invite id is the low
// 32 bits of the Steam ID (the Steam account id): unique and stable.
const (
	rmiRequestInviteUserList  uint16 = 0x8CA8
	rmiRequestRoomInvite      uint16 = 0x8CA9
	rmiRequestModeMap         uint16 = 0x8CAA
	rmiAnswerInviteUserListOK uint16 = 0x8D20
	rmiAnswerRoomInviteOK     uint16 = 0x8D22
	rmiAnswerRoomInviteFail   uint16 = 0x8D23
	rmiSendRoomInvite         uint16 = 0x8D24
	rmiAnswerModeMapOK        uint16 = 0x8D27
	maxInviteCandidates              = 50
)

func (l *Lobby) registerInvites(server *Server) {
	server.Handle(rmiRequestInviteUserList, l.inviteUserList)
	server.Handle(rmiRequestRoomInvite, l.roomInvite)
	server.Handle(rmiRequestModeMap, l.modeMap)
}

// steamAccountID is the low 32 bits of a 64-bit Steam ID.
func steamAccountID(steamID string) uint32 {
	id, err := strconv.ParseUint(steamID, 10, 64)
	if err != nil {
		return 0
	}
	return uint32(id)
}

// lobbySession is a player's lobby connection: logged in, not a match
// connection, not a dedicated server.
func lobbySession(sessions []*Session) (*Session, models.Player, bool) {
	for _, s := range sessions {
		if sessionInMatch(s) || sessionIsDedi(s) {
			continue
		}
		if player, ok := resolvePlayer(s); ok && player.SteamID != "" {
			return s, player, true
		}
	}
	return nil, models.Player{}, false
}

// inviteCandidates are the players in the inviter's channel who are online
// in the lobby and not already in a room.
func (l *Lobby) inviteCandidates(inviter *Session, self models.Player) []models.Player {
	channel := sessionChannel(inviter)
	var out []models.Player
	for _, steamID := range l.sessions.Online() {
		if steamID == self.SteamID {
			continue
		}
		s, player, ok := lobbySession(l.sessions.Sessions(steamID))
		if !ok || sessionRoom(s) != nil || sessionChannel(s) != channel {
			continue
		}
		out = append(out, player)
		if len(out) == maxInviteCandidates {
			break
		}
	}
	return out
}

func appendInviteUser(dst []byte, player models.Player) []byte {
	dst = appendUint32(dst, steamAccountID(player.SteamID))
	dst = WriteProudString(dst, player.Name)
	dst = WriteProudString(dst, player.ClanName)
	dst = appendClanMark(dst, models.Clan{})
	return append(dst, boolByte(player.ClanName != ""), levelByte(player))
}

func (l *Lobby) inviteUserList(session *Session, _ Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("invite list before authentication")
	}
	candidates := l.inviteCandidates(session, player)
	body := EncodeVarInt(len(candidates))
	for _, candidate := range candidates {
		body = appendInviteUser(body, candidate)
	}
	return session.SendPlain(Message{ID: rmiAnswerInviteUserListOK, Body: body})
}

func (l *Lobby) roomInvite(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	room := sessionRoom(session)
	if !ok || room == nil || len(msg.Body) < 4 {
		return session.SendPlain(Message{ID: rmiAnswerRoomInviteFail, Body: appendUint32(nil, reasonBadState)})
	}
	id := binary.LittleEndian.Uint32(msg.Body)
	for _, candidate := range l.inviteCandidates(session, player) {
		if steamAccountID(candidate.SteamID) != id {
			continue
		}
		l.logger.Info(fmt.Sprintf("lobby: %s invited %s to room %d", player.Name, candidate.Name, room.Number))
		if err := session.SendPlain(Message{ID: rmiAnswerRoomInviteOK, Body: appendUint32(nil, id)}); err != nil {
			return err
		}
		if target, _, ok := lobbySession(l.sessions.Sessions(candidate.SteamID)); ok {
			_ = target.SendPlain(Message{ID: rmiSendRoomInvite, Body: roomInvite(room)})
		}
		return nil
	}
	l.logger.Info(fmt.Sprintf("lobby: %s invited %d, who is not in the lobby", player.Name, id))
	return session.SendPlain(Message{ID: rmiAnswerRoomInviteFail, Body: appendUint32(nil, reasonUserNotFound)})
}

// Quick-join player counts. Room::ModeMap is [u8 mode][u16 map][u16 players]
// where mode is the map's MapMode (GameModes: 5 Team Deathmatch, 2 Demolition,
// ...): the world popup's items are missions keyed by Mission.csv AbleToMode,
// checked with Enum.GameModes.IsScenario / _MapTableMgr.IsValidMode, and it
// matches counts back by (mode, map). DisplayModeIndex (the broad PvP / PvE /
// Ghost tab) never matched them.
// (ZNetwork sub_100CBB90); the quick-join tab hands the count to
// SetPlayerCount(mode, map, players). 0x8D27 AnswerModeMap answers one
// mode/map, 0x8D25 NotifyModeMapList [scalar n][ModeMap...] lists them all
// and 0x8D26 NotifyModeMapInfo [ModeMap] updates one.
const (
	rmiNotifyModeMapList uint16 = 0x8D25
	rmiNotifyModeMapInfo uint16 = 0x8D26
)

type modeMapKey struct {
	mode   uint8
	mapIdx uint16
}

func appendModeMap(dst []byte, key modeMapKey, players int) []byte {
	if players > 0xFFFF {
		players = 0xFFFF
	}
	dst = append(dst, key.mode)
	dst = appendUint16(dst, key.mapIdx)
	return appendUint16(dst, uint16(players))
}

// modeMapCounts is the number of players in rooms per mode and map, with
// every open map listed (at 0 when nobody is playing it).
func (l *Lobby) modeMapCounts() map[modeMapKey]int {
	counts := map[modeMapKey]int{}
	if l.catalog != nil {
		for _, info := range l.catalog.OpenMaps() {
			counts[modeMapKey{uint8(info.MapMode), uint16(info.MapIndex)}] = 0
		}
	}
	if l.rooms != nil {
		for _, room := range l.rooms.List() {
			counts[modeMapKey{uint8(l.mapMode(room)), uint16(room.MapIndex)}] += len(room.Members())
		}
	}
	return counts
}

func modeMapList(counts map[modeMapKey]int) []byte {
	keys := make([]modeMapKey, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].mode != keys[j].mode {
			return keys[i].mode < keys[j].mode
		}
		return keys[i].mapIdx < keys[j].mapIdx
	})
	body := EncodeVarInt(len(keys))
	for _, key := range keys {
		body = appendModeMap(body, key, counts[key])
	}
	return body
}

// modeMap answers the players in rooms with a mode and map (0 = any).
func (l *Lobby) modeMap(session *Session, msg Message) error {
	if len(msg.Body) < 3 {
		return session.SendPlain(Message{ID: rmiAnswerModeMapOK, Body: []byte{0, 0, 0, 0, 0}})
	}
	mode := msg.Body[0]
	mapIndex := binary.LittleEndian.Uint16(msg.Body[1:])
	players := 0
	for key, n := range l.modeMapCounts() {
		if (mode == 0 || key.mode == mode) && (mapIndex == 0 || key.mapIdx == mapIndex) {
			players += n
		}
	}
	return session.SendPlain(Message{ID: rmiAnswerModeMapOK, Body: appendModeMap(nil, modeMapKey{mode, mapIndex}, players)})
}
