package proudnet

import (
	"encoding/binary"
	"fmt"
	"sync"
	"time"

	"go-service-template/internal/models"
	"go-service-template/internal/services"
)

const (
	rmiAnswerConnectServer  uint16 = 0x9025
	rmiRequestMatchStart    uint16 = 0x9089
	rmiAnswerMatchStartOK   uint16 = 0x9232
	rmiAnswerMatchStartFail uint16 = 0x9233

	rmiNotifyMapInfo          uint16 = 0x9219
	rmiNotifyGameInfo         uint16 = 0x921A
	rmiNotifyInGameItem       uint16 = 0x921B
	rmiNotifyGameUserList     uint16 = 0x921D
	rmiNotifyUserFunctionList uint16 = 0x9225

	userKeyBytes = 21
	guidBytes    = 16
)

type matchSeat struct {
	ticket uint16
	userID uint32
}

type matchTickets struct {
	mu     sync.Mutex
	next   uint16
	bySeat map[matchSeat]*Room
}

func newMatchTickets() *matchTickets {
	return &matchTickets{bySeat: make(map[matchSeat]*Room)}
}

// issue reserves a place in a match and returns the id to advertise.
func (t *matchTickets) issue(room *Room, userID uint32) uint16 {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.next++
	t.bySeat[matchSeat{ticket: t.next, userID: userID}] = room
	return t.next
}

func (t *matchTickets) redeem(ticket uint16, userID uint32) (*Room, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	room, ok := t.bySeat[matchSeat{ticket: ticket, userID: userID}]
	return room, ok
}

func (l *Lobby) connectServer(session *Session, _ Message) error {
	l.logger.Info("game: client reports its game connection is up")
	return nil
}

func (l *Lobby) matchStart(session *Session, msg Message) error {
	if len(msg.Body) < userKeyBytes {
		l.logger.Info(fmt.Sprintf("game: match start too short body=%x", msg.Body))
		return session.SendPlain(Message{ID: rmiAnswerMatchStartFail, Body: appendUint32(nil, reasonBadState)})
	}

	userID := binary.LittleEndian.Uint32(msg.Body[0:4])
	ticket := binary.LittleEndian.Uint16(msg.Body[5:7])
	room, ok := l.tickets.redeem(ticket, userID)
	if !ok {
		l.logger.Info(fmt.Sprintf("game: no match waiting for ticket %d seat %d (body=%x)", ticket, userID, msg.Body))
		return session.SendPlain(Message{ID: rmiAnswerMatchStartFail, Body: appendUint32(nil, reasonCannotJoin)})
	}

	seat, seated := room.Member(userID)
	if !seated {
		l.logger.Info(fmt.Sprintf("game: room %d no longer seats user %d", room.Number, userID))
		return session.SendPlain(Message{ID: rmiAnswerMatchStartFail, Body: appendUint32(nil, reasonCannotJoin)})
	}
	users := room.Members()
	player := l.loadSeat(seat)
	room.matchStartMu.Lock()
	if !room.InMatch() {
		room.matchStartMu.Unlock()
		return session.SendPlain(Message{ID: rmiAnswerMatchStartFail, Body: appendUint32(nil, reasonCannotJoin)})
	}
	bindMatchSession(session, player, room, userID, seatIndex(users, userID))
	intrude := l.matches.isLive(room.Number)
	l.matches.join(room.Number, session)
	room.matchStartMu.Unlock()

	l.logger.Info(fmt.Sprintf("game: room %d user %d joined the match on %s, %d in the snapshot",
		room.Number, userID, room.MapName, len(users)))

	for _, out := range l.matchSnapshot(room, users, userID, intrude) {
		if err := session.SendPlain(out); err != nil {
			return err
		}
	}
	if intrude {
		// Players already in the match learn about the newcomer
		// (NotifyUserInfo 0x921E, one Game::User row).
		row := appendGameUser(nil, seatIndex(users, userID), seat, l.gradeOfUser(seat))
		kit := l.defuseKitRow(seatIndex(users, userID), seat)
		for _, other := range l.matches.in(room.Number) {
			if other == session {
				continue
			}
			if !sessionIsDedi(other) {
				_ = other.SendPlain(Message{ID: rmiNotifyGameUserInfo, Body: row})
			}
			if kit != nil { // only the host keeps it
				_ = other.SendPlain(Message{ID: rmiNotifyUserFunctionInfo, Body: kit})
			}
		}
	}
	// The original snapshot reaches the client while its multiplayer player
	// manager is still being constructed.  In that window it silently drops
	// GameUserList, leaving normal PvP modes with an empty Tab roster and no
	// names for the kill feed.  A second list immediately after the start ACK
	// is processed after the manager is ready.  It also keeps every player in
	// sync when somebody joins a live match.
	if err := session.SendPlain(Message{ID: rmiAnswerMatchStartOK}); err != nil {
		return err
	}
	l.refreshMatchRoster(room)
	return nil
}

