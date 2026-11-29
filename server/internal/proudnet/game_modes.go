package proudnet

import (
	"encoding/binary"
	"fmt"
	"time"
)

// Mode-specific in-match events. The client is authoritative for these (the
// listen host runs the world); the server acknowledges each one and relays the
// notify to everyone in the match. Request and notify layouts come from
// ZNetwork's proxies and stubs.
//
//	0x9094 RequestBomb        [u8][u8][u8]          -> 0x924A, notify 0x924C [u8][u8][u8]
//	0x9095 RequestDefusingKit [u8]                  -> 0x924D [u8]
//	0x9096 RequestGhost       [u8][u16][u8]         -> 0x924F, notify 0x9251 [u8][u16]
//	0x9097 RequestOccupy      [u8][u8][u8]          -> 0x9253, notify 0x9255 [u8][u8][u8]
//	0x9098 RequestPVEMission  [u8 stage]            -> 0x9256
//	0x9099 RequestPVEHelp     [u8][u8]              -> 0x9258, notify 0x925A [u8][u8]
//	0x909E RequestZombie      [u8][u8]              -> 0x9265 [u8][u8]
//	0x90A0 RequestPveRank     [u8][u16][u16][u16][u16] -> 0x9269,
//	                          notify 0x926D [u8 seat][u8][u32][u16][u16][u16]
//	0x90A1 RequestUserItem    [u8][u8]              -> 0x926B
//	0x908A RequestGameIntrude [u16 room][key]       -> 0x9234 + 0x9058 NotifyGameIntrude
//	                          (same row as NotifyGameStart), or 0x9235 [u32]
const (
	rmiRequestBomb        uint16 = 0x9094
	rmiRequestDefusingKit uint16 = 0x9095
	rmiRequestGhost       uint16 = 0x9096
	rmiRequestOccupy      uint16 = 0x9097
	rmiRequestPVEMission  uint16 = 0x9098
	rmiRequestPVEHelp     uint16 = 0x9099
	rmiRequestZombie      uint16 = 0x909E
	rmiRequestPveRank     uint16 = 0x90A0
	rmiRequestPveRankAlt  uint16 = 0x9029
	rmiRequestUserItem    uint16 = 0x90A1
	rmiRequestGameIntrude uint16 = 0x908A

	rmiAnswerBombOK         uint16 = 0x924A
	rmiNotifyBomb           uint16 = 0x924C
	rmiAnswerDefusingKitOK  uint16 = 0x924D
	rmiAnswerGhostOK        uint16 = 0x924F
	rmiNotifyGhost          uint16 = 0x9251
	rmiAnswerOccupyOK       uint16 = 0x9253
	rmiNotifyOccupy         uint16 = 0x9255
	rmiAnswerPVEMissionOK   uint16 = 0x9256
	rmiAnswerPVEHelpOK      uint16 = 0x9258
	rmiNotifyPVEHelp        uint16 = 0x925A
	rmiAnswerZombieOK       uint16 = 0x9265
	rmiAnswerPveRankOK      uint16 = 0x9269
	rmiNotifyUserPveScore   uint16 = 0x926D
	rmiAnswerUserItemOK     uint16 = 0x926B
	rmiAnswerGameIntrudeOK  uint16 = 0x9234
	rmiAnswerGameIntrudeErr uint16 = 0x9235
	rmiNotifyGameIntrude    uint16 = 0x9058
)

func (l *Lobby) registerGameModes(server *Server) {
	server.Handle(rmiRequestBomb, l.bomb)
	server.Handle(rmiRequestDefusingKit, l.echo("defusing kit", rmiAnswerDefusingKitOK, 1))
	server.Handle(rmiRequestGhost, l.ghost)
	server.Handle(rmiRequestOccupy, l.occupy)
	server.Handle(rmiRequestPVEMission, l.pveMission)
	server.Handle(rmiRequestPVEHelp, l.pveHelp)
	server.Handle(rmiRequestZombie, l.echo("zombie", rmiAnswerZombieOK, 2))
	server.Handle(rmiRequestPveRank, l.pveRank)
	// RoomGameC2S's copy of the request has its own answer, 0x905D.
	server.Handle(rmiRequestPveRankAlt, func(session *Session, msg Message) error {
		return l.pveRankAnswered(session, msg, rmiAnswerPveRankAltOK)
	})
	server.Handle(rmiRequestUserItem, l.userItem)
	server.Handle(rmiRequestGameIntrude, l.gameIntrude)
	server.Handle(rmiRequestUserPing, l.userPing)
}

