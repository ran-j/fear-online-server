package proudnet

import (
	"encoding/binary"
	"fmt"
	"strings"
	"sync"
	"time"

	"go-service-template/internal/models"
)

const (
	rmiRequestRoomCreate uint16 = 0x8CA1
	rmiRequestRoomLeave  uint16 = 0x8CA3

	rmiNotifyOpenMapInfo uint16 = 0x8D2C
	rmiNotifyRoomInfo    uint16 = 0x8D05
	rmiNotifyRoomMapInfo uint16 = 0x8D06
	rmiSendRoomUserList  uint16 = 0x8D0A
	rmiNotifyTeamList    uint16 = 0x8D10
	rmiNotifyRoomLeader  uint16 = 0x8D08
	rmiAnswerRoomCreate  uint16 = 0x8D12
	rmiAnswerRoomLeave   uint16 = 0x8D16

	rmiAnswerRoomJoinOK   uint16 = 0x8D14
	rmiAnswerRoomJoinFail uint16 = 0x8D15
	rmiNotifyRoomUserInfo uint16 = 0x8D0B
	rmiNotifyTeamInfo     uint16 = 0x8D11

	rmiRequestRoomReady uint16 = 0x8CA6
	rmiAnswerRoomReady  uint16 = 0x8D1C
	rmiNotifyStateInfo  uint16 = 0x8D0E

	wireStateWait  uint8 = 0
	wireStateReady uint8 = 2

	// Room states in Room::Info (the lobby list's "playing" flag).
	roomStateWaiting uint8 = 0
	roomStatePlaying uint8 = 1
)

type Room struct {
	mu           sync.RWMutex
	matchStartMu sync.Mutex

	Number   uint16
	Title    string
	Password string
	MapIndex uint32
	MapName  string
	Host     string
	// HostPort is the match host's LithTech port; Dedicated marks a match
	// hosted by a LokiServer rather than the leader's PC.
	HostPort  uint16
	Dedicated bool
	// HostUser is the room user whose PC hosts the running match (0 on a
	// dedicated server).
	HostUser uint32

	MaxUsers         uint8
	DisplayModeIndex uint8
	ObjectiveLimit   uint8
	RoundLimit       uint8

	RoomType     uint8
	Public       bool
	State        uint8
	TeamBalance  bool
	Instruction  bool
	DeathChat    bool
	PerkUse      bool
	ThirdViewUse bool

	LeaderID uint32
	Users    []RoomUser
	Ready    bool
	Round    uint8

	pveStage uint8
	pveRank  uint8
	// pveDown marks seats that died in a PvE match and have not respawned
	// or been revived; finished stops a match being ended twice.
	pveDown  map[uint32]bool
	finished bool

	// ranked marks a room the ranked queue filled; startedAt is when the
	// current match began (used to sanity-check reported kills); kicked are
	// the seats' players the leader removed, who may not come back.
	ranked    bool
	startedAt time.Time
	kicked    map[string]bool

	// Control points: who holds each point since when, and how long each
	// team has held points this match (the objective score of Control
	// Point, which the listen host never reports to the server).
	points map[uint8]pointHold
	held   map[uint8]time.Duration

	// Round modes (Demolition, Run Away): rounds won per team this match,
	// and this round's bomb: the planting team and, once it exploded or was
	// defused, the team that won the round by it.
	roundWins  map[uint8]int
	bombTeam   uint8
	bombWinner uint8
	roundEnded bool

	// Checkpoint restarts (PvE and Run Away): how many times a round has
	// begun this match, when the current one began, and how many wipes in a
	// row came right after a round began.
	roundAttempt uint32
	roundBegan   time.Time
	quickWipes   int

	// Free for All: the lobby's time limit is running for this match, and
	// the limit passed with the lead tied (the next sole leader wins).
	ffaClock    bool
	suddenDeath bool

	// Gun Game (gun_game.go): on for this match, and each player's place
	// on the weapon ladder by room user id (absent = the first weapon).
	gunGame   bool
	koth      kothState
	gunTier   map[uint32]int
	gunLadder []uint32

	// Preserve a team's kills when a player leaves the room mid-match.
	departedKills  [3]int
	departedDeaths int

	// Ghost mode: souls per host seat this match, and the seat crowned
	// Ghost King (0 = nobody).
	// pveRestart: the round was ended by a wipe and is about to begin again.
	pveRestart bool
	ghostSouls map[uint8]int
	ghostKing  uint8

	// Ping samples per player name this match (see match_stats.go).
	pings map[string]*pingStat
	// matchPlayers: Steam IDs of everyone in the running match when it started (rejoins)
	matchPlayers map[string]bool
}