func (l *Lobby) refreshMatchRoster(room *Room) {
	l.tellMatchPlayers(room, Message{
		ID:   rmiNotifyGameUserList,
		Body: gameUserList(l.shownUsers(room, room.Members()), l.gradeOfUser),
	})
}

func bindMatchSession(session *Session, player models.Player, room *Room, userID uint32, seat uint8) {
	session.State = &sessionData{player: player, room: room, roomUser: userID, wireSeat: seat, match: true}
}

func (l *Lobby) loadSeat(seat RoomUser) models.Player {
	ctx, cancel := context5s()
	defer cancel()

	accounts, err := l.players.FindMany(ctx, []string{seat.SteamID})
	if err != nil {
		l.logger.Error(fmt.Sprintf("game: load account of %s: %v", seat.Name, err))
		return models.Player{}
	}
	return accounts[seat.SteamID]
}

func (l *Lobby) matchSnapshot(room *Room, users []RoomUser, viewer uint32, intrude bool) []Message {
	viewerSeat, _ := room.Member(viewer)
	// With a dedicated server nobody in the room hosts: host seat 0 makes
	// every client dial the LokiServer.
	hostSeat := seatIndex(users, room.LeaderID)
	isHost := viewer == room.LeaderID && !intrude
	hostPort := room.HostPort
	if hostPort == 0 {
		hostPort = lithTechPort
	}
	if room.Dedicated {
		hostSeat, isHost = 0, false
	}
	equipList := EncodeVarInt(len(users))
	for index, user := range users {
		// viewer 0 is the dedicated server (hostOnDedi).
		equip := l.gunGameEquip(room, user.ID, l.pvpSafe(room, l.matchEquip(uint8(index+1), user)), viewer == 0)
		equipList = append(equipList, l.ghostEquip(room, equip, viewer == 0).row()...)
	}

	out := []Message{
		{ID: rmiNotifyMapInfo, Body: matchMapInfo(room)},
		{ID: rmiNotifyGameInfo, Body: []byte{seatIndex(users, viewer), hostSeat, viewerSeat.Team, viewerSeat.Team}},
		{ID: rmiNotifyInGameItem, Body: l.inGameItemRow()},
		{ID: rmiNotifyGameUserList, Body: gameUserList(l.shownUsers(room, users), l.gradeOfUser)},
		{ID: rmiNotifyTeamEquipList, Body: EncodeVarInt(0)},
		{ID: rmiNotifyUserEquipList, Body: equipList},
		{ID: rmiNotifyUserFunctionList, Body: l.userFunctionList(users)},
	}
	// Someone joining a running Demolition match gets the score so far.
	if intrude && l.mapMode(room) == mapModeDemolition {
		wins := room.RoundWins()
		out = append(out, Message{ID: rmiNotifyTeamScore, Body: teamScoreRow(wins[1], wins[2])})
	}
	return append(out, Message{ID: rmiNotifyHostServer, Body: notifyHostServerRow(room.Host, hostPort, isHost, intrude)})
}

// matchMapInfo builds 0x9219: the room's MapInfo, then one byte that the
// host's GameServer.dll keeps as pServerHostData->m_MyRoom.m_bPerk (host
// data +767). When it is 0 the host refuses every psionic activation.
func matchMapInfo(room *Room) []byte {
	return append(roomMapInfo(room), boolByte(room.PerkUse))
}

// inGameItemRow builds NotifyInGameItem 0x921B, the match's event drop:
// [u32 item][u8 drop chance %][u8 max drops][u8 min players]. ZNetwork
// copies it to host data +812/+816/+818/+820; on every death in its item
// modes the host (GameServer sub_101D3E00) drops the item when at least
// min players are in, fewer than max have dropped and a 1..100 roll is under
// the chance. Picking it up comes back as RequestUserItem (see userItem).
// All zero turns drops off.
func (l *Lobby) inGameItemRow() []byte {
	d := l.eventDrop
	body := appendUint32(nil, d.Item)
	return append(body, d.Chance, d.Max, d.MinPlayers)
}

