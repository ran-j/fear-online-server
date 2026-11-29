package proudnet

import (
	"encoding/binary"
	"fmt"
	"go-service-template/internal/services"
	"time"
)

const (
	rmiRequestCheckRespawn   uint16 = 0x908F
	rmiRequestRespawnInstant uint16 = 0x9090
	rmiRequestRespawn        uint16 = 0x9091
	rmiRequestTimeOut        uint16 = 0x9092
	rmiRequestDeath          uint16 = 0x9093
	rmiRequestDediUserPing   uint16 = 0x909C
	rmiRequestHitCount       uint16 = 0x9028
	rmiAnswerHitCountOK      uint16 = 0x905B

	rmiNotifyUserResultList uint16 = 0x9221
	rmiNotifyGameScore      uint16 = 0x9227
	rmiNotifyRoundEnd       uint16 = 0x922B
	rmiNotifyGameEnd        uint16 = 0x922C

	rmiAnswerCheckRespawnOK   uint16 = 0x923E
	rmiAnswerRespawnInstantOK uint16 = 0x9240
	rmiAnswerRespawnOK        uint16 = 0x9242
	rmiNotifyRespawn          uint16 = 0x9244
	rmiAnswerTimeOutOK        uint16 = 0x9245
	rmiAnswerDeathOK          uint16 = 0x9247
	rmiNotifyDeath            uint16 = 0x9249
	rmiAnswerDediUserPingOK   uint16 = 0x9261

	deathReportBytes = 10
	killFlagHeadshot = 0x01
)

// dediUserPing is the host's ping report for one player ([u8 seat][u16 ms],
// Send_HOST_GAME_PING); it is answered and shown on everyone's scoreboard.
func (l *Lobby) dediUserPing(session *Session, msg Message) error {
	if err := session.SendPlain(Message{ID: rmiAnswerDediUserPingOK}); err != nil {
		return err
	}
	l.relayPing(session, msg)
	return nil
}

// hitCount answers RequestHitCount and has the hits recorded (see
// Progression.recordHitCount).
func (l *Lobby) hitCount(session *Session, msg Message) error {
	if err := session.SendPlain(Message{ID: rmiAnswerHitCountOK}); err != nil {
		return err
	}
	if l.hits != nil {
		return l.hits(session, msg)
	}
	return nil
}

// Respawn requests name the player: [u8 seat] (the host's game user id, as in
// death reports). The host's GameServer sends InstantRespawn for whichever
// player it is respawning (sub_10178C40: Send_HOST_GAME_INSTANT_RESPAWN(id)),
// and ZNetwork hands the answers' byte straight to the host's respawn
// callback (CheckRespawn / InstantRespawn answers: sub_100A5200 -> host
// +2852), so the answer must carry the same seat back. Answering with the
// sender's own seat respawned the host's player (or seat 1 on a dedicated
// server) instead.
func (l *Lobby) requestedSeat(session *Session, msg Message) byte {
	if len(msg.Body) >= 1 && msg.Body[0] != 0 {
		return msg.Body[0]
	}
	return l.seatOf(session)
}

func (l *Lobby) checkRespawn(session *Session, msg Message) error {
	return session.SendPlain(Message{ID: rmiAnswerCheckRespawnOK, Body: []byte{l.requestedSeat(session, msg)}})
}

// Instant respawn is the Instant Respawn item (FunctionType 11): the player's
// client asks its host for respawn type 2 (GameServer sub_100DE3F0 reads it
// from the player's message), and the host asks here before respawning
// (sub_10178C40). One item is used per instant respawn; without one the
// answer is AnswerCheckRespawnInstantFailed [u8 seat][u32 reason] and the
// host's normal respawn (queued in the same call) applies instead.
const rmiAnswerRespawnInstantFail uint16 = 0x9241