type pointHold struct {
	team  uint8
	since time.Time
}

func (r *Room) NextRound() uint8 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Round == 0 {
		r.Round = 1
	}
	r.roundEnded = false
	r.roundAttempt++
	r.roundBegan = time.Now()
	return r.Round
}

func (r *Room) AddUser(user RoomUser) (RoomUser, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(r.Users) >= int(r.MaxUsers) {
		return RoomUser{}, false
	}
	// A player's room user id is their user index (userIndex), the same
	// number AnswerCheckCredential gave their client. The room screen decides
	// who may press START by comparing that number with the room's leader id,
	// so the two must match.
	highest, taken := uint32(0), false
	want := userIndex(user.SteamID)
	for _, seated := range r.Users {
		if seated.ID > highest {
			highest = seated.ID
		}
		if seated.ID == want {
			taken = true
		}
	}
	if want != 0 && !taken {
		user.ID = want
	} else {
		user.ID = highest + 1
	}
	r.Users = append(r.Users, user)
	return user, true
}

// User indexes. Each account gets a small number at its first login of this
// server run (the same one on every later login), sent to its client in
// AnswerCheckCredential and used as its room user id. They stay small on
// purpose: the user id also travels through NotifyGameStart, whose client
// layout has a u16 the server does not send ([addr][u16][UserKey]); the user
// id's low half lands in that u16 and its high half at the front of the key,
// and the client's echo in RequestGameStart puts them back together. With ids
// under 65536 those bytes are the same as when the match flow was confirmed
// in game (room ids 1..16).
var (
	userIndexMu   sync.Mutex
	userIndexes   = map[string]uint32{}
	nextUserIndex uint32
)

// userIndex is the account's user index (0 for an empty Steam id).
func userIndex(steamID string) uint32 {
	if steamID == "" {
		return 0
	}
	userIndexMu.Lock()
	defer userIndexMu.Unlock()
	if id, ok := userIndexes[steamID]; ok {
		return id
	}
	nextUserIndex++
	if nextUserIndex > 0xFFFF {
		nextUserIndex = 1000 // past the first thousand logins; collisions are only cosmetic
	}
	userIndexes[steamID] = nextUserIndex
	return nextUserIndex
}

func (r *Room) RemoveUser(id uint32) (RoomUser, bool, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for i, user := range r.Users {
		if user.ID != id {
			continue
		}
		if r.State == roomStatePlaying && user.Team >= 1 && user.Team <= 2 {
			r.departedKills[user.Team] += int(user.Score.Kills)
			r.departedDeaths += int(user.Score.Deaths)
		}
		r.Users = append(r.Users[:i:i], r.Users[i+1:]...)
		return user, true, len(r.Users) == 0
	}
	return RoomUser{}, false, len(r.Users) == 0
}

func (r *Room) ToggleReady(userID uint32) (uint8, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for i := range r.Users {
		if r.Users[i].ID != userID {
			continue
		}
		if r.Users[i].WireState == wireStateReady {
			r.Users[i].WireState = wireStateWait
		} else {
			r.Users[i].WireState = wireStateReady
		}
		r.Ready = r.allReadyLocked()
		return r.Users[i].WireState, true
	}
	return wireStateWait, false
}

func (r *Room) allReadyLocked() bool {
	for _, user := range r.Users {
		if user.ID != uint32(r.LeaderID) && user.WireState != wireStateReady {
			return false
		}
	}
	return true
}

// Member finds a seat by the id the room knows it by.
func (r *Room) Member(id uint32) (RoomUser, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, user := range r.Users {
		if user.ID == id {
			return user, true
		}
	}
	return RoomUser{}, false
}

func (r *Room) Members() []RoomUser {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]RoomUser(nil), r.Users...)
}

func (r *Room) NextTeam() uint8 {
	r.mu.RLock()
	defer r.mu.RUnlock()

	first := 0
	for _, user := range r.Users {
		if user.Team == 1 {
			first++
		}
	}
	if first*2 <= len(r.Users) {
		return 1
	}
	return 2
}