// Player pings. The host measures every player's ping (GameServer
// sub_100E2B00) and reports each one with Send_HOST_GAME_PING, which goes
// out through GameC2S proxy slot 0xB0 as RequestDediUserPing 0x909C
// [u8 seat][u16 ms]. RequestUserPing 0x909B is [u16 ms] for the sender
// itself. Both are passed on to the match as NotifyUserPing 0x9260
// [u8 seat][u16 ms], which the scoreboard shows.
const (
	rmiRequestUserPing  uint16 = 0x909B
	rmiAnswerUserPingOK uint16 = 0x925E
	rmiNotifyUserPing   uint16 = 0x9260
)

// userPing answers a player's report of its own ping and relays it.
func (l *Lobby) userPing(session *Session, msg Message) error {
	if err := session.SendPlain(Message{ID: rmiAnswerUserPingOK}); err != nil {
		return err
	}
	if room := sessionRoom(session); room != nil && len(msg.Body) >= 2 {
		if player, ok := resolvePlayer(session); ok && room.InMatch() {
			room.RecordPing(player.Name, binary.LittleEndian.Uint16(msg.Body[:2]))
		}
		l.tellMatch(room, Message{ID: rmiNotifyUserPing, Body: append([]byte{l.seatOf(session)}, msg.Body[:2]...)})
	}
	return nil
}

// relayPing passes a host's [u8 seat][u16 ms] ping report to the match.
// Pings arrive every few seconds per player, so each match's are summed up
// and logged once when it ends (match_stats.go).
func (l *Lobby) relayPing(session *Session, msg Message) {
	if room := sessionRoom(session); room != nil && len(msg.Body) >= 3 {
		if room.InMatch() {
			l.recordHostPing(room, msg.Body)
		}
		l.tellMatch(room, Message{ID: rmiNotifyUserPing, Body: append([]byte(nil), msg.Body[:3]...)})
	}
}

func (l *Lobby) ack(answer uint16) Handler {
	return func(session *Session, _ Message) error {
		return session.SendPlain(Message{ID: answer})
	}
}

// echo answers with the first n request bytes.
func (l *Lobby) echo(what string, answer uint16, n int) Handler {
	return func(session *Session, msg Message) error {
		body := make([]byte, n)
		copy(body, msg.Body)
		return session.SendPlain(Message{ID: answer, Body: body})
	}
}

// relay acknowledges the sender and passes the first notifyLen bytes of the
// request on to everyone in the match. need is the minimum request size.
func (l *Lobby) relay(what string, answer, notify uint16, need, notifyLen int) Handler {
	return func(session *Session, msg Message) error {
		room := sessionRoom(session)
		if err := session.SendPlain(Message{ID: answer}); err != nil {
			return err
		}
		if room == nil || len(msg.Body) < need {
			l.logger.Info(fmt.Sprintf("game: %s event without a room or short body=%x", what, msg.Body))
			return nil
		}
		l.logger.Info(fmt.Sprintf("game: room %d %s body=%x", room.Number, what, msg.Body))
		l.tellMatch(room, Message{ID: notify, Body: append([]byte(nil), msg.Body[:notifyLen]...)})
		return nil
	}
}

// pveHelp relays a PvE revive ([u8 seat][u8 seat]); both seats count as up
// again, so a revived player no longer counts toward a PvE defeat.
func (l *Lobby) pveHelp(session *Session, msg Message) error {
	if room := sessionRoom(session); room != nil && len(msg.Body) >= 2 {
		users := room.Members()
		room.SetDown(seatUserID(users, msg.Body[0]), false)
		room.SetDown(seatUserID(users, msg.Body[1]), false)
	}
	return l.relay("pve help", rmiAnswerPVEHelpOK, rmiNotifyPVEHelp, 2, 2)(session, msg)
}

// occupy relays a control point event and keeps the room's point ownership,
// which decides Control Point matches.
func (l *Lobby) occupy(session *Session, msg Message) error {
	if l.kothReport(session, sessionRoom(session), msg.Body) {
		return session.SendPlain(Message{ID: rmiAnswerOccupyOK})
	}
	if room := sessionRoom(session); room != nil && len(msg.Body) >= 3 {
		room.RecordOccupy(uint32(msg.Body[0]), msg.Body[1], msg.Body[2], time.Now())
	}
	return l.relay("occupy", rmiAnswerOccupyOK, rmiNotifyOccupy, 3, 3)(session, msg)
}