// EventDrop is the item event dolls drop as in matches.
type EventDrop struct {
	Item       uint32 // GameItem index (0 = no drops)
	Chance     uint8  // percent per death
	Max        uint8  // per match
	MinPlayers uint8
}

// DefaultEventDrop drops Christmas Dolls: one in five deaths, up to 20 a
// match, from the first player.
var DefaultEventDrop = EventDrop{Item: 48500302, Chance: 20, Max: 20, MinPlayers: 1}

// UseEventDrop sets the match event drop.
func (l *Lobby) UseEventDrop(d EventDrop) { l.eventDrop = d }

func (l *Lobby) matchEquip(index uint8, user RoomUser) gameUserEquip {
	return buildUserEquip(index, l.loadSeat(user), user.Team, l.catalog)
}

// gameUserList is varint(count) then each seat as Common::Standard::Game::User.
// rmiNotifyGameUserInfo (0x921E) is one Game::User row, for a player who
// joined a running match.
const rmiNotifyGameUserInfo uint16 = 0x921E

func gameUserList(users []RoomUser, grade func(RoomUser) uint8) []byte {
	body := EncodeVarInt(len(users))
	for index, user := range users {
		g := userGradeNormal
		if grade != nil {
			g = grade(user)
		}
		body = appendGameUser(body, uint8(index+1), user, g)
	}
	return body
}

// appendGameUser writes one Game::User (ZNetwork reader sub_100CD050, stored
// by sub_100A59A0 in the game user record):
//
//	[u8 seat][str name][str clan][Clan::Mark][u8 isClan][u8 team][score]
//	[u8 grade -> record +0xF40: the results screen's nUserGrade and the
//	    player's own in-match MyUserGrade; 2..5 kept, else normal]
//	[u8 -> record +0xFA4, not read]
func appendGameUser(dst []byte, seat uint8, user RoomUser, grade uint8) []byte {
	dst = append(dst, seat)
	dst = WriteProudString(dst, user.Name)
	dst = WriteProudString(dst, user.ClanName)
	dst = appendClanMark(dst, user.Clan)
	dst = append(dst, boolByte(user.ClanName != ""), user.Team)
	dst = appendGameUserScore(dst, user.Score)
	return append(dst, grade, 0)
}

// gradeOfUser is a seat's account grade for its match row.
func (l *Lobby) gradeOfUser(user RoomUser) uint8 {
	if l == nil || l.gradeOf == nil {
		return userGradeNormal
	}
	return l.gradeOf(models.Player{SteamID: user.SteamID, Name: user.Name})
}

func appendGameUserScore(dst []byte, score Score) []byte {
	// The last counter reaches ChangePlayerScored's nAssistNum via
	// ZNetwork's game user record +0xFBC. No value is tracked for slot 3.
	for _, counter := range []uint16{score.Kills, score.Deaths, 0, score.Assists} {
		dst = appendUint16(dst, counter)
	}
	return dst
}

const (
	rmiRequestLoadPercent     uint16 = 0x908B
	rmiRequestLoadComplete    uint16 = 0x908C
	rmiAnswerLoadPercentOK    uint16 = 0x9236
	rmiAnswerLoadCompleteOK   uint16 = 0x9238
	rmiNotifyLoadPercent      uint16 = 0x922F
	rmiNotifyUserLoadComplete uint16 = 0x9230
	rmiNotifyLoadComplete     uint16 = 0x9231
	rmiRequestRoomGameLeave   uint16 = 0x9027
	rmiRequestGameLeave       uint16 = 0x90A2
)

type matchSessions struct {
	mu     sync.Mutex
	byRoom map[uint16][]*Session
	loaded map[*Session]bool
	live   map[uint16]bool // every player loaded at least once: late joiners intrude
	ids    map[uint16]string
	serial uint64
}

func newMatchSessions() *matchSessions {
	return &matchSessions{byRoom: make(map[uint16][]*Session), loaded: make(map[*Session]bool), live: make(map[uint16]bool), ids: make(map[uint16]string)}
}