func (l *Lobby) checkRespawnInstant(session *Session, msg Message) error {
	seat := l.requestedSeat(session, msg)
	room := sessionRoom(session)
	if room != nil && l.players != nil {
		if user, ok := room.Member(seatUserID(room.Members(), seat)); ok && user.SteamID != "" {
			ctx, cancel := context5s()
			defer cancel()
			updated, spent, err := l.players.SpendConsumable(ctx, user.SteamID, services.FunctionInstantRespawn)
			if err != nil {
				l.logger.Info(fmt.Sprintf("game: room %d %s instant respawn refused: %v", room.Number, user.Name, err))
				return session.SendPlain(Message{ID: rmiAnswerRespawnInstantFail, Body: appendUint32([]byte{seat}, reasonFor(err))})
			}
			for _, s := range l.sessions.Sessions(user.SteamID) {
				updatePlayer(s, updated)
				if !sessionInMatch(s) {
					_ = pushSpent(s, spent)
				}
			}
		}
	}
	if room != nil {
		room.SetDown(seatUserID(room.Members(), seat), false)
	}
	return session.SendPlain(Message{ID: rmiAnswerRespawnInstantOK, Body: []byte{seat}})
}

func (l *Lobby) respawn(session *Session, msg Message) error {
	room := sessionRoom(session)
	if room == nil {
		return nil
	}

	seat := l.requestedSeat(session, msg)
	room.SetDown(seatUserID(room.Members(), seat), false) // back up: no longer counts toward a PvE defeat
	if err := session.SendPlain(Message{ID: rmiAnswerRespawnOK, Body: []byte{seat}}); err != nil {
		return err
	}
	l.tellMatch(room, Message{ID: rmiNotifyRespawn, Body: []byte{seat}})
	return nil
}

func (l *Lobby) death(session *Session, msg Message) error {
	room := sessionRoom(session)
	if room == nil {
		return nil
	}
	if len(msg.Body) < deathReportBytes {
		l.logger.Info(fmt.Sprintf("game: short death report body=%x", msg.Body))
		return session.SendPlain(Message{ID: rmiAnswerDeathOK})
	}
	mode := l.mapMode(room)
	if (usesTeamKillScore(mode) || mode == mapModeDemolition || mode == mapModeRunaway || mode == mapModeFreeForAll) &&
		!isMatchHost(session, room) {
		return session.SendPlain(Message{ID: rmiAnswerDeathOK})
	}

	// The host numbers players by seat (their position in the game user
	// list, 1-based; 0 = a PvE enemy), not by room user id. The two differ
	// once someone has left the room.
	users := room.Members()
	if mode == mapModeFreeForAll &&
		(!room.InMatch() || msg.Body[1] == 0 || int(msg.Body[1]) > len(users) ||
			int(msg.Body[0]) > len(users) || int(msg.Body[2]) > len(users)) {
		return session.SendPlain(Message{ID: rmiAnswerDeathOK})
	}
	killer, victim, assist := seatUserID(users, msg.Body[0]), seatUserID(users, msg.Body[1]), seatUserID(users, msg.Body[2])
	room.RecordDeath(killer, victim, assist)
	// The report ends [u8][u8][u8 flags]; flag 0x01 is a headshot (GameServer
	// sub_100C70A0 sets it when the last hit was on the head node; the kill
	// feed reads the same bit for its headshot icon).
	if msg.Body[9]&killFlagHeadshot != 0 && killer != victim {
		if _, seated := room.Member(killer); seated {
			room.RecordHeadshot(killer)
		}
	}
	_, victimSeated := room.Member(victim)
	if !victimSeated && l.isPvE(room) {
		// A PvE enemy died. The report does not name the enemy type, so it
		// pays PveAiInfo.csv's usual contribution.
		if room.RecordAIKill(killer, l.catalog.AiKillPoint(0)) {
			l.logger.Info(fmt.Sprintf("game: room %d user %d killed a PvE enemy", room.Number, killer))
		}
	} else if victimSeated {
		// Down until respawned or revived: decides PvE defeats, Demolition
		// eliminations and Run Away rounds.
		room.SetDown(victim, true)
	}
	l.logger.Info(fmt.Sprintf("game: room %d killer=%d victim=%d assist=%d body=%x",
		room.Number, killer, victim, assist, msg.Body))

	if err := session.SendPlain(Message{ID: rmiAnswerDeathOK}); err != nil {
		return err
	}
	l.tellMatch(room, Message{ID: rmiNotifyDeath, Body: notifyDeathRow(msg.Body)})
	// ZNetwork's NotifyUserInfo handler (sub_100A4430) refreshes the
	// Game::User row and invokes the client's GAME_SCORE callback.
	for i, user := range l.shownUsers(room, room.Members()) {
		if user.ID == killer || user.ID == victim || user.ID == assist {
			row := appendGameUser(nil, uint8(i+1), user, l.gradeOfUser(user))
			l.tellMatchPlayers(room, Message{ID: rmiNotifyGameUserInfo, Body: row})
		}
	}
	if victimSeated && l.usesScenarioRoster(room) {
		l.checkScenarioDefeat(room)
	}
	if mode == mapModeDemolition && victimSeated {
		l.endRound(room, "elimination")
	}
	if usesTeamKillScore(mode) && !room.Koth() {
		l.tellMatch(room, Message{ID: rmiNotifyTeamScore, Body: teamScoreRow(room.TeamKills())})
	}
	if mode == mapModeFreeForAll && killer != victim {
		if room.GunGame() {
			l.gunGameKill(room, killer, victim, binary.LittleEndian.Uint32(msg.Body[3:7]))
			if room.SuddenDeath() && freeForAllLeader(room, room.Members()) != 0 {
				l.endRound(room, "sudden death")
			}
		} else if player, ok := room.Member(killer); ok && player.Score.Kills >= freeForAllKillLimit {
			l.endRound(room, "kill limit")
		} else if room.SuddenDeath() && freeForAllWinner(room.Members()) != 0 {
			l.endRound(room, "sudden death")
		}
	}
	return nil
}