// pveMission is the host's Send_HOST_GAME_ROUND_END_PVE: GameServer.dll
// sends 1 for the scenario world's EndRoundPve checkpoint trigger. Each
// difficulty uses the map's default round count, including the final clear.
// Outcome 2 ends a failed scenario; Run Away uses its own round rules.
func (l *Lobby) pveMission(session *Session, msg Message) error {
	if err := session.SendPlain(Message{ID: rmiAnswerPVEMissionOK}); err != nil {
		return err
	}
	room := sessionRoom(session)
	if room == nil || len(msg.Body) == 0 {
		return nil
	}
	outcome := msg.Body[0]
	if !l.isPvE(room) {
		mode := l.mapMode(room)
		if mode == mapModeRunaway && !isMatchHost(session, room) {
			return nil
		}
		l.logger.Info(fmt.Sprintf("game: room %d round end (mode %d), outcome %d", room.Number, mode, outcome))
		l.endRound(room, "rounds played")
		return nil
	}
	if !isMatchHost(session, room) || (outcome != 1 && outcome != 2) {
		return nil
	}
	cleared := outcome == 1
	round, last := room.endPvERound(cleared)
	if round == 0 {
		return nil
	}
	l.logger.Info(fmt.Sprintf("game: room %d PvE round %d end, outcome %d", room.Number, round, outcome))
	if !last {
		// Loki requests the next round after receiving NotifyRoundEnd.
		l.tellMatch(room, Message{ID: rmiNotifyRoundEnd})
		return nil
	}
	users := room.Members()
	if cleared {
		room.MarkPvEStage(1) // cleared: pays the PvE clear reward
		l.finishMatch(room, users, pveTeamPlayers, round, "PvE mission complete")
	} else {
		l.finishMatch(room, users, pveTeamAI, round, "PvE mission failed")
	}
	return nil
}

const rmiAnswerPveRankAltOK uint16 = 0x905D

// ScenarioResultPanel maps these values to F through S. ZNetwork's 0x926D
// handler copies the second byte to the field GameClient passes as the
// scenario's red team score. The winner comes in a separate message.
const (
	scenarioRankF = 1
	scenarioRankD = 2
	scenarioRankS = 6
)

func (r *Room) finalScenarioRank(cleared bool) uint8 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.pveRank != 0 {
		return r.pveRank
	}
	if !cleared {
		return scenarioRankF
	}

	// The shipped client supplies the grade labels. This server's fallback
	// for hosts that report no grade uses team deaths: S/A/B/C/D for
	// zero/one/two/three/four or more deaths on a clear.
	deaths := r.departedDeaths
	for _, user := range r.Users {
		deaths += int(user.Score.Deaths)
	}
	if deaths >= scenarioRankS-scenarioRankD {
		return scenarioRankD
	}
	return uint8(scenarioRankS - deaths)
}

func scenarioRankMessage(rank uint8) Message {
	// Game::UserPveScore: seat, grade, u32 score, and three u16 counters.
	row := make([]byte, 12)
	row[0], row[1] = 1, rank
	return Message{ID: rmiNotifyUserPveScore, Body: row}
}

func (l *Lobby) pveRank(session *Session, msg Message) error {
	return l.pveRankAnswered(session, msg, rmiAnswerPveRankOK)
}

func (l *Lobby) pveRankAnswered(session *Session, msg Message, answer uint16) error {
	if err := session.SendPlain(Message{ID: answer}); err != nil {
		return err
	}
	room := sessionRoom(session)
	if room == nil || len(msg.Body) < 9 || !l.usesScenarioRoster(room) {
		return nil
	}
	b := msg.Body
	if b[0] < scenarioRankF || b[0] > scenarioRankS || !isMatchHost(session, room) {
		return nil
	}
	room.mu.Lock()
	if room.State != roomStatePlaying || room.finished {
		room.mu.Unlock()
		return nil
	}
	room.pveRank = b[0]
	room.mu.Unlock()
	row := []byte{l.seatOf(session), b[0]}
	row = appendUint32(row, uint32(binary.LittleEndian.Uint16(b[1:3])))
	row = append(row, b[3:9]...)
	l.tellMatch(room, Message{ID: rmiNotifyUserPveScore, Body: row})
	return nil
}