// begin gives a room's new match an id for the audit log.
func (m *matchSessions) begin(room uint16) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.serial++
	id := fmt.Sprintf("%s-%d-%d", time.Now().UTC().Format("20060102T150405"), room, m.serial)
	m.ids[room] = id
	// A new match starts with nobody in it: connections left over from the
	// room's previous match (a dedicated server still showing results, or a
	// closed room whose number was reused) must not get this one's messages.
	for _, s := range m.byRoom[room] {
		delete(m.loaded, s)
	}
	delete(m.byRoom, room)
	delete(m.live, room)
	return id
}

// id is the room's current match id, or "" outside a match.
func (m *matchSessions) id(room uint16) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ids[room]
}

// isLive reports whether a room's match is already being played.
func (m *matchSessions) isLive(room uint16) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.live[room]
}

// end forgets that a room's match is running.
func (m *matchSessions) end(room uint16) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.live, room)
}

func (m *matchSessions) join(room uint16, session *Session) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.byRoom[room] = append(m.byRoom[room], session)
}

func (m *matchSessions) in(room uint16) []*Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]*Session(nil), m.byRoom[room]...)
}

// markReady counts a session as loaded without deciding the match is live
// (a dedicated server is ready before any player arrives).
func (m *matchSessions) markReady(session *Session) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loaded[session] = true
}

// forget drops a closed connection from every match.
func (m *matchSessions) forget(session *Session) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.loaded, session)
	for room, members := range m.byRoom {
		rest := members[:0]
		for _, member := range members {
			if member != session {
				rest = append(rest, member)
			}
		}
		if len(rest) == 0 {
			delete(m.byRoom, room)
			delete(m.live, room)
			continue
		}
		m.byRoom[room] = rest
	}
}

// players counts the non-dedicated sessions in a room's match.
func (m *matchSessions) players(room uint16) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, member := range m.byRoom[room] {
		if !sessionIsDedi(member) {
			n++
		}
	}
	return n
}

// markLoaded records one arrival and reports whether the match is now complete.
func (m *matchSessions) markLoaded(room uint16, session *Session) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loaded[session] = true
	for _, member := range m.byRoom[room] {
		if !m.loaded[member] {
			return false
		}
	}
	m.live[room] = true
	return true
}

// completeIfLoaded is markLoaded's check without an arrival: when somebody
// leaves a match that is still loading, the players left may all be in
// already. It reports whether that just made the match live.
func (m *matchSessions) completeIfLoaded(room uint16) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.live[room] {
		return false
	}
	players := 0
	for _, member := range m.byRoom[room] {
		if !m.loaded[member] {
			return false
		}
		if !sessionIsDedi(member) {
			players++
		}
	}
	if players == 0 {
		return false
	}
	m.live[room] = true
	return true
}

// stillLoading lists the players of a match that is not live yet who have
// not reported their load complete.
func (m *matchSessions) stillLoading(room uint16) []*Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.live[room] {
		return nil
	}
	var out []*Session
	for _, member := range m.byRoom[room] {
		if !m.loaded[member] && !sessionIsDedi(member) {
			out = append(out, member)
		}
	}
	return out
}

func (m *matchSessions) has(room uint16, session *Session) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, member := range m.byRoom[room] {
		if member == session {
			return true
		}
	}
	return false
}

func (m *matchSessions) leave(room uint16, session *Session) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.loaded, session)

	members := m.byRoom[room]
	rest := members[:0]
	for _, member := range members {
		if member != session {
			rest = append(rest, member)
		}
	}
	if len(rest) == 0 {
		delete(m.byRoom, room)
		delete(m.live, room)
	} else {
		m.byRoom[room] = rest
	}
	return len(rest) < len(members)
}

// loadPercent relays one player's progress bar to the rest of the match.
func (l *Lobby) loadPercent(session *Session, msg Message) error {
	room := sessionRoom(session)
	if room == nil || len(msg.Body) < 1 {
		return nil
	}

	if err := session.SendPlain(Message{ID: rmiAnswerLoadPercentOK}); err != nil {
		return err
	}
	if sessionIsDedi(session) {
		return nil
	}
	seat := seatIndex(room.Members(), sessionRoomUser(session))
	l.tellMatch(room, Message{ID: rmiNotifyLoadPercent, Body: []byte{seat, msg.Body[0]}})
	return nil
}

