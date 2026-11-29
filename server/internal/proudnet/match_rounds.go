package proudnet

import (
	"fmt"
	"time"
)

// Round winners. TDM, Control Point and the other one-round modes are decided
// at the end by kills or objective time; Demolition and Run Away play several
// rounds and the match goes to the team that won more of them.
//
// GameServer.dll's round-end state (sub_101DC550 case 9) reports a round end
// with Send_HOST_GAME_TIMEOUT (0x9092) in every mode except 4 (Run Away) and
// 7 (PvE), which report it as Send_HOST_GAME_ROUND_END_PVE (0x9098) [2].
//
// Demolition bomb events (Send_HOST_GAME_BOMB, 0x9094) are
// [u8 seat][u8 1][u8 action]: 1 = planted (sub_10055690), 2 = defused
// (sub_10055CA0), 3 = exploded (sub_100559F0; seat = the planter, 0 if the
// host lost track of them).
const (
	mapModeDemolition     = 2
	mapModeKnife          = 3
	mapModeRunaway        = 4
	mapModeTeamDeathmatch = 5
	mapModeGhost          = 6 // Soul King
	mapModeBloodlust      = 8
	mapModeFreeForAll     = 9

	freeForAllKillLimit = 50
	freeForAllMaxUsers  = 16
	// ghostMaxUsers: Soul King seats eight (the menu's own limit for the mode).
	ghostMaxUsers = 8
	// Free for All runs on the lobby's clock. The match server's own limit
	// for the mode (the ZNetwork proxy's FEAR_FFA_MINUTES) only closes a
	// sudden death nobody wins, so it must stay longer than this.
	freeForAllTimeLimit = 10 * time.Minute

	bombPlanted  = 1
	bombDefused  = 2
	bombExploded = 3
)

func usesTeamKillScore(mode int) bool {
	return mode == mapModeTeamDeathmatch || mode == mapModeKnife || mode == mapModeBloodlust
}

// RecordBomb applies a Demolition bomb event to the current round.
func (r *Room) RecordBomb(seat uint32, action uint8) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.roundEnded {
		return
	}
	team, ok := r.teamOfSeatLocked(seat)
	switch action {
	case bombPlanted:
		if ok {
			r.bombTeam = team
		}
	case bombExploded:
		if !ok {
			team = r.bombTeam
		}
		if r.bombWinner == 0 {
			r.bombWinner = team
		}
	case bombDefused:
		if ok && r.bombWinner == 0 {
			r.bombWinner = team
		}
	}
}

// teamDownLocked: every player of the team is down (and it has players).
func (r *Room) teamDownLocked(team uint8) bool {
	n := 0
	for _, u := range r.Users {
		if u.Team != team {
			continue
		}
		n++
		if !r.pveDown[u.ID] {
			return false
		}
	}
	return n > 0
}

// A planted bomb can still win if all the attackers die. The defenders
// have to defuse it. Eliminating the defenders still wins the round.
func (r *Room) demolitionWinnerLocked() uint8 {
	if r.bombWinner != 0 {
		return r.bombWinner
	}
	down1, down2 := r.teamDownLocked(1), r.teamDownLocked(2)
	switch {
	case down1 && !down2 && r.bombTeam != 1:
		return 2
	case down2 && !down1 && r.bombTeam != 2:
		return 1
	}
	return 0
}

// A decisive event and the host's timeout can both arrive for one round.
// Claim the round under the room lock and reopen it on RequestBeginRound.
func (r *Room) endDemolitionRound(timedOut bool) (uint8, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.State != roomStatePlaying || r.finished || r.Round == 0 || r.roundEnded {
		return 0, false
	}
	winner := r.demolitionWinnerLocked()
	if winner == 0 {
		if !timedOut {
			return 0, false
		}
		winner = r.bombTeam
	}
	r.roundEnded = true
	return winner, true
}

type roundPosition struct {
	startedAt time.Time
	number    uint8
	attempt   uint32
}

func (r *Room) roundPosition() roundPosition {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return roundPosition{startedAt: r.startedAt, number: r.Round, attempt: r.roundAttempt}
}

// Claim a scenario checkpoint once, until the host begins the next round.
// A failed round (the world's EndRoundPveFail, or the round's time running
// out) ends the mission.
func (r *Room) endPvERound(cleared bool) (round uint8, last bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.State != roomStatePlaying || r.finished || r.roundEnded {
		return 0, false
	}
	round = r.Round
	if round == 0 {
		round = 1
	}
	r.roundEnded = true
	last = !cleared || round >= r.RoundLimit
	if !last {
		r.Round = round + 1
		r.pveDown = nil
		r.quickWipes = 0
	}
	return round, last
}