func (l *Lobby) timeOut(session *Session, _ Message) error {
	room := sessionRoom(session)
	if room == nil {
		return nil
	}
	if err := session.SendPlain(Message{ID: rmiAnswerTimeOutOK}); err != nil {
		return err
	}
	mode := l.mapMode(room)
	if (mode == mapModeDemolition || mode == mapModeRunaway || individualMode(mode)) && !isMatchHost(session, room) {
		return nil
	}

	l.endRound(room, "time")
	return nil
}

// notifyDeathRow is NotifyDeath 0x9249, the same 10 bytes as the report:
// [u8 killer][u8 victim][u8 assist][u32 weapon item][u8][u8][u8 flags]
// (ZNetwork's reader; the weapon used to be dropped from the relay).
func notifyDeathRow(report []byte) []byte {
	return append([]byte(nil), report[:deathReportBytes]...)
}

// userResultList is varint(count) then each seat's Game::UserResult.
func userResultList(users []RoomUser) []byte {
	return userResultListWith(users, nil)
}

// resultExtras is what a player's pay adds to their result row.
type resultExtras struct {
	Level   uint8
	Exp     uint16
	Point   uint16
	LevelUp bool
	Boost   services.Boost
	Event   bool
}

func userResultListWith(users []RoomUser, extras map[uint32]resultExtras) []byte {
	body := EncodeVarInt(len(users))
	for index, user := range users {
		body = appendUserResult(body, uint8(index+1), user, extras[user.ID])
	}
	return body
}