func (l *Lobby) loadComplete(session *Session, _ Message) error {
	room := sessionRoom(session)
	if room == nil {
		return nil
	}

	if err := session.SendPlain(Message{ID: rmiAnswerLoadCompleteOK}); err != nil {
		return err
	}
	if sessionIsDedi(session) {
		return nil
	}
	seat := seatIndex(room.Members(), sessionRoomUser(session))
	l.tellMatch(room, Message{ID: rmiNotifyUserLoadComplete, Body: []byte{seat}})

	if l.matches.isLive(room.Number) {
		l.matches.markLoaded(room.Number, session)
		l.logger.Info(fmt.Sprintf("game: room %d late joiner loaded", room.Number))
		if room.Koth() {
			team1, team2 := room.KothPoints()
			l.tellMatch(room, Message{ID: rmiNotifyTeamScore, Body: teamScoreRow(team1, team2)})
		} else if l.mapMode(room) == mapModeTeamDeathmatch {
			// The host rebroadcasts the score to the newly loaded client.
			l.tellMatch(room, Message{ID: rmiNotifyTeamScore, Body: teamScoreRow(room.TeamKills())})
		}
		return session.SendPlain(Message{ID: rmiNotifyLoadComplete})
	}
	if l.matches.markLoaded(room.Number, session) {
		l.logger.Info(fmt.Sprintf("game: room %d fully loaded, the match is on", room.Number))
		l.tellMatch(room, Message{ID: rmiNotifyLoadComplete})
	}
	return nil
}

// NotifyLeave (0x922E) [u8 seat][u8 0] tells everyone still in the match,
// host included, that a seat left: ZNetwork drops the seat from its game
// user lists and fires the host's HOST_GAME_LEAVE callback, so the host's
// GameServer removes the player. 0x9027 RequestRoomGameLeave is answered
// with 0x9059 AnswerLeaveSuccess.
const (
	rmiNotifyLeave           uint16 = 0x922E
	rmiAnswerRoomGameLeaveOK uint16 = 0x9059
)

func (l *Lobby) matchLeave(session *Session, msg Message) error {
	room := sessionRoom(session)
	if room == nil {
		return nil
	}
	if msg.ID == rmiRequestRoomGameLeave {
		_ = session.SendPlain(Message{ID: rmiAnswerRoomGameLeaveOK})
	}
	if !l.matches.has(room.Number, session) {
		return nil // the client sends both leave requests; the first one did it
	}
	l.logger.Info(fmt.Sprintf("game: room %d user %d left the match", room.Number, sessionRoomUser(session)))
	l.leaveMatchHow(room, session, "quit")
	return nil
}

// matchLoadLimit is how long a match waits for its slowest player's load.
// After it the players still loading are taken out of the match (their match
// connection is closed, which sends their client back to the lobby) and the
// rest begin.
const matchLoadLimit = 150 * time.Second

func (l *Lobby) watchMatchLoad(room *Room, matchID string) {
	l.later(matchLoadLimit, "match load watchdog", func() {
		if l.matches.id(room.Number) != matchID || !room.InMatch() {
			return
		}
		for _, straggler := range l.matches.stillLoading(room.Number) {
			l.logger.Info(fmt.Sprintf("game: room %d user %d did not finish loading in %s, dropped from the match",
				room.Number, sessionRoomUser(straggler), matchLoadLimit))
			l.leaveMatchHow(room, straggler, "load timeout")
			straggler.Close()
		}
	})
}

// leaveMatch takes a session out of its room's match and tells the others;
// without a leave request first, the player dropped out.
func (l *Lobby) leaveMatch(room *Room, session *Session) {
	l.leaveMatchHow(room, session, "dropped")
}

func (l *Lobby) leaveMatchHow(room *Room, session *Session, how string) {
	seat := uint8(0)
	if player, ok := resolvePlayer(session); ok && !sessionIsDedi(session) {
		// Match seats stay fixed even when the lobby compacts its member list.
		seat = sessionWireSeat(session)
		if seat == 0 {
			for i, user := range room.Members() {
				if user.SteamID == player.SteamID {
					seat = uint8(i + 1)
					break
				}
			}
		}
	}
	hostLeft := !room.Dedicated && room.HostUser != 0 && sessionRoomUser(session) == room.HostUser &&
		!sessionIsDedi(session) && room.InMatch()
	if !l.matches.leave(room.Number, session) {
		return
	}
	l.auditMatchLeave(room, session, how)
	if hostLeft {
		l.breakMatch(room, "its host left")
		return
	}
	if seat != 0 {
		l.tellMatch(room, Message{ID: rmiNotifyLeave, Body: []byte{seat, 0}})
	}
	if room.Dedicated && l.matches.players(room.Number) == 0 {
		l.endEmptyDedicatedMatch(room)
		return
	}
	// The match was waiting for this player's load: the others, all in
	// already, would sit on the loading screen for good.
	if l.matches.completeIfLoaded(room.Number) {
		l.logger.Info(fmt.Sprintf("game: room %d fully loaded once a loading player was gone, the match is on", room.Number))
		l.tellMatch(room, Message{ID: rmiNotifyLoadComplete})
	}
	if l.usesScenarioRoster(room) {
		l.checkScenarioDefeat(room) // the leaver may have been the last one standing
	}
}