// gameIntrude lets a player who joined a room mid-match into the running game.
// NotifyGameIntrude has the same layout as NotifyGameStart; the match-start
// that follows tells the client to dial the host instead of hosting.
func (l *Lobby) gameIntrude(session *Session, msg Message) error {
	room := sessionRoom(session)
	if room == nil && len(msg.Body) >= 2 {
		room, _ = l.rooms.Find(binary.LittleEndian.Uint16(msg.Body))
	}
	seat := sessionRoomUser(session)
	if room == nil || !l.matches.isLive(room.Number) || room.Host == "" {
		l.logger.Info(fmt.Sprintf("game: intrude refused, no running match (body=%x)", msg.Body))
		return session.SendPlain(Message{ID: rmiAnswerGameIntrudeErr, Body: appendUint32(nil, reasonNotInGame)})
	}
	if _, seated := room.Member(seat); !seated {
		l.logger.Info(fmt.Sprintf("game: intrude refused, user %d is not seated in room %d", seat, room.Number))
		return session.SendPlain(Message{ID: rmiAnswerGameIntrudeErr, Body: appendUint32(nil, reasonCannotJoin)})
	}
	ticket := l.tickets.issue(room, seat)
	l.logger.Info(fmt.Sprintf("game: room %d user %d joins the running match", room.Number, seat))
	if err := session.SendPlain(Message{ID: rmiAnswerGameIntrudeOK}); err != nil {
		return err
	}
	clanPresence(session, rmiClanNotifyGameStart)
	return session.SendPlain(Message{ID: rmiNotifyGameIntrude, Body: notifyGameStartRow(l.gameHost, l.gamePort, seat, ticket)})
}

// Event pickups. When a player picks up an event gear item in a match (the
// Christmas / Pumpkin / Alma dolls placed in maps, records with
// bEventGearItem), the host reports it with Send_HOST_GAME_USER_ITEM as
// RequestUserItem 0x90A1 [u8 seat][u8 count] (GameServer sub_100F9E80; the
// item itself is not sent). The server grants the configured event item,
// which is what X-Mas capsules are bought with (10 Christmas Dolls each).
const (
	// DefaultEventPickupItem is one Christmas Doll (GameItem 48500302).
	DefaultEventPickupItem uint32 = 48500302
	maxPickupsPerReport           = 5
)

// UseEventPickups sets the item an event pickup grants (0 turns it off).
func (l *Lobby) UseEventPickups(item uint32) { l.eventPickup = item }

func (l *Lobby) userItem(session *Session, msg Message) error {
	if err := session.SendPlain(Message{ID: rmiAnswerUserItemOK}); err != nil {
		return err
	}
	room := sessionRoom(session)
	if room == nil || len(msg.Body) < 2 {
		return nil
	}
	user, ok := room.Member(seatUserID(room.Members(), msg.Body[0]))
	count := int(msg.Body[1])
	if !ok || count <= 0 {
		return nil
	}
	if count > maxPickupsPerReport {
		count = maxPickupsPerReport
	}
	room.RecordPickups(user.ID, count)
	if user.SteamID == "" || l.eventPickup == 0 || l.players == nil {
		return nil
	}
	items := make([]uint32, count)
	for i := range items {
		items[i] = l.eventPickup
	}
	ctx, cancel := context5s()
	defer cancel()
	updated, grant, err := l.players.GrantItems(ctx, user.SteamID, items)
	if err != nil {
		l.logger.Error(fmt.Sprintf("game: event pickup for %s: %v", user.Name, err))
		return nil
	}
	l.logger.Info(fmt.Sprintf("game: room %d %s picked up %d event item(s) (%d)", room.Number, user.Name, count, l.eventPickup))
	l.audit.log("event_pickup", map[string]interface{}{"match": l.matches.id(room.Number), "player": user.Name, "steam": user.SteamID, "item": l.eventPickup, "count": count})
	for _, s := range l.sessions.Sessions(user.SteamID) {
		updatePlayer(s, updated)
		_ = pushGrant(s, updated, grant, l.players.ItemFunctionType)
	}
	return nil
}

// Ghost mode (MapMode 6). A dying player drops a skull holding half their
// souls (GameServer sub_1013AEC0; the Ghost King's is the special
// Take_Skull_PK), and picking one up gains its souls (sub_100F9E80). The host
// reports both through Send_HOST_GAME_GHOST = RequestGhost 0x9096
// [u8 seat][u16 souls][u8 type]: type 3 is a drop (the seat loses the souls),
// anything else a pickup (the seat gains them). The reports are relayed as
// NotifyGhost 0x9251 [u8 seat][u16 souls].
//
// The host cannot crown the Ghost King itself: it waits for NotifyGhostKing
// 0x9252 [u8 seat] (ZNetwork -> host +876; its HOST callback sub_102316F0
// stores it as the game mode's king, which the death code checks for the
// king skull, and broadcasts it to every player, who see the soulking.tex
// marker). The server keeps every seat's souls and crowns the current leader;
// a tie keeps the reigning king. (The original rule is not documented; this
// follows the marker and the score-based skulls.)
const (
	rmiNotifyGhostKing uint16 = 0x9252
	ghostTypeDrop      uint8  = 3
)