// A wipe this soon after a round began, this many times running, means the
// checkpoint restart is not helping (the players come back inside whatever
// kills them): the mission is lost.
const (
	pveQuickWipe      = 20 * time.Second
	pveQuickWipeLimit = 3
)

// retryRound claims the current round after a team wipe. GameServer.dll puts
// every player back at the round's start points when a round begins (the
// points whose PveRound is the number NotifyRoundBegin carries), so ending the
// round and beginning the same number again is a restart from the checkpoint.
// ok is false when the wipe no longer stands: another round or attempt, the
// round already claimed, or somebody back up. retry is false when the players
// keep dying right after the restart.
func (r *Room) retryRound(wipe roundPosition, activeSeats []uint32, now time.Time) (round uint8, retry, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.State != roomStatePlaying || r.finished || r.Round == 0 || r.roundEnded {
		return 0, false, false
	}
	if r.startedAt != wipe.startedAt || r.Round != wipe.number || r.roundAttempt != wipe.attempt || !r.allDownLocked(activeSeats) {
		return 0, false, false
	}
	r.roundEnded = true
	if now.Sub(r.roundBegan) < pveQuickWipe {
		r.quickWipes++
	} else {
		r.quickWipes = 0
	}
	if r.quickWipes >= pveQuickWipeLimit {
		return r.Round, false, true
	}
	r.pveDown = nil
	r.pveRestart = true
	return r.Round, true, true
}

// takeRestart reports, once, that the round now beginning is a checkpoint
// restart.
func (r *Room) takeRestart() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	restart := r.pveRestart
	r.pveRestart = false
	return restart
}

// restartStalled claims a round whose checkpoint restart the host never
// began, so the match can end instead of hanging.
func (r *Room) restartStalled(wipe roundPosition) (uint8, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.State != roomStatePlaying || r.finished || !r.roundEnded {
		return 0, false
	}
	if r.startedAt != wipe.startedAt || r.Round != wipe.number || r.roundAttempt != wipe.attempt {
		return 0, false
	}
	return r.Round, true
}

// The host ended a Run Away round (a checkpoint reached, or its timer).
func (r *Room) endRunawayRound() (uint8, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.State != roomStatePlaying || r.finished || r.Round == 0 || r.roundEnded {
		return 0, false
	}
	r.roundEnded = true
	// Every player is on the same side, regardless of their room team.
	for _, u := range r.Users {
		if !r.pveDown[u.ID] {
			return pveTeamPlayers, true
		}
	}
	return pveTeamAI, true
}

// ScoreRound credits the round's winner (0 = nobody) and clears the round's
// bomb and down state for the next one.
func (r *Room) ScoreRound(winner uint8) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.roundWins == nil {
		r.roundWins = map[uint8]int{}
	}
	if winner != 0 {
		r.roundWins[winner]++
	}
	r.bombTeam, r.bombWinner = 0, 0
	r.pveDown = nil
}

// RoundWins is how many rounds each team has won this match.
func (r *Room) RoundWins() map[uint8]int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := map[uint8]int{}
	for team, n := range r.roundWins {
		out[team] = n
	}
	return out
}

// endRound closes the current round: results, the round's winner, then the
// next round or, after the last, the match.
func (l *Lobby) endRound(room *Room, why string) {
	mode := l.mapMode(room)
	var winner uint8
	switch mode {
	case mapModeFreeForAll:
		if !room.InMatch() {
			return
		}
		users := room.Members()
		l.finishMatch(room, users, freeForAllLeader(room, users), 1, why)
		return
	case mapModeGhost:
		// Soul King is one round: GameServer.dll gives the mode five minutes
		// and the host reports the time-out. The winner is the Soul King.
		if !room.InMatch() {
			return
		}
		users := room.Members()
		l.finishMatch(room, users, ghostWinner(room, users), 1, why)
		return
	case mapModeDemolition:
		var ended bool
		winner, ended = room.endDemolitionRound(why == "time")
		if !ended {
			return
		}
	case mapModeRunaway:
		var ended bool
		winner, ended = room.endRunawayRound()
		if !ended {
			return
		}
	}
	l.advanceRound(room, mode, winner, why)
}

// startFreeForAllClock arms the Free for All time limit when the round
// begins. The HUD clock counts down the same ten minutes.
func (l *Lobby) startFreeForAllClock(room *Room) {
	if !room.StartFreeForAllClock() {
		return
	}
	position := room.roundPosition()
	after := l.after
	if after == nil {
		after = func(d time.Duration, f func()) { time.AfterFunc(d, f) }
	}
	after(freeForAllTimeLimit, func() {
		defer func() {
			if r := recover(); r != nil && l.logger != nil {
				l.logger.Error(fmt.Sprintf("game: free for all time limit panicked: %v", r))
			}
		}()
		l.freeForAllTimeUp(room, position)
	})
}