func (l *Lobby) endEmptyDedicatedMatch(room *Room) {
	room.matchStartMu.Lock()
	defer room.matchStartMu.Unlock()
	if l.matches.players(room.Number) != 0 || !room.TryFinish() {
		return
	}
	// Everyone left before the match ended: no results, so record it here
	// (otherwise the audit file shows a start with no end).
	l.logger.Info(fmt.Sprintf("game: room %d match abandoned, every player left", room.Number))
	l.audit.log("match_abandon", map[string]interface{}{"match": l.matches.id(room.Number), "room": room.Number,
		"map": room.MapIndex, "seconds": int(room.MatchAge().Seconds()), "pings": l.logMatchPings(room)})
	l.matches.end(room.Number)
	l.dedis.release(room)
	l.resetRoomAfterMatch(room)
}

// NotifyGameBreak 0x922D (empty; ZNetwork sub_100A4EB0) aborts the match on
// the client: game state 6, and it leaves the game the way it does when the
// host connection is lost. Sent when the match's host goes away (the player
// whose PC hosts it leaves, or its dedicated server crashes or disconnects),
// since nobody else can carry on in it.
const rmiNotifyGameBreak uint16 = 0x922D

// breakMatch ends a match whose listen host has gone: no results or rewards,
// everyone back in the room, not ready.
func (l *Lobby) breakMatch(room *Room, why string) {
	if !room.TryFinish() {
		return
	}
	l.logger.Info(fmt.Sprintf("game: room %d match broken off, %s", room.Number, why))
	l.audit.log("match_break", map[string]interface{}{"match": l.matches.id(room.Number), "room": room.Number,
		"map": room.MapIndex, "seconds": int(room.MatchAge().Seconds()), "reason": why, "pings": l.logMatchPings(room)})
	l.tellMatch(room, Message{ID: rmiNotifyGameBreak})
	l.matches.end(room.Number)
	l.resetRoomAfterMatch(room)
}

func (l *Lobby) resetRoomAfterMatch(room *Room) {
	room.SetRanked(false)
	room.SetState(roomStateWaiting)
	l.tellRoomGameOver(room)
	room.ClearReady()
	l.broadcastRoom(room, Message{ID: rmiNotifyAllWait})
	for _, member := range l.sessions.InRoom(room.Number) {
		clanPresence(member, rmiClanNotifyGameEnd)
	}
}

// A client has separate lobby and match connections. If the lobby closes
// first, notify the match host before the lobby drops the seat from the room.
func (l *Lobby) releaseMatchSession(session *Session) {
	if room := sessionRoom(session); room != nil {
		if sessionInMatch(session) {
			l.leaveMatch(room, session)
		} else if user := sessionRoomUser(session); user != 0 {
			for _, member := range l.matches.in(room.Number) {
				if !sessionIsDedi(member) && sessionRoom(member) == room && sessionRoomUser(member) == user {
					l.leaveMatch(room, member)
					member.Close()
				}
			}
		}
	}
	l.matches.forget(session)
}

func (l *Lobby) tellMatch(room *Room, msg Message) {
	for _, member := range l.matches.in(room.Number) {
		if err := member.SendPlain(msg); err != nil {
			l.logger.Error(fmt.Sprintf("game: push 0x%04x to room %d: %v", msg.ID, room.Number, err))
		}
	}
}

func (l *Lobby) tellMatchPlayers(room *Room, msg Message) {
	for _, member := range l.matches.in(room.Number) {
		if !sessionIsDedi(member) {
			if err := member.SendPlain(msg); err != nil {
				l.logger.Error(fmt.Sprintf("game: push 0x%04x to players in room %d: %v", msg.ID, room.Number, err))
			}
		}
	}
}