// appendUserResult writes one Game::UserResult. The client (ZNetwork
// sub_100CC120 -> sub_100A60C0) keeps it in its game user record, and the
// results screen reads it through ChangePlayerInfo_Sh and ChangePlayerScored:
//
//	[u8 seat][u8 level][u16 earned EXP][u16 bonus EXP]
//	[u16 earned GP][u16 bonus GP]
//	[u16 nGetAlmadoll: event dolls picked up]
//	[u8 bLevelUp][u8 bIsNetCaffe][u8 bIsEventTime][u8 bIsPlusPointUp]
//	[u8 bIsPlusExpUp][u8 (unused)][u8 bIsItemHeadShotExpUp]
func appendUserResult(dst []byte, seat uint8, user RoomUser, extra resultExtras) []byte {
	level := extra.Level
	if level == 0 {
		level = user.Level
	}
	dst = append(dst, seat, level)
	dst = appendUint16(dst, extra.Exp)
	dst = appendUint16(dst, 0) // bonus EXP is included in the earned total
	dst = appendUint16(dst, extra.Point)
	dst = appendUint16(dst, 0) // bonus GP is included in the earned total
	dst = appendUint16(dst, user.Score.Pickups)
	return append(dst,
		boolByte(extra.LevelUp),
		0,                     // internet cafe bonus: none
		boolByte(extra.Event), // an event bonus was paid
		boolByte(extra.Boost.Point > 0),
		boolByte(extra.Boost.Exp > 0),
		0,
		boolByte(extra.Boost.HeadshotExp > 0),
	)
}

// matchWinner decides the winning team (0 = draw). In round modes the team
// that won more rounds wins; in Control Point the team that held points
// longer; otherwise, or on a tie, the team with more kills.
func matchWinner(room *Room, users []RoomUser, now time.Time) byte {
	wins := room.RoundWins()
	switch {
	case wins[1] > wins[2]:
		return 1
	case wins[2] > wins[1]:
		return 2
	}
	holds := room.ObjectiveHolds(now)
	if holds[1]+holds[2] > 0 {
		switch {
		case holds[1] > holds[2]:
			return 1
		case holds[2] > holds[1]:
			return 2
		}
	}
	return winningTeam(users)
}

func winningTeam(users []RoomUser) byte {
	totals := map[uint8]int{}
	for _, user := range users {
		totals[user.Team] += int(user.Score.Kills)
	}
	return winnerForScore(totals[1], totals[2])
}

func winnerForScore(team1, team2 int) byte {
	switch {
	case team1 > team2:
		return 1
	case team2 > team1:
		return 2
	default:
		return 0
	}
}

func (l *Lobby) seatOf(session *Session) byte {
	room := sessionRoom(session)
	if room == nil {
		return 1
	}
	return seatIndex(room.Members(), sessionRoomUser(session))
}

// seatUserID turns a host seat number (1-based position in the game user
// list) into the room user id; 0 and unknown seats stay as they are.
func seatUserID(users []RoomUser, seat byte) uint32 {
	if seat >= 1 && int(seat) <= len(users) {
		return users[seat-1].ID
	}
	return uint32(seat)
}

