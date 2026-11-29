package proudnet

import (
	"fmt"
	"strings"
	"time"
)

// King of the Hill: a Team Deathmatch whose score is the time a team spends
// alone on a zone ("the hill") that moves around the map. A team scores one
// point for every second only its players stand on the hill; the first team
// to kothGoal points wins, and the hill moves every kothMoveEvery.
//
// The lobby keeps the score and decides when the hill moves. The dedicated
// server's ZNetwork proxy (dlls_stubs/znetwork_stub/proxy.c, "king of the
// hill") puts the hill somewhere players have walked, shows it (the game's
// own blue control point glow plus a HUD marker) and reports who stands on
// it. The two talk through the control point messages, which Team Deathmatch
// never uses:
//
//	lobby -> dedi  NotifyOccupy 0x9255  [kothMagic][kothCmdPlace][hill number]
//	                                    [kothMagic][kothCmdLean][100 + lean]
//	dedi -> lobby  RequestOccupy 0x9097 [seats 1-8][seats 9-16][kothOccupants]
//	                                    [hill number][0][kothPlaced]
//
// Players are never sent these rows. Their top bar shows the hill points: in
// King of the Hill NotifyTeamScore carries them instead of the teams' kills
// (one byte per team, which is why the goal is 250). The row has to go to the
// dedicated server as well: a client only stores it (ZNetwork sub_100A4B60
// calls the score callback on the host alone), and it is the host's
// GameServer.dll that passes the score on to every player's HUD.
//
// A room plays King of the Hill when it is on a dedicated server and either
// uses one of the King of the Hill entries of the map table (kothMap) or is a
// Team Deathmatch whose title says so ("king of the hill", "koth").
const (
	kothGoal       = 250
	kothMoveEvery  = time.Minute
	kothTick       = time.Second
	kothAskAgain   = 40 * time.Second // the dedi has not placed the hill it was asked for
	kothScoreEvery = 5                // ticks between score rows when nothing changed (late joiners)

	kothMagic    byte = 0xFB
	kothCmdPlace byte = 1
	kothCmdStop  byte = 2
	kothCmdLean  byte = 3 // [100 + lean]: which side of the map the next hill should favour
	// dediCmdRestartFade (not King of the Hill, same channel): a scenario
	// round was restarted after a wipe; the worker tells the players' screens
	// to fade back in. Dying in the first part of Act01Ms02 left the screen
	// black for good after the restart.
	dediCmdRestartFade byte = 4
	// dediCmdTurretExit (same channel): take the player in seat [value] off
	// the turret they operate. On the dedicated servers the action key did
	// not get a player off Fire Storm's APC turret (owner, 2026-11-28); the
	// player's /exit in chat asks the worker to do it.
	dediCmdTurretExit byte = 5
	// dediCmdRestartComing (same channel): round [value] is about to be ended
	// for a checkpoint restart. GameServer's round start puts the team back
	// in the round's first area; told beforehand, the worker keeps the area
	// the level had moved them to (Act01Ms02's RoundAreaPve checkpoints).
	dediCmdRestartComing byte = 6
	kothLeanMost              = 30
	kothOccupants        byte = 0xF0
	kothPlaced           byte = 0xF1
)

func kothTitle(title string) bool {
	title = strings.ToLower(title)
	squeezed := strings.NewReplacer(" ", "", "-", "", "_", "").Replace(title)
	return strings.Contains(squeezed, "kingofthehill") || strings.Contains(squeezed, "koth")
}

// kothMap: the King of the Hill entries of the map table are the Team
// Deathmatch maps again, 7000 higher (7515 is 515's map). The client lists
// them as their own "King of the Hill" mode on the host screen
// (Common.ModeInfo.IsKothRow in mp.gfx / main.gfx); to everything else they
// are Team Deathmatch maps.
func kothMap(mapIndex uint32) bool { return mapIndex >= 7000 && mapIndex < 8000 }

// wantsKoth: the room would play King of the Hill if it had a dedicated server.
func (l *Lobby) wantsKoth(room *Room) bool {
	return l.mapMode(room) == mapModeTeamDeathmatch && (kothMap(room.MapIndex) || kothTitle(room.Title))
}