func (r *Room) IsFull() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.Users) >= int(r.MaxUsers)
}

type RoomUser struct {
	ID        uint32
	Name      string
	Level     uint8
	Team      uint8
	WireState uint8

	SteamID  string
	ClanName string
	Clan     models.Clan

	Score Score
}

type Score struct {
	Kills   uint16
	Deaths  uint16
	Assists uint16
	// Headshots are kills whose last hit landed on the head.
	Headshots uint16

	// PvE only: enemies killed and the contribution points they were worth.
	AIKills      uint16
	Contribution uint32

	// Pickups are the event dolls picked up (results screen nGetAlmadoll).
	Pickups uint16
}

// RecordPickups credits a player with event items picked up.
func (r *Room) RecordPickups(userID uint32, n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.Users {
		if r.Users[i].ID == userID {
			r.Users[i].Score.Pickups += uint16(n)
		}
	}
}

// RecordHeadshot credits a kill's killer with a headshot.
func (r *Room) RecordHeadshot(killer uint32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.Users {
		if r.Users[i].ID == killer {
			r.Users[i].Score.Headshots++
		}
	}
}

func (r *Room) RecordDeath(killer, victim, assist uint32) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for i := range r.Users {
		switch id := r.Users[i].ID; {
		case id == victim:
			r.Users[i].Score.Deaths++
		case id == killer && killer != victim:
			r.Users[i].Score.Kills++
		case id == assist && assist != 0:
			r.Users[i].Score.Assists++
		}
	}
}

func (r *Room) TeamKills() (team1, team2 int) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	totals := r.departedKills
	for _, user := range r.Users {
		if user.Team >= 1 && user.Team <= 2 {
			totals[user.Team] += int(user.Score.Kills)
		}
	}
	return totals[1], totals[2]
}

func (r *Room) FinishRound() (uint8, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.Round == 0 {
		r.Round = 1
	}
	played := r.Round
	if r.RoundLimit != 0 && played >= r.RoundLimit {
		return played, true
	}
	r.Round = played + 1
	r.quickWipes = 0
	return played, false
}

func (l *Lobby) createRoom(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("room create before authentication")
	}

	room, err := l.parseCreate(msg.Body, player)
	if err != nil {
		return err
	}
	l.rooms.Open(room)
	setSessionRoom(session, room)
	setSessionRoomUser(session, room.Users[0].ID)
	clanPresence(session, rmiClanNotifyJoinRoom, appendUint16(nil, room.Number)...)
	// TODO loggin this flags because idk what they are yet
	l.logger.Info(fmt.Sprintf("lobby: room %d created title=%q map=%s(%d) users=%d/%d password=%t public=%t state=%d",
		room.Number, room.Title, room.MapName, room.MapIndex, len(room.Users), room.MaxUsers, room.Password != "", room.Public, room.State))

	state := []followUp{
		{rmiNotifyOpenMapInfo, openMapInfo(room)},
		{rmiNotifyRoomInfo, roomInfo(room)},
		{rmiNotifyRoomMapInfo, roomMapInfo(room)},
		{rmiSendRoomUserList, roomUserList(room.Members())},
		{rmiNotifyTeamList, teamList(room.Members())},
		{rmiNotifyRoomLeader, appendUint32(nil, room.LeaderID)},
	}
	for _, push := range state {
		if err := session.SendPlain(Message{ID: push.id, Body: push.body}); err != nil {
			return err
		}
	}
	if err := session.SendPlain(Message{ID: rmiAnswerRoomCreate}); err != nil {
		return err
	}
	l.gunGameRoomNotice(session, room)
	l.kothRoomNotice(session, room)
	return nil
}