// finishMatch ends a match: results, rewards, round and game end, and the
// dedicated server's release. Only the first call per match does anything.
func (l *Lobby) finishMatch(room *Room, users []RoomUser, winner uint8, round uint8, why string) {
	if !room.TryFinish() {
		return
	}
	elapsed := room.MatchAge() / time.Second
	pve := l.isPvE(room)
	mode := l.mapMode(room)
	scenario := pve || mode == mapModeRunaway
	winnerKind := "team"
	if individualMode(mode) {
		winnerKind = "seat"
	}
	l.logger.Info(fmt.Sprintf("game: room %d finished after round %d (%s), winning %s %d", room.Number, round, why, winnerKind, winner))
	l.audit.log("match_end", map[string]interface{}{"match": l.matches.id(room.Number), "room": room.Number, "map": room.MapIndex,
		"winner": winner, "rounds": round, "reason": why, "seconds": int(elapsed), "players": len(users), "ranked": room.IsRanked(),
		"pings": l.logMatchPings(room)})
	rewards, extras := l.payMatch(room, users, winner)
	// The result UI reads K/D/A from Game::User before it reads the payout.
	// Refresh the stats first in every mode because this clears the results.
	l.tellMatchPlayers(room, Message{ID: rmiNotifyGameUserList, Body: gameUserList(l.shownUsers(room, users), l.gradeOfUser)})
	// The result rows again, now with level-ups and boosters (known only
	// after paying), then the rewards.
	l.tellMatch(room, Message{ID: rmiNotifyUserResultList, Body: userResultListWith(users, extras)})
	l.tellMatch(room, Message{ID: rmiNotifyUserRewardList, Body: rewards})
	gameEnd := winner
	if scenario {
		// NotifyGameScore sets the match and round winners on both the
		// client and host. For PvE, the host reads NotifyGameEnd's byte as
		// a flag to skip normal mission results, rather than a team ID.
		score := []byte{
			boolByte(winner == pveTeamPlayers), boolByte(winner == pveTeamAI),
			winner, winner,
		}
		l.tellMatch(room, Message{ID: rmiNotifyGameScore, Body: appendUint16(score, clampU16(uint64(elapsed)))})
		l.tellMatch(room, scenarioRankMessage(room.finalScenarioRank(winner == pveTeamPlayers)))
		gameEnd = 0
	} else if usesTeamKillScore(mode) {
		team1, team2 := room.TeamKills()
		if room.Koth() {
			team1, team2 = room.KothPoints()
		}
		l.tellMatch(room, gameScore(team1, team2, resultTeam(winner), resultTeam(winner), room.MatchAge()))
		gameEnd = 0
	} else if mode == mapModeDemolition {
		wins := room.RoundWins()
		l.tellMatch(room, gameScore(wins[1], wins[2], resultTeam(winner), resultTeam(winner), room.MatchAge()))
		gameEnd = 0
	} else if individualMode(mode) {
		// The results use the individual score rows. The game-end byte is
		// a host flag and the team-score row supplies only elapsed time here.
		l.tellMatch(room, gameScore(0, 0, 0, 0, room.MatchAge()))
		gameEnd = 0
	}
	l.tellMatch(room, Message{ID: rmiNotifyRoundEnd})
	l.tellMatch(room, Message{ID: rmiNotifyGameEnd, Body: []byte{gameEnd}})
	l.matches.end(room.Number)
	room.SetRanked(false)
	room.SetState(roomStateWaiting)
	l.tellRoomGameOver(room)
	// Everyone comes back to the room not ready; without this the server
	// kept them ready and the next READY click toggled them to waiting.
	room.ClearReady()
	l.broadcastRoom(room, Message{ID: rmiNotifyAllWait})
	if room.Dedicated {
		l.dedis.release(room)
	}
	members := l.sessions.InRoom(room.Number)
	for _, member := range members {
		clanPresence(member, rmiClanNotifyGameEnd)
	}
	go safely(l.logger, "clan record push", func() { l.announceClanRecords(members) })
}

// Result screens use 3 for a draw. Rewards and records use 0.
func resultTeam(winner uint8) uint8 {
	if winner == 0 {
		return 3
	}
	return winner
}

// NotifyGameScore carries both teams' scores, the round and match results,
// and elapsed seconds. NotifyGameEnd's byte is a host flag.
func gameScore(team1, team2 int, roundWinner, matchWinner uint8, elapsed time.Duration) Message {
	score := append(teamScoreRow(team1, team2), roundWinner, matchWinner)
	return Message{ID: rmiNotifyGameScore, Body: appendUint16(score, clampU16(uint64(elapsed/time.Second)))}
}

// announceClanRecords pushes each clan player's new level and record (just
// paid out) to their clanmates.
func (l *Lobby) announceClanRecords(members []*Session) {
	if l.players == nil || len(members) == 0 {
		return
	}
	presence := presenceOf(members[0])
	if presence == nil {
		return
	}
	var ids []string
	for _, member := range members {
		if player, ok := resolvePlayer(member); ok && player.ClanName != "" {
			ids = append(ids, player.SteamID)
		}
	}
	if len(ids) == 0 {
		return
	}
	ctx, cancel := context5s()
	defer cancel()
	accounts, err := l.players.FindMany(ctx, ids)
	if err != nil {
		l.logger.Error(fmt.Sprintf("game: load clan players after the match: %v", err))
		return
	}
	for _, player := range accounts {
		presence.announceRecord(player)
	}
}