func (l *Lobby) kothRoomNotice(session *Session, room *Room) {
	if l.wantsKoth(room) {
		_ = session.SendPlain(Message{ID: rmiNotifyChat, Body: noticeRow(fmt.Sprintf(
			"This room plays King of the Hill: hold the glowing zone to score a point a second, first team to %d wins. The zone moves every minute.", kothGoal))})
	}
}

// kothState is a room's King of the Hill match.
type kothState struct {
	on      bool
	points  [3]int    // by team (1, 2)
	inside  uint16    // seats on the hill, as last reported
	hill    uint8     // number of the hill in place (0: none yet)
	asked   uint8     // number of the hill the dedi was last asked for
	askedAt time.Time // when
	moveAt  time.Time // when the hill in place moves
	ticks   int
	holder  uint8 // team alone on the hill at the last beat, for the log
}

// StartKoth turns the match that was just reset into a King of the Hill.
func (r *Room) StartKoth() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.koth = kothState{on: true}
}

func (r *Room) Koth() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.koth.on
}

// KothPoints is each team's hill points.
func (r *Room) KothPoints() (team1, team2 int) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.koth.points[1], r.koth.points[2]
}

// kothOccupants records who the dedi sees on the hill (living players, by
// seat). It reports whether that is a change.
func (r *Room) kothOccupants(mask uint16) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.koth.on && r.koth.hill != 0 && r.koth.hill == r.koth.asked && r.koth.inside != mask {
		r.koth.inside = mask
		return true
	}
	return false
}

// kothHillPlaced records that the dedi put hill number in place. It reports
// whether that is the hill it was asked for (a late answer for an older one
// is dropped) and whether it is the first of the match.
func (r *Room) kothHillPlaced(number uint8, now time.Time) (ok, first bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.koth.on || number == 0 || number != r.koth.asked || number == r.koth.hill {
		return false, false
	}
	first = r.koth.hill == 0 && number == 1
	r.koth.hill = number
	r.koth.inside = 0
	r.koth.moveAt = now.Add(kothMoveEvery)
	return true, first
}

// kothAsk picks the hill to ask the dedi for now: the first one, the next one
// when the minute is up, or the same one again when the dedi never answered.
// 0 means there is nothing to ask.
func (r *Room) kothAsk(now time.Time) uint8 {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := &r.koth
	if !k.on {
		return 0
	}
	switch {
	case k.asked == 0:
		k.asked = 1
	case k.asked == k.hill && !now.Before(k.moveAt):
		k.asked++
		if k.asked == 0 {
			k.asked = 1
		}
		k.inside = 0 // nobody scores on a hill that is about to go
	case k.asked != k.hill && now.Sub(k.askedAt) >= kothAskAgain:
	default:
		return 0
	}
	k.askedAt = now
	return k.asked
}

// kothScore gives the team alone on the hill its point for this second.
// holder is that team (0: nobody, or both teams) and changed whether it is
// another one than a second ago. send says the players' score row is due;
// winner is the team that reached the goal.
func (r *Room) kothScore() (team1, team2 int, holder, winner uint8, send, changed bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := &r.koth
	if !k.on || r.State != roomStatePlaying || r.finished {
		return 0, 0, 0, 0, false, false
	}
	var present [3]bool
	if k.hill != 0 && k.hill == k.asked {
		for seat := 1; seat <= 16 && seat <= len(r.Users); seat++ {
			user := r.Users[seat-1]
			// The dedi reports living players only, so no check of who is down here.
			if k.inside&(1<<(seat-1)) != 0 && (user.Team == 1 || user.Team == 2) {
				present[user.Team] = true
			}
		}
	}
	switch {
	case present[1] && !present[2]:
		holder = 1
	case present[2] && !present[1]:
		holder = 2
	}
	k.ticks++
	send = k.ticks%kothScoreEvery == 0
	if holder != 0 && k.points[holder] < kothGoal {
		k.points[holder]++
		send = true
		if k.points[holder] >= kothGoal {
			winner = holder
		}
	}
	changed = holder != k.holder
	k.holder = holder
	return k.points[1], k.points[2], holder, winner, send, changed
}