func (l *Lobby) joinRoom(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("room join before authentication")
	}
	if len(msg.Body) < 2 {
		l.logger.Info(fmt.Sprintf("lobby: malformed room join body=%x", msg.Body))
		return l.refuseJoin(session, reasonWrongRoomNumber)
	}
	number := binary.LittleEndian.Uint16(msg.Body)
	password, _, err := ReadProudString(msg.Body, 2)
	if err != nil {
		l.logger.Info(fmt.Sprintf("lobby: malformed room join body=%x: %v", msg.Body, err))
		return l.refuseJoin(session, reasonWrongRoomNumber)
	}

	room, found := l.rooms.Find(number)
	if !found {
		l.logger.Info(fmt.Sprintf("lobby: %s asked for room %d, which is not open", player.Name, number))
		return l.refuseJoin(session, reasonNoRoom)
	}
	if room.Password != "" && room.Password != password {
		l.logger.Info(fmt.Sprintf("lobby: %s gave the wrong password for room %d", player.Name, number))
		return l.refuseJoin(session, reasonWrongPassword)
	}

	if room.IsBanned(player.SteamID) {
		l.logger.Info(fmt.Sprintf("lobby: %s was kicked from room %d and stays out", player.Name, number))
		return l.refuseJoin(session, reasonCannotJoin)
	}
	if !l.seatPlayer(session, player, room, room.NextTeam()) {
		return l.refuseJoin(session, reasonRoomFull)
	}
	return nil
}

// seatPlayer puts a player into a room's next free seat on team and sends
// them the room state, then tells the room. It reports false if the room is
// full.
func (l *Lobby) seatPlayer(session *Session, player models.Player, room *Room, team uint8) bool {
	if l.singleRoster(room) {
		// The scenario and Soul King wait rooms only list team 1.
		team = pveTeamPlayers
	}
	user, seated := room.AddUser(RoomUser{
		Name:     player.Name,
		Team:     team,
		Level:    levelByte(player),
		SteamID:  player.SteamID,
		ClanName: player.ClanName,
	})
	if !seated {
		l.logger.Info(fmt.Sprintf("lobby: room %d is full, %s stays out", room.Number, player.Name))
		return false
	}
	setSessionRoom(session, room)
	setSessionRoomUser(session, user.ID)
	clanPresence(session, rmiClanNotifyJoinRoom, appendUint16(nil, room.Number)...)
	l.logger.Info(fmt.Sprintf("lobby: %s joined room %d as user %d (%d/%d)", player.Name, room.Number, user.ID, len(room.Members()), room.MaxUsers))

	inMatch := room.InMatch()
	rejoin := inMatch && room.PlayedThisMatch(player.SteamID)
	for _, push := range []followUp{
		{rmiNotifyOpenMapInfo, openMapInfo(room)},
		{rmiNotifyRoomInfo, roomInfoJoin(room, rejoin)},
		{rmiNotifyRoomMapInfo, roomMapInfo(room)},
		{rmiSendRoomUserList, roomUserList(room.Members())},
		{rmiNotifyTeamList, teamList(room.Members())},
		{rmiNotifyRoomLeader, appendUint32(nil, room.LeaderID)},
	} {
		_ = session.SendPlain(Message{ID: push.id, Body: push.body})
	}
	_ = session.SendPlain(Message{ID: rmiAnswerRoomJoinOK})
	if inMatch {
		// The room's match is running: START becomes the join-in-progress button (the client
		// sends RequestGameIntrude). Without this a player joining, or coming back after a drop,
		// only had READY, which does nothing in a running room: the match had to be remade.
		_ = session.SendPlain(Message{ID: rmiNotifyRoomGame, Body: []byte{1}})
		if rejoin {
			l.logger.Info(fmt.Sprintf("lobby: %s is back in room %d during its match: may rejoin it", player.Name, room.Number))
		}
	}
	l.gunGameRoomNotice(session, room)
	l.kothRoomNotice(session, room)

	l.broadcastRoomExcept(room, session, Message{ID: rmiNotifyRoomUserInfo, Body: appendRoomUser(nil, user)})
	l.broadcastRoomExcept(room, session, Message{ID: rmiNotifyTeamInfo, Body: append(appendUint32(nil, user.ID), user.Team)})
	return true
}

func (l *Lobby) refuseJoin(session *Session, reason uint32) error {
	return session.SendPlain(Message{ID: rmiAnswerRoomJoinFail, Body: appendUint32(nil, reason)})
}