// The client shows NotifyGhost's number as the seat's score, so it carries
// the seat's running total. Relaying the host's report as it came showed each
// pickup's amount instead (Kill House 2026-11-28: 50, 60, 30, 40...).
func (l *Lobby) ghost(session *Session, msg Message) error {
	if err := session.SendPlain(Message{ID: rmiAnswerGhostOK}); err != nil {
		return err
	}
	room := sessionRoom(session)
	if room == nil || len(msg.Body) < 4 {
		l.logger.Info(fmt.Sprintf("game: ghost event without a room or short body=%x", msg.Body))
		return nil
	}
	seat := msg.Body[0]
	souls := int(binary.LittleEndian.Uint16(msg.Body[1:3]))
	king, changed, total := room.RecordGhost(seat, souls, msg.Body[3])
	l.logger.Info(fmt.Sprintf("game: room %d ghost body=%x: seat %d now has %d soul(s)", room.Number, msg.Body, seat, total))
	body := []byte{seat, 0, 0}
	if total > 0xFFFF {
		total = 0xFFFF
	}
	binary.LittleEndian.PutUint16(body[1:], uint16(total))
	l.tellMatch(room, Message{ID: rmiNotifyGhost, Body: body})
	if changed {
		l.logger.Info(fmt.Sprintf("game: room %d Ghost King is now seat %d", room.Number, king))
		l.tellMatch(room, Message{ID: rmiNotifyGhostKing, Body: []byte{king}})
	}
	return nil
}

// Soul King: every player goes into the match as a specter. The game data has
// an item for the specter's body (a character, record TakeMP_SPECTER) and one
// for its attack (record 1_Ghost_Flame, "Specter Attack"). The client makes a
// player a specter when the character model it is given is the specter's
// (Character/Models Specter_IsSpecter), and GameServer.dll adds the "take"
// equipment (5_Equip_Take) itself in this mode. Without these the players
// spawned as ordinary soldiers with their own guns, and the mode's soldiers,
// who are set against specters, had nobody to fight.
const (
	ghostCharacterItem uint32 = 19100101
	ghostAttackItem    uint32 = 29100101
)

// ghostEquip replaces a player's match equipment in a Soul King room. host is
// the dedicated server's copy, which names the weapon slots to leave empty
// (GameServer.dll fills a slot holding 0 with its default weapon).
func (l *Lobby) ghostEquip(room *Room, equip gameUserEquip, host bool) gameUserEquip {
	if room == nil || l.mapMode(room) != mapModeGhost {
		return equip
	}
	var none uint32
	if host {
		none = gunGameStrip
	}
	equip.Weapon = [5]uint32{ghostAttackItem, none, none, none, 0}
	equip.Custom = [6]uint32{}
	equip.Look = [5]uint32{ghostCharacterItem}
	return equip
}

// individualMode: every player for themselves (Free for All and its Gun Game,
// and Soul King). The winner of such a match is a seat, not a team.
func individualMode(mode int) bool { return mode == mapModeFreeForAll || mode == mapModeGhost }

// ghostWinner is the seat of the Soul King when the match ends, 0 (a draw)
// when nobody holds a soul or the king has left.
func ghostWinner(room *Room, users []RoomUser) uint8 {
	room.mu.RLock()
	king := room.ghostKing
	room.mu.RUnlock()
	if king >= 1 && int(king) <= len(users) {
		return king
	}
	return 0
}

// RecordGhost applies a soul drop or pickup and reports the Ghost King after
// it, and whether that changed.
func (r *Room) RecordGhost(seat uint8, souls int, typ uint8) (uint8, bool, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ghostSouls == nil {
		r.ghostSouls = map[uint8]int{}
	}
	if typ == ghostTypeDrop {
		r.ghostSouls[seat] -= souls
		if r.ghostSouls[seat] < 0 {
			r.ghostSouls[seat] = 0
		}
	} else {
		r.ghostSouls[seat] += souls
	}
	king, best := r.ghostKing, r.ghostSouls[r.ghostKing]
	if r.ghostKing == 0 {
		best = 0
	}
	for s := uint8(1); s != 0; s++ { // seats in order: a tie for an empty throne goes to the lowest
		n, ok := r.ghostSouls[s]
		if !ok {
			continue
		}
		if n > best || (n == best && n > 0 && king == 0) {
			king, best = s, n
		}
	}
	if best == 0 {
		king = 0
	}
	changed := king != r.ghostKing
	r.ghostKing = king
	return king, changed, r.ghostSouls[seat]
}