func seatIndex(users []RoomUser, userID uint32) uint8 {
	for index, user := range users {
		if user.ID == userID {
			return uint8(index + 1)
		}
	}
	return 1
}

const (
	rmiRequestTimeStart     uint16 = 0x908D
	rmiRequestBeginRound    uint16 = 0x908E
	rmiAnswerTimeStartOK    uint16 = 0x923A
	rmiAnswerBeginRoundOK   uint16 = 0x923C
	rmiAnswerBeginRoundFail uint16 = 0x923D
	rmiNotifyRoundBegin     uint16 = 0x922A
)

func (l *Lobby) timeStart(session *Session, _ Message) error {
	return session.SendPlain(Message{ID: rmiAnswerTimeStartOK})
}

func (l *Lobby) beginRound(session *Session, _ Message) error {
	room := sessionRoom(session)
	if room == nil {
		return session.SendPlain(Message{ID: rmiAnswerBeginRoundFail, Body: appendUint32(nil, reasonNotInGame)})
	}
	mode := l.mapMode(room)
	scenario := l.isPvE(room)
	if scenario && !room.InMatch() {
		return session.SendPlain(Message{ID: rmiAnswerBeginRoundFail, Body: appendUint32(nil, reasonNotInGame)})
	}
	if (scenario || mode == mapModeDemolition || mode == mapModeRunaway) && !isMatchHost(session, room) {
		return session.SendPlain(Message{ID: rmiAnswerBeginRoundFail, Body: appendUint32(nil, reasonNotHost)})
	}

	if err := session.SendPlain(Message{ID: rmiAnswerBeginRoundOK}); err != nil {
		return err
	}
	round := room.NextRound()
	l.logger.Info(fmt.Sprintf("game: room %d round %d begins", room.Number, round))
	l.tellMatch(room, Message{ID: rmiNotifyRoundBegin, Body: []byte{round}})
	if room.takeRestart() && room.Dedicated {
		l.kothTellDedi(room, dediCmdRestartFade, round)
	}
	if room.Koth() {
		l.kothBegin(room)
	}
	if mode == mapModeFreeForAll {
		l.startFreeForAllClock(room)
		if room.GunGame() {
			l.gunGameStart(room)
		}
	}
	return nil
}

func isMatchHost(session *Session, room *Room) bool {
	if room.Dedicated {
		return sessionIsDedi(session)
	}
	return room.HostUser != 0 && sessionInMatch(session) && room.HostUser == sessionRoomUser(session)
}

// Game::UserFunction [u8 seat][u8 flag]: NotifyUserFunctionList 0x9225 (in
// the match snapshot) and NotifyUserFunctionInfo 0x9226 (one seat) set a flag
// in the host's game user record (ZNetwork sub_100A67A0, host user +15).
// GameServer's respawn (sub_10163050) hands a player with it set the
// 5_Equip_Cutter: the Defuse Kit item, in Demolition.
const rmiNotifyUserFunctionInfo uint16 = 0x9226

func (l *Lobby) userFunctionList(users []RoomUser) []byte {
	if l.players == nil {
		return EncodeVarInt(0)
	}
	ids := make([]string, 0, len(users))
	for _, user := range users {
		if user.SteamID != "" {
			ids = append(ids, user.SteamID)
		}
	}
	ctx, cancel := context5s()
	defer cancel()
	accounts, err := l.players.FindMany(ctx, ids)
	if err != nil {
		l.logger.Error(fmt.Sprintf("game: load accounts for the function list: %v", err))
		return EncodeVarInt(0)
	}
	var rows []byte
	n := 0
	now := time.Now()
	for index, user := range users {
		if player, ok := accounts[user.SteamID]; ok && l.players.HasActiveRecord(player, services.DefuseKitRecord, now) {
			rows = append(rows, uint8(index+1), 1)
			n++
		}
	}
	return append(EncodeVarInt(n), rows...)
}

// defuseKitRow is the seat's UserFunction row when the player owns an
// unexpired Defuse Kit, nil otherwise.
func (l *Lobby) defuseKitRow(seat uint8, user RoomUser) []byte {
	if l.players == nil || user.SteamID == "" {
		return nil
	}
	player := l.loadSeat(user)
	if !l.players.HasActiveRecord(player, services.DefuseKitRecord, time.Now()) {
		return nil
	}
	return []byte{seat, 1}
}
