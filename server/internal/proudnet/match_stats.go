package proudnet

import (
	"encoding/binary"
	"fmt"
	"sort"
	"strings"
)

// Per-match ping statistics. The match host reports every player's ping
// every few seconds (RequestDediUserPing 0x909C [u8 seat][u16 ms]) and
// players report their own (RequestUserPing 0x909B [u16 ms]). The reports
// are relayed to the scoreboard; these summaries keep a record of them for
// the log and the audit file, one line per match instead of one per report.

// maxRecordedPing drops nonsense samples (the client shows 999 for "no
// reply yet", and a u16 can carry anything).
const maxRecordedPing = 5000

type pingStat struct {
	sum, samples uint64
	min, max     uint16
}

// RecordPing adds one ping sample for a player in the current match.
func (r *Room) RecordPing(name string, ms uint16) {
	if name == "" || ms == 0 || ms > maxRecordedPing {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pings == nil {
		r.pings = map[string]*pingStat{}
	}
	s := r.pings[name]
	if s == nil {
		s = &pingStat{min: ms, max: ms}
		r.pings[name] = s
	}
	s.sum += uint64(ms)
	s.samples++
	if ms < s.min {
		s.min = ms
	}
	if ms > s.max {
		s.max = ms
	}
}

// PingSummary returns each player's average, lowest and highest ping this
// match, for the audit file.
func (r *Room) PingSummary() map[string]map[string]int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.pings) == 0 {
		return nil
	}
	out := make(map[string]map[string]int, len(r.pings))
	for name, s := range r.pings {
		out[name] = map[string]int{
			"avg":     int(s.sum / s.samples),
			"min":     int(s.min),
			"max":     int(s.max),
			"samples": int(s.samples),
		}
	}
	return out
}

// pingLine is the summary as one readable log line.
func pingLine(summary map[string]map[string]int) string {
	names := make([]string, 0, len(summary))
	for name := range summary {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		s := summary[name]
		parts = append(parts, fmt.Sprintf("%s avg %dms (min %d, max %d, %d samples)", name, s["avg"], s["min"], s["max"], s["samples"]))
	}
	return strings.Join(parts, "; ")
}

// logMatchPings writes the match's ping summary to the log and returns it
// for the audit entry.
func (l *Lobby) logMatchPings(room *Room) map[string]map[string]int {
	summary := room.PingSummary()
	if summary != nil {
		l.logger.Info(fmt.Sprintf("ping: room %d match: %s", room.Number, pingLine(summary)))
	}
	return summary
}

// recordHostPing notes a host ping report [u8 seat][u16 ms] for the player
// in that seat.
func (l *Lobby) recordHostPing(room *Room, body []byte) {
	if len(body) < 3 {
		return
	}
	room.RecordPing(l.matchSeatName(room, body[0]), binary.LittleEndian.Uint16(body[1:3]))
}

// matchSeatName finds the player in a match seat (the host's game user id).
func (l *Lobby) matchSeatName(room *Room, seat uint8) string {
	if seat == 0 {
		return ""
	}
	members := room.Members()
	for _, member := range l.matches.in(room.Number) {
		if sessionIsDedi(member) {
			continue
		}
		s := sessionWireSeat(member)
		if s == 0 {
			s = seatIndex(members, sessionRoomUser(member))
		}
		if s == seat {
			if player, ok := resolvePlayer(member); ok {
				return player.Name
			}
		}
	}
	return ""
}

// auditMatchLeave records a player leaving a match early: "quit" when the
// client asked to leave, "dropped" when its connection closed without
// asking (a crash, a lost connection or a killed game).
func (l *Lobby) auditMatchLeave(room *Room, session *Session, how string) {
	player, ok := resolvePlayer(session)
	if !ok || player.SteamID == "" || sessionIsDedi(session) || !room.InMatch() {
		return
	}
	l.audit.log("match_leave", map[string]interface{}{"match": l.matches.id(room.Number), "room": room.Number,
		"map": room.MapIndex, "player": player.Name, "steam": player.SteamID, "how": how,
		"seconds": int(room.MatchAge().Seconds())})
}
