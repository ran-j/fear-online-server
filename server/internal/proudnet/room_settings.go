package proudnet

import (
	"encoding/binary"
	"fmt"

	"go-service-template/internal/catalog"
)

// Room controls the stock client can send. ZNetwork's exports for leader kick
// (Send_GM_KICK_USER) and GM notices are empty stubs in the 2014-12-09 Steam
// build, so the only in-room controls are settings and team change.
//
//	0x8CA4 RequestSetting    [title][password][u16 map][u8 maxUsers][u8 room type]
//	                         [u8 kills][u8 rounds][u8 team balance][u8 join in
//	                         progress][u8 dead chat][u8 perks][u8 third person]
//	                         -> 0x8D18 / 0x8D19 [u32]
//
// Verified against the sender: the room options dialog's
// Multiplayer.RoomMapOptionChange (GameClient sub_1005E880) ->
// Send_ROOM_DETAIL_SETTING_EX, same order as room create. The dialog calls the
// type byte "nWeaponLimit" but passes Enum.Room TYPE_MATCH / TYPE_NORMAL, and
// its team kill option is dropped by ZNetwork. The room's state is the
// server's own (waiting / playing) and public follows the password, as at
// create; the settings used to read them from the join-in-progress and dead
// chat bytes.
//
//	0x8CA5 RequestTeamChange [u8 team]                    -> 0x8D1A / 0x8D1B [u32]
//
// The settings layout comes from Send_ROOM_DETAIL_SETTING_EX, which shares its
// argument list with Send_LOBBY_ROOM_CREATE_EX (minus one create-only byte), so
// each byte means what the same argument means in room create.
const (
	rmiRequestRoomSetting uint16 = 0x8CA4
	rmiRequestTeamChange  uint16 = 0x8CA5

	rmiAnswerRoomSettingOK   uint16 = 0x8D18
	rmiAnswerRoomSettingFail uint16 = 0x8D19
	rmiAnswerTeamChangeOK    uint16 = 0x8D1A
	rmiAnswerTeamChangeFail  uint16 = 0x8D1B

	roomSettingFixedLen = 11
)

type roomSetting struct {
	Title, Password  string
	MapIndex         uint32
	MaxUsers         uint8
	DisplayModeIndex uint8 // from the map, not the request
	ScenarioRoster   bool
	SplitTeams       bool // the room leaves a one-team (PvE) roster for a mode with two teams
	RoomType         uint8
	ObjectiveLimit   uint8
	RoundLimit       uint8
	TeamBalance      bool
	Instruction      bool
	DeathChat        bool
	PerkUse          bool
	ThirdViewUse     bool
}

func parseRoomSetting(body []byte) (roomSetting, error) {
	title, next, err := ReadProudString(body, 0)
	if err != nil {
		return roomSetting{}, fmt.Errorf("read title: %w", err)
	}
	password, next, err := ReadProudString(body, next)
	if err != nil {
		return roomSetting{}, fmt.Errorf("read password: %w", err)
	}
	fixed := body[next:]
	if len(fixed) < roomSettingFixedLen {
		return roomSetting{}, fmt.Errorf("fixed block too short: %d", len(fixed))
	}
	return roomSetting{
		Title:          title,
		Password:       password,
		MapIndex:       uint32(binary.LittleEndian.Uint16(fixed[0:2])),
		MaxUsers:       fixed[2],
		RoomType:       fixed[3],
		ObjectiveLimit: fixed[4],
		RoundLimit:     fixed[5],
		TeamBalance:    fixed[6] != 0,
		Instruction:    fixed[7] != 0,
		DeathChat:      fixed[8] != 0,
		PerkUse:        fixed[9] != 0,
		ThirdViewUse:   fixed[10] != 0,
	}, nil
}

// Apply changes the room in place. Max users never drops below the players
// already seated.
func (r *Room) Apply(s roomSetting, mapName string) (teamsChanged bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.Title, r.Password = s.Title, s.Password
	r.MapIndex, r.MapName = s.MapIndex, mapName
	maxUsers := s.MaxUsers
	if maxUsers == 0 {
		maxUsers = r.MaxUsers
	}
	if int(maxUsers) < len(r.Users) {
		maxUsers = clampByte(len(r.Users))
	}
	r.MaxUsers = maxUsers
	r.DisplayModeIndex = s.DisplayModeIndex
	r.RoomType = s.RoomType
	r.ObjectiveLimit = s.ObjectiveLimit
	r.RoundLimit = s.RoundLimit
	r.Public = s.Password == ""
	r.TeamBalance = s.TeamBalance
	r.Instruction = s.Instruction
	r.DeathChat = s.DeathChat
	r.PerkUse = s.PerkUse
	r.ThirdViewUse = s.ThirdViewUse
	if s.ScenarioRoster {
		for i := range r.Users {
			if r.Users[i].Team != pveTeamPlayers {
				r.Users[i].Team = pveTeamPlayers
				teamsChanged = true
			}
		}
	} else if s.SplitTeams {
		// Everybody sat on the players' team: deal them out again, in seat
		// order, as joining one by one would have.
		for i := range r.Users {
			team := uint8(1 + i%2)
			if r.Users[i].Team != team {
				r.Users[i].Team = team
				teamsChanged = true
			}
		}
	}
	return teamsChanged
}