// kothLean is how far the next hill should sit towards a team's side of the
// map, for the proxy's weighted draw: the team that is behind gets the hill
// nearer its own spawn. Positive is towards team 2's spawn (team 1 leads), in
// hundredths of the way from the middle to a base, kothLeanMost at most: a
// lead of a quarter of the goal is the full lean. The draw stays random and
// centred on the middle; this only tilts it.
func kothLean(team1, team2 int) int {
	lean := (team1 - team2) * kothLeanMost * 4 / kothGoal
	if lean > kothLeanMost {
		lean = kothLeanMost
	}
	if lean < -kothLeanMost {
		lean = -kothLeanMost
	}
	return lean
}

// kothTellDedi sends a hill command to the room's dedicated server only.
func (l *Lobby) kothTellDedi(room *Room, command, hill byte) {
	for _, member := range l.matches.in(room.Number) {
		if sessionIsDedi(member) {
			if err := member.SendPlain(Message{ID: rmiNotifyOccupy, Body: []byte{kothMagic, command, hill}}); err != nil {
				l.logger.Error(fmt.Sprintf("koth: room %d hill command to the dedi: %v", room.Number, err))
			}
		}
	}
}

func (l *Lobby) kothTellPlayers(room *Room, text string) {
	l.tellMatchPlayers(room, Message{ID: rmiNotifyGameChatAll, Body: notifyChatRow(noticeSpeaker, text, chatTypeDefault, 0)})
}

// kothBegin starts the hill when the round begins.
func (l *Lobby) kothBegin(room *Room) {
	l.kothTellPlayers(room, fmt.Sprintf(
		"King of the Hill: hold the glowing zone to score a point a second. First team to %d wins. The zone appears in a moment and moves every minute.", kothGoal))
	l.tellMatch(room, Message{ID: rmiNotifyTeamScore, Body: teamScoreRow(0, 0)})
	l.kothStep(room, room.roundPosition())
}

// kothStep is the once-a-second beat of a King of the Hill match: score,
// tell the players, end the match at the goal, move the hill when due.
func (l *Lobby) kothStep(room *Room, position roundPosition) {
	if !room.InMatch() || room.roundPosition() != position || !room.Koth() {
		return
	}
	team1, team2, holder, winner, send, changed := room.kothScore()
	if changed {
		l.logger.Info(fmt.Sprintf("koth: room %d hill held by team %d (0 = nobody or both), score %d-%d", room.Number, holder, team1, team2))
	}
	if send {
		l.tellMatch(room, Message{ID: rmiNotifyTeamScore, Body: teamScoreRow(team1, team2)})
	}
	if winner != 0 {
		l.finishMatch(room, room.Members(), winner, 1, "hill held")
		return
	}
	if hill := room.kothAsk(time.Now()); hill != 0 {
		l.kothTellDedi(room, kothCmdLean, byte(100+kothLean(team1, team2)))
		l.kothTellDedi(room, kothCmdPlace, hill)
	}
	l.later(kothTick, "king of the hill", func() { l.kothStep(room, position) })
}

// kothReport handles a row from the dedi's proxy. It reports whether the
// message was one (and so must not go to the players as a control point event).
func (l *Lobby) kothReport(session *Session, room *Room, body []byte) bool {
	if room == nil || !room.Koth() {
		return false
	}
	if !sessionIsDedi(session) || len(body) < 3 {
		return true
	}
	switch body[2] {
	case kothOccupants:
		if mask := uint16(body[0]) | uint16(body[1])<<8; room.kothOccupants(mask) {
			l.logger.Info(fmt.Sprintf("koth: room %d seats on the hill: %016b", room.Number, mask))
		}
	case kothPlaced:
		if ok, first := room.kothHillPlaced(body[0], time.Now()); ok {
			l.logger.Info(fmt.Sprintf("koth: room %d hill %d is in place", room.Number, body[0]))
			if first {
				l.kothTellPlayers(room, "The hill is up: follow the marker to the glowing zone.")
			} else {
				l.kothTellPlayers(room, "The hill has moved: follow the marker.")
			}
		}
	}
	return true
}