func (l *Lobby) leaveRoom(session *Session, _ Message) error {
	if room := sessionRoom(session); room != nil {
		l.cancelRanked(room, "a player left")
		_, _, empty := room.RemoveUser(sessionRoomUser(session))
		if empty {
			l.rooms.Close(room.Number)
			l.logger.Info(fmt.Sprintf("lobby: room %d closed, last player left", room.Number))
		} else {
			setSessionRoom(session, nil)
			l.broadcastRoom(room, Message{ID: rmiSendRoomUserList, Body: roomUserList(room.Members())})
			l.announceLeader(room)
		}
	}
	setSessionRoom(session, nil)
	return session.SendPlain(Message{ID: rmiAnswerRoomLeave})
}

func (l *Lobby) broadcastRoom(room *Room, msg Message) {
	l.broadcastRoomExcept(room, nil, msg)
}

func (l *Lobby) broadcastRoomExcept(room *Room, skip *Session, msg Message) {
	for _, session := range l.sessions.InRoom(room.Number) {
		if session == skip {
			continue
		}
		if err := session.SendPlain(msg); err != nil {
			l.logger.Error(fmt.Sprintf("lobby: push 0x%04x to room %d: %v", msg.ID, room.Number, err))
		}
	}
}

func (l *Lobby) ready(session *Session, _ Message) error {
	room := sessionRoom(session)
	if room == nil {
		return fmt.Errorf("ready without a room")
	}

	userID := sessionRoomUser(session)
	// A player seated in a room whose match is running (back after a drop, or
	// joining one in progress) who is not the leader has READY, not the START
	// that NotifyRoomGame [1] turns into join-in-progress: READY only toggled
	// and they could never get back in (owner, 2026-11-28: "it just keeps
	// showing Ready"). READY there sends them into the match, as the join
	// button does.
	if l.matches != nil && l.matches.isLive(room.Number) && room.Host != "" {
		if _, member := room.Member(userID); member {
			if err := session.SendPlain(Message{ID: rmiAnswerRoomReady}); err != nil {
				return err
			}
			l.logger.Info(fmt.Sprintf("lobby: room %d user %d pressed READY during the room's match: sending them in", room.Number, userID))
			return l.gameIntrude(session, Message{})
		}
	}
	state, seated := room.ToggleReady(userID)
	if !seated {
		return fmt.Errorf("ready from someone not seated in room %d", room.Number)
	}

	if err := session.SendPlain(Message{ID: rmiAnswerRoomReady}); err != nil {
		return err
	}
	l.broadcastRoom(room, Message{
		ID:   rmiNotifyStateInfo,
		Body: append(appendUint32(nil, userID), state),
	})
	l.logger.Info(fmt.Sprintf("lobby: room %d user %d ready=%t (all=%t)", room.Number, userID, state == wireStateReady, room.Ready))
	return nil
}