// GameServer.dll reports mission clears and round timeouts, but leaves a
// wiped team lying where it fell. Allow time for a revive, then restart the
// round from its checkpoint. If the host has not begun the round again after
// pveRestartWait, the match ends as lost rather than hang.
const (
	pveDefeatDelay = 5 * time.Second
	pveRestartWait = 30 * time.Second
	pveTeamPlayers = 1 // players' team in PvE; the AI is team 2
	pveTeamAI      = 2
)

func (l *Lobby) checkScenarioDefeat(room *Room) {
	position := room.roundPosition()
	if !l.pveAllDown(room) {
		return
	}
	l.later(pveDefeatDelay, "scenario defeat check", func() {
		round, retry, ok := room.retryRound(position, l.activeScenarioSeats(room), time.Now())
		if !ok {
			return
		}
		if !retry {
			l.logger.Info(fmt.Sprintf("game: room %d wiped again right after restarting round %d, giving up", room.Number, round))
			l.finishMatch(room, room.Members(), pveTeamAI, round, "all players down")
			return
		}
		l.logger.Info(fmt.Sprintf("game: room %d all players down, restarting round %d from its checkpoint", room.Number, round))
		notice := "Everyone is down. Restarting from the last checkpoint."
		if l.fireRound(room, round) {
			// The worker's proxy puts the round's fire back and relights it
			// after a 25 s countdown; with the round's enemies already dead
			// the team is far ahead of it, and it looked frozen.
			notice = "Everyone is down. Restarting from the last checkpoint: the fire starts again from the beginning of this stretch in 25 seconds."
		}
		if room.Dedicated {
			// Before the round ends: the worker keeps the team's area for
			// the round that begins next (see dediCmdRestartComing).
			l.kothTellDedi(room, dediCmdRestartComing, round)
		}
		l.tellMatchPlayers(room, Message{ID: rmiNotifyGameChatAll,
			Body: notifyChatRow(noticeSpeaker, notice, chatTypeDefault, 0)})
		// The host answers NotifyRoundEnd with RequestBeginRound (beginRound).
		l.tellMatch(room, Message{ID: rmiNotifyRoundEnd})
		l.later(pveRestartWait, "checkpoint restart watchdog", func() {
			if round, stalled := room.restartStalled(position); stalled {
				l.logger.Info(fmt.Sprintf("game: room %d host never restarted round %d, ending the match", room.Number, round))
				l.finishMatch(room, room.Members(), pveTeamAI, round, "all players down")
			}
		})
	})
}

// fireRound reports whether the round has a fire wall chasing the team,
// which the worker resets and relights on a checkpoint restart: every round of
// Run Away (Fire Storm), and the runs along the train in Runaway02 (rounds 2,
// 4 and 6 of maps 729-731).
func (l *Lobby) fireRound(room *Room, round uint8) bool {
	if l.mapMode(room) == mapModeRunaway {
		return true
	}
	return room.MapIndex >= 729 && room.MapIndex <= 731 && (round == 2 || round == 4 || round == 6)
}

// later runs f after d on the lobby's timer; a panic in f is logged instead
// of taking the server down.
func (l *Lobby) later(d time.Duration, what string, f func()) {
	after := l.after
	if after == nil {
		after = func(d time.Duration, f func()) { time.AfterFunc(d, f) }
	}
	after(d, func() {
		defer func() {
			if r := recover(); r != nil && l.logger != nil {
				l.logger.Error(fmt.Sprintf("game: %s panicked: %v", what, r))
			}
		}()
		f()
	})
}

// pveAllDown: every player still in the match is down.
func (l *Lobby) pveAllDown(room *Room) bool {
	return room.AllDown(l.activeScenarioSeats(room))
}

func (l *Lobby) activeScenarioSeats(room *Room) []uint32 {
	var seats []uint32
	members := room.Members()
	for _, s := range l.matches.in(room.Number) {
		if sessionIsDedi(s) {
			continue
		}
		player, ok := resolvePlayer(s)
		if !ok {
			continue
		}
		for _, user := range members {
			if user.SteamID == player.SteamID {
				seats = append(seats, user.ID)
			}
		}
	}
	return seats
}