// freeForAllTimeUp ends the match for its sole leader. With the lead tied it
// starts sudden death instead: the first player to lead alone wins (see
// death). A match with nobody to break the tie just ends.
func (l *Lobby) freeForAllTimeUp(room *Room, position roundPosition) {
	if !room.InMatch() || room.roundPosition() != position || l.mapMode(room) != mapModeFreeForAll {
		return
	}
	users := room.Members()
	if len(users) < 2 || freeForAllLeader(room, users) != 0 {
		l.endRound(room, "time")
		return
	}
	if !room.StartSuddenDeath() {
		return
	}
	l.logger.Info(fmt.Sprintf("game: room %d time is up with the lead tied, sudden death", room.Number))
	// In-match chat goes over the match connections, like players' own lines.
	l.tellMatchPlayers(room, Message{ID: rmiNotifyGameChatAll,
		Body: notifyChatRow(noticeSpeaker, "Sudden death! The lead is tied: the next player to lead alone wins.", chatTypeDefault, 0)})
}

// freeForAllWinner returns the unique leader's one-based match seat.
// A tie (including a match with no kills) has no winner.
func freeForAllWinner(users []RoomUser) uint8 {
	var winner uint8
	var mostKills uint16
	for index, user := range users {
		switch {
		case user.Score.Kills > mostKills:
			mostKills = user.Score.Kills
			winner = uint8(index + 1)
		case user.Score.Kills == mostKills:
			winner = 0
		}
	}
	return winner
}

func (l *Lobby) advanceRound(room *Room, mode int, winner uint8, why string) {
	users := room.Members()
	if !usesTeamKillScore(mode) {
		l.tellMatch(room, Message{ID: rmiNotifyUserResultList, Body: userResultList(users)})
	}

	room.ScoreRound(winner)
	round, last := room.FinishRound()
	if last {
		if cut := room.ClampKills(room.MatchAge()); len(cut) > 0 {
			l.logger.Warn(fmt.Sprintf("game: room %d reported more kills than the match length allows, capped: %v", room.Number, cut))
			l.audit.log("kills_capped", map[string]interface{}{"match": l.matches.id(room.Number), "room": room.Number, "seats": cut})
			users = room.Members()
		}
		if room.Koth() {
			winner = winnerForScore(room.KothPoints())
		} else if usesTeamKillScore(mode) {
			team1, team2 := room.TeamKills()
			winner = winnerForScore(team1, team2)
		} else {
			winner = matchWinner(room, users, time.Now())
		}
		l.finishMatch(room, users, winner, round, why)
		return
	}

	l.logger.Info(fmt.Sprintf("game: room %d round %d over (team %d took it), %d next", room.Number, round, winner, round+1))
	if mode == mapModeDemolition {
		wins := room.RoundWins()
		l.tellMatch(room, gameScore(wins[1], wins[2], resultTeam(winner), 0, room.MatchAge()))
	}
	l.tellMatch(room, Message{ID: rmiNotifyRoundEnd})
	// The host requests the next round after NotifyRoundEnd in these modes.
	if mode != mapModeDemolition && mode != mapModeRunaway {
		l.tellMatch(room, Message{ID: rmiNotifyRoundBegin, Body: []byte{round + 1}})
	}
}

// bomb relays a Demolition bomb event and keeps it for the round's winner.
func (l *Lobby) bomb(session *Session, msg Message) error {
	room := sessionRoom(session)
	demolition := room != nil && l.mapMode(room) == mapModeDemolition
	if demolition && !isMatchHost(session, room) {
		return session.SendPlain(Message{ID: rmiAnswerBombOK})
	}
	if room != nil && len(msg.Body) >= 3 {
		room.RecordBomb(uint32(msg.Body[0]), msg.Body[2])
	}
	if err := l.relay("bomb", rmiAnswerBombOK, rmiNotifyBomb, 3, 3)(session, msg); err != nil {
		return err
	}
	if demolition && len(msg.Body) >= 3 && (msg.Body[2] == bombExploded || msg.Body[2] == bombDefused) {
		l.endRound(room, "bomb resolved")
	}
	return nil
}

// NotifyTeamScore 0x9229 [u8 team 1][u8 team 2] sets the host's team
// scores (host data +856 / +860, ZNetwork handler sub_100A4B60) and runs its
// HOST_GAME_SCORE callback (GameServer sub_101D7080), which broadcasts them to
// every player as the running score. Demolition counts rounds and TDM counts
// kills. NotifyGameScore also sends the final score and winner to the client.
const rmiNotifyTeamScore uint16 = 0x9229

func teamScoreRow(team1, team2 int) []byte {
	clamp := func(n int) byte {
		if n > 255 {
			return 255
		}
		return byte(n)
	}
	return []byte{clamp(team1), clamp(team2)}
}