// SetTeam moves a seat to team 1 or 2. With team balance on, a move that would
// leave the target team two or more players ahead is refused.
func (r *Room) SetTeam(id uint32, team uint8) bool {
	if team != 1 && team != 2 {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	seat := -1
	counts := map[uint8]int{}
	for i, user := range r.Users {
		counts[user.Team]++
		if user.ID == id {
			seat = i
		}
	}
	if seat < 0 {
		return false
	}
	if r.Users[seat].Team == team {
		return true
	}
	if from := r.Users[seat].Team; r.TeamBalance && (from == 1 || from == 2) {
		if (counts[team]+1)-(counts[from]-1) >= 2 {
			return false
		}
	}
	r.Users[seat].Team = team
	return true
}

// HandOff makes the longest-seated remaining player leader when the current
// leader is gone. It reports the new leader and whether anything changed.
func (r *Room) HandOff() (uint32, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, user := range r.Users {
		if user.ID == r.LeaderID {
			return r.LeaderID, false
		}
	}
	if len(r.Users) == 0 {
		return 0, false
	}
	r.LeaderID = r.Users[0].ID
	return r.LeaderID, true
}

func (l *Lobby) roomSetting(session *Session, msg Message) error {
	room := sessionRoom(session)
	if room == nil {
		return session.SendPlain(Message{ID: rmiAnswerRoomSettingFail, Body: appendUint32(nil, reasonNotInGame)})
	}
	l.logger.Info(fmt.Sprintf("lobby: room %d setting body=%x", room.Number, msg.Body))
	if sessionRoomUser(session) != room.LeaderID {
		l.logger.Info(fmt.Sprintf("lobby: room %d setting refused, only the leader changes it", room.Number))
		return session.SendPlain(Message{ID: rmiAnswerRoomSettingFail, Body: appendUint32(nil, reasonNotHost)})
	}
	setting, err := parseRoomSetting(msg.Body)
	if err != nil {
		l.logger.Info(fmt.Sprintf("lobby: room %d malformed setting: %v", room.Number, err))
		return failWith(session, rmiAnswerRoomSettingFail, err)
	}
	info, known := l.catalog.Maps[setting.MapIndex]
	if !known {
		l.logger.Info(fmt.Sprintf("lobby: room %d setting names unknown map %d", room.Number, setting.MapIndex))
		return session.SendPlain(Message{ID: rmiAnswerRoomSettingFail, Body: appendUint32(nil, reasonBadMap)})
	}
	setting.DisplayModeIndex = info.DisplayModeIndex
	setting.ScenarioRoster = info.MapMode == mapModeRunaway || info.MapMode == mapModeGhost || (info.PlayPvE && !info.PlayNormal)
	if scenarioRounds(info) {
		setting.RoundLimit = info.RoundDefault
	}
	if info.MapMode == mapModeFreeForAll {
		if len(room.Members()) > freeForAllMaxUsers {
			return session.SendPlain(Message{ID: rmiAnswerRoomSettingFail, Body: appendUint32(nil, reasonRoomFull)})
		}
		setting.MaxUsers = freeForAllMaxUsers
		setting.ObjectiveLimit = freeForAllKillLimit
		if gunGameTitle(setting.Title) || gunGameMap(setting.MapIndex) {
			setting.ObjectiveLimit = gunGameSteps
		}
		setting.RoundLimit = 1
		setting.TeamBalance = false
	}
	if info.MapMode == mapModeGhost {
		if len(room.Members()) > ghostMaxUsers {
			return session.SendPlain(Message{ID: rmiAnswerRoomSettingFail, Body: appendUint32(nil, reasonRoomFull)})
		}
		if setting.MaxUsers > ghostMaxUsers {
			setting.MaxUsers = ghostMaxUsers
		}
		setting.RoundLimit = 1
		setting.TeamBalance = false
	}
	if info.MapMode == mapModeTeamDeathmatch && (kothTitle(setting.Title) || kothMap(setting.MapIndex)) {
		setting.ObjectiveLimit = kothGoal
	}
	// The leader may pick another mode from inside the room (the options
	// dialog lists them all, OutGame.WaitRoom.ChangeRoomOptionPopup): the map
	// entry carries the mode, so only the roster needs care.
	wasScenario, wasGunGame, wasKoth := l.singleRoster(room), l.wantsGunGame(room), l.wantsKoth(room)
	setting.SplitTeams = wasScenario && !setting.ScenarioRoster
	teamsChanged := room.Apply(setting, info.MapName)
	l.logger.Info(fmt.Sprintf("lobby: room %d now title=%q map=%s(%d) max=%d type=%d rounds=%d objective=%d balance=%t join=%t deadchat=%t perks=%t 3rd=%t",
		room.Number, setting.Title, info.MapName, setting.MapIndex, room.MaxUsers, setting.RoomType,
		setting.RoundLimit, setting.ObjectiveLimit, setting.TeamBalance, setting.Instruction, setting.DeathChat, setting.PerkUse, setting.ThirdViewUse))

	if err := session.SendPlain(Message{ID: rmiAnswerRoomSettingOK}); err != nil {
		return err
	}
	l.broadcastRoom(room, Message{ID: rmiNotifyOpenMapInfo, Body: openMapInfo(room)})
	l.broadcastRoom(room, Message{ID: rmiNotifyRoomInfo, Body: roomInfo(room)})
	l.broadcastRoom(room, Message{ID: rmiNotifyRoomMapInfo, Body: roomMapInfo(room)})
	if teamsChanged {
		l.broadcastRoom(room, Message{ID: rmiNotifyTeamList, Body: teamList(room.Members())})
	}
	// A mode with rules of its own, newly chosen: tell everybody in the room.
	if !wasGunGame && l.wantsGunGame(room) || !wasKoth && l.wantsKoth(room) {
		for _, member := range l.sessions.InRoom(room.Number) {
			l.gunGameRoomNotice(member, room)
			l.kothRoomNotice(member, room)
		}
	}
	return nil
}

func (l *Lobby) teamChange(session *Session, msg Message) error {
	room := sessionRoom(session)
	if room == nil || len(msg.Body) < 1 {
		return session.SendPlain(Message{ID: rmiAnswerTeamChangeFail, Body: appendUint32(nil, reasonNotInGame)})
	}
	id, team := sessionRoomUser(session), msg.Body[0]
	if l.mapMode(room) == mapModeFreeForAll {
		return session.SendPlain(Message{ID: rmiAnswerTeamChangeFail, Body: appendUint32(nil, reasonNotWaiting)})
	}
	if l.singleRoster(room) && team != pveTeamPlayers {
		return session.SendPlain(Message{ID: rmiAnswerTeamChangeFail, Body: appendUint32(nil, reasonNotWaiting)})
	}
	if !room.SetTeam(id, team) {
		l.logger.Info(fmt.Sprintf("lobby: room %d user %d refused a move to team %d", room.Number, id, team))
		return session.SendPlain(Message{ID: rmiAnswerTeamChangeFail, Body: appendUint32(nil, reasonNotWaiting)})
	}
	l.logger.Info(fmt.Sprintf("lobby: room %d user %d moved to team %d", room.Number, id, team))
	if err := session.SendPlain(Message{ID: rmiAnswerTeamChangeOK}); err != nil {
		return err
	}
	l.broadcastRoom(room, Message{ID: rmiNotifyTeamInfo, Body: append(appendUint32(nil, id), team)})
	return nil
}

// announceLeader tells a room who leads it after the previous leader left.
func (l *Lobby) announceLeader(room *Room) {
	leader, changed := room.HandOff()
	if !changed {
		return
	}
	l.logger.Info(fmt.Sprintf("lobby: room %d leadership passes to user %d", room.Number, leader))
	l.broadcastRoom(room, Message{ID: rmiNotifyRoomLeader, Body: appendUint32(nil, leader)})
}

// scenarioRounds reports whether a map's round count is the level's own: a
// round is one checkpoint to the next, so the room cannot choose it. Scenario
// maps, and Run Away: Fire Storm has five rounds (MapInfo Round 5), but the
// create dialog sent 4 and every match ended at the fourth safe zone, before
// the level's last stretch and its ending (found 2026-11-28; the level has a
// fifth zone T_TR05, Trigger35 and outro.sm, which ends the last round).
func scenarioRounds(info catalog.MapInfo) bool {
	if info.RoundDefault == 0 {
		return false
	}
	return info.MapMode == mapModeRunaway || (info.PlayPvE && !info.PlayNormal)
}