func (l *Lobby) parseCreate(body []byte, player models.Player) (*Room, error) {
	title, next, err := ReadProudString(body, 0)
	if err != nil {
		return nil, fmt.Errorf("read room title: %w", err)
	}
	password, next, err := ReadProudString(body, next)
	if err != nil {
		return nil, fmt.Errorf("read room password: %w", err)
	}

	fixed := body[next:]
	if len(fixed) < 13 {
		return nil, fmt.Errorf("room create fixed block too short: %d", len(fixed))
	}
	maxUsers := fixed[2]
	if maxUsers == 0 {
		maxUsers = 16
	}

	mapIndex := uint32(binary.LittleEndian.Uint16(fixed[0:2]))
	mapInfo := l.catalog.Maps[mapIndex]
	room := &Room{
		Title:            title,
		Password:         password,
		MapIndex:         mapIndex,
		MapName:          mapInfo.MapName,
		MaxUsers:         maxUsers,
		DisplayModeIndex: mapInfo.DisplayModeIndex,
		RoomType:         fixed[3],
		ObjectiveLimit:   fixed[4],
		RoundLimit:       fixed[5],
	}
	// RequestCreate 0x8CA1 after the two strings (ZNetwork proxy
	// sub_1007B1C0, fed by Send_LOBBY_ROOM_CREATE_EX from the create dialog):
	//	[u16 map][u8 max users][u8 room type][u8 kill limit][u8 rounds]
	//	[u16 creator's ping][u8 team balance][u8 join in progress][u8 dead chat]
	//	[u8 perks][u8 third person]
	// The room type is the dialog's nRoomType (Enum.Room TYPE_NORMAL 1 /
	// TYPE_MATCH 2; GameClient sub_10060670 -> Send_LOBBY_ROOM_CREATE_EX), not
	// the game mode: the mode is the map's (MapInfo DisplayModeIndex). The
	// dialog's team damage option is dropped by ZNetwork and never sent.
	// The room starts waiting and is public unless it has a password.
	room.Public = password == ""
	room.State = roomStateWaiting
	room.TeamBalance = fixed[8] != 0
	room.Instruction = fixed[9] != 0 // join in progress ("bIntrusion")
	room.DeathChat = fixed[10] != 0
	room.PerkUse = fixed[11] != 0
	room.ThirdViewUse = fixed[12] != 0
	if mapInfo.MapMode == mapModeFreeForAll {
		room.MaxUsers = freeForAllMaxUsers
		room.ObjectiveLimit = freeForAllKillLimit
		if gunGameTitle(room.Title) || gunGameMap(room.MapIndex) {
			room.ObjectiveLimit = gunGameSteps // the top bar's goal
		}
		room.RoundLimit = 1
		room.TeamBalance = false
	}
	if mapInfo.MapMode == mapModeGhost {
		if room.MaxUsers > ghostMaxUsers {
			room.MaxUsers = ghostMaxUsers
		}
		room.RoundLimit = 1
		room.TeamBalance = false
	}
	if mapInfo.MapMode == mapModeTeamDeathmatch && (kothTitle(room.Title) || kothMap(room.MapIndex)) {
		room.ObjectiveLimit = kothGoal // the top bar's goal, and the match length (goal / 10 minutes)
	}
	if scenarioRounds(mapInfo) {
		room.RoundLimit = mapInfo.RoundDefault
	}
	leader, seated := room.AddUser(RoomUser{
		Name: player.Name, Team: 1,
		Level: levelByte(player), SteamID: player.SteamID, ClanName: player.ClanName,
	})
	if !seated {
		return nil, fmt.Errorf("room created with no room for its own creator")
	}
	room.LeaderID = leader.ID
	return room, nil
}

func openMapInfo(room *Room) []byte {
	return append(appendUint16(nil, uint16(room.MapIndex)), 1)
}

func roomMapInfo(room *Room) []byte {
	body := appendUint16(nil, uint16(room.MapIndex))
	return append(body, room.DisplayModeIndex, room.RoundLimit, room.ObjectiveLimit)
}

func roomInfo(room *Room) []byte {
	return roomInfoJoin(room, false)
}

// roomInfoJoin is roomInfo with "join in progress" shown on when allowJoin is set: a player who
// dropped out of the running match may go back in even where the room does not let others join.
func roomInfoJoin(room *Room, allowJoin bool) []byte {
	users := room.Members()
	body := appendUint16(nil, room.Number)
	body = WriteProudString(body, room.Title)
	body = WriteProudString(body, room.Password)
	body = WriteProudString(body, room.MapName)
	body = appendUint32(body, room.LeaderID)
	body = append(body, roomMapInfo(room)...)
	return append(body,
		clampByte(len(users)), room.MaxUsers, room.RoomType,
		boolByte(room.Public), room.State,
		boolByte(room.TeamBalance), boolByte(room.Instruction || allowJoin),
		boolByte(room.DeathChat), boolByte(room.PerkUse), boolByte(room.ThirdViewUse),
	)
}

func roomUserList(users []RoomUser) []byte {
	body := EncodeVarInt(len(users))
	for _, user := range users {
		body = appendRoomUser(body, user)
	}
	return body
}

func appendRoomUser(dst []byte, user RoomUser) []byte {
	dst = appendUint32(dst, user.ID)
	dst = WriteProudString(dst, user.Name)
	dst = WriteProudString(dst, user.ClanName)
	dst = appendClanMark(dst, user.Clan)
	return append(dst, user.Level, user.Team, user.WireState, boolByte(user.ClanName != ""))
}

func teamList(users []RoomUser) []byte {
	body := EncodeVarInt(len(users))
	for _, user := range users {
		body = appendUint32(body, user.ID)
		body = append(body, user.Team)
	}
	return body
}

// ResetMatch clears what one match leaves behind (round counter, scores, PvE
// progress) so the room can start another.
func (r *Room) ResetMatch() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.State = roomStatePlaying
	r.Round = 0
	r.pveStage = 0
	r.pveRank = 0
	r.pveDown = nil
	r.finished = false
	r.startedAt = time.Now()
	r.points = nil
	r.held = nil
	r.roundWins = nil
	r.departedKills = [3]int{}
	r.departedDeaths = 0
	r.bombTeam, r.bombWinner = 0, 0
	r.roundEnded = false
	r.roundAttempt, r.roundBegan, r.quickWipes = 0, time.Time{}, 0
	r.ffaClock, r.suddenDeath = false, false
	r.gunGame, r.gunTier, r.gunLadder = false, nil, nil
	r.koth = kothState{}
	r.ghostSouls, r.ghostKing = nil, 0
	r.pveRestart = false
	r.pings = nil
	r.matchPlayers = make(map[string]bool)
	for _, u := range r.Users {
		r.matchPlayers[u.SteamID] = true
	}
	for i := range r.Users {
		r.Users[i].Score = Score{}
	}
}

// PlayedThisMatch reports whether a player was in the room when its running match started:
// someone who dropped out (a crash, a lost connection) and comes back to the room.
func (r *Room) PlayedThisMatch(steamID string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return steamID != "" && r.matchPlayers[steamID]
}

// InMatch: a match has started and has not been finished or broken off.
func (r *Room) InMatch() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.State == roomStatePlaying && !r.finished
}

func (r *Room) MarkPvEStage(stage uint8) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if stage == 0 {
		stage = 1
	}
	if stage > r.pveStage {
		r.pveStage = stage
	}
}

// PvECleared reports whether the PvE mission reported progress this match.
func (r *Room) PvECleared() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.pveStage > 0
}

// RecordAIKill credits a seat with one PvE enemy worth points.
func (r *Room) RecordAIKill(killer uint32, points uint32) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.Users {
		if r.Users[i].ID == killer {
			r.Users[i].Score.AIKills++
			r.Users[i].Score.Contribution += points
			return true
		}
	}
	return false
}

// MatchAge is how long the current match has been running.
func (r *Room) MatchAge() time.Duration {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.startedAt.IsZero() {
		return 0
	}
	return time.Since(r.startedAt)
}

func (r *Room) IsRanked() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.ranked
}

func (r *Room) SetRanked(on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ranked = on
}

// Ban keeps a kicked player out of this room.
func (r *Room) Ban(steamID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.kicked == nil {
		r.kicked = make(map[string]bool)
	}
	r.kicked[steamID] = true
}

func (r *Room) IsBanned(steamID string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.kicked[steamID]
}

// MemberByName finds a seat by character name, ignoring case.
func (r *Room) MemberByName(name string) (RoomUser, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, u := range r.Users {
		if strings.EqualFold(u.Name, name) {
			return u, true
		}
	}
	return RoomUser{}, false
}

// ClampKills caps every seat's kills at what the match length allows: a
// listen host reporting more than one kill per killInterval (plus a small
// allowance) is not trusted. It returns the seats that were cut.
func (r *Room) ClampKills(age time.Duration) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	limit := uint16(age/killInterval) + killAllowance
	var cut []string
	for i := range r.Users {
		if r.Users[i].Score.Kills > limit {
			cut = append(cut, fmt.Sprintf("%s %d>%d", r.Users[i].Name, r.Users[i].Score.Kills, limit))
			r.Users[i].Score.Kills = limit
		}
	}
	return cut
}

const (
	killInterval  = 2 * time.Second
	killAllowance = 10
)

// Occupy actions in RequestOccupy [u8 seat][u8 point][u8 action].
const (
	occupyCaptured    uint8 = 1
	occupyNeutralized uint8 = 2
)

// teamOfSeatLocked finds the team of the seat a match event names. Match
// events number players by seat (1-based position in the user list), which
// is not the room user id once someone has left.
func (r *Room) teamOfSeatLocked(seat uint32) (uint8, bool) {
	if seat >= 1 && int(seat) <= len(r.Users) {
		return r.Users[seat-1].Team, true
	}
	return 0, false
}

// RecordOccupy applies a control point capture or neutralisation.
func (r *Room) RecordOccupy(seat uint32, point, action uint8, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.points == nil {
		r.points = map[uint8]pointHold{}
		r.held = map[uint8]time.Duration{}
	}
	release := func() {
		if h, ok := r.points[point]; ok {
			r.held[h.team] += now.Sub(h.since)
			delete(r.points, point)
		}
	}
	switch action {
	case occupyCaptured:
		team, ok := r.teamOfSeatLocked(seat)
		if !ok {
			return
		}
		if h, held := r.points[point]; held && h.team == team {
			return // every capturing player reports the same capture
		}
		release()
		r.points[point] = pointHold{team: team, since: now}
	case occupyNeutralized:
		release()
	}
}

// ObjectiveHolds is how long each team has held control points up to now.
func (r *Room) ObjectiveHolds(now time.Time) map[uint8]time.Duration {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := map[uint8]time.Duration{}
	for team, d := range r.held {
		out[team] += d
	}
	for _, h := range r.points {
		out[h.team] += now.Sub(h.since)
	}
	return out
}

// SetDown marks a seat as down (dead, not yet respawned or revived) or up.
func (r *Room) SetDown(seat uint32, down bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.roundEnded {
		return
	}
	if r.pveDown == nil {
		r.pveDown = map[uint32]bool{}
	}
	if down {
		r.pveDown[seat] = true
	} else {
		delete(r.pveDown, seat)
	}
}

// AllDown reports whether every listed seat is down (and there is at least one).
func (r *Room) AllDown(seats []uint32) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.allDownLocked(seats)
}

func (r *Room) allDownLocked(seats []uint32) bool {
	if len(seats) == 0 {
		return false
	}
	for _, seat := range seats {
		if !r.pveDown[seat] {
			return false
		}
	}
	return true
}

// StartGunGame turns the match that was just reset into a Gun Game played
// on ladder.
func (r *Room) StartGunGame(ladder []uint32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gunGame, r.gunTier, r.gunLadder = true, map[uint32]int{}, append([]uint32(nil), ladder...)
}

// GunLadder is this match's weapons, first step first.
func (r *Room) GunLadder() []uint32 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]uint32(nil), r.gunLadder...)
}

func (r *Room) GunGame() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.gunGame
}

// GunTier is a player's place on the ladder, from 1.
func (r *Room) GunTier(id uint32) int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if tier := r.gunTier[id]; tier > 0 {
		return tier
	}
	return 1
}

func (r *Room) GunSetTier(id uint32, tier int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gunGame {
		r.gunTier[id] = tier
	}
}

// GunAdvance moves a player up one place and returns the new one.
func (r *Room) GunAdvance(id uint32) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.gunGame {
		return 1
	}
	tier := r.gunTier[id]
	if tier < 1 {
		tier = 1
	}
	r.gunTier[id] = tier + 1
	return tier + 1
}

// GunSetback moves a player down one place; false when already on the first.
func (r *Room) GunSetback(id uint32) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.gunGame || r.gunTier[id] <= 1 {
		return 1, false
	}
	r.gunTier[id]--
	return r.gunTier[id], true
}

// IsDown: dead and not yet respawned (see SetDown).
func (r *Room) IsDown(id uint32) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.pveDown[id]
}

// StartFreeForAllClock claims the match's time limit; only the first caller
// per match gets true.
func (r *Room) StartFreeForAllClock() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.State != roomStatePlaying || r.finished || r.ffaClock {
		return false
	}
	r.ffaClock = true
	return true
}

// StartSuddenDeath marks a Free for All match as past its time limit with
// the lead tied; false if it already was or the match is over.
func (r *Room) StartSuddenDeath() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.State != roomStatePlaying || r.finished || r.suddenDeath {
		return false
	}
	r.suddenDeath = true
	return true
}

func (r *Room) SuddenDeath() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.suddenDeath && r.State == roomStatePlaying && !r.finished
}

// TryFinish claims the match's ending; only the first caller gets true.
func (r *Room) TryFinish() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished {
		return false
	}
	r.finished = true
	return true
}

// SetState sets the room's lobby state (waiting or playing).
func (r *Room) SetState(state uint8) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.State = state
}

// rmiNotifyAllWait (0x8D0F, empty) tells a room every player is back to
// waiting (not ready), as after a match.
const rmiNotifyAllWait uint16 = 0x8D0F

// ClearReady puts every player back to waiting.
func (r *Room) ClearReady() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.Users {
		r.Users[i].WireState = wireStateWait
	}
	r.Ready = false
}
