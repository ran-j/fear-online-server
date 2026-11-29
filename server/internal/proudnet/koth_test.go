package proudnet

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"

	"go-service-template/internal/models"
	"go-service-template/pkg/logger"

	"github.com/stretchr/testify/mock"
)

func TestKothTitle(t *testing.T) {
	for title, want := range map[string]bool{
		"King of the Hill": true, "KOTH 8v8": true, "king-of-the-hill": true, "[koth] rooftop": true,
		"F.E.A.R. Online": false, "gun game": false, "": false,
	} {
		if got := kothTitle(title); got != want {
			t.Errorf("kothTitle(%q) = %v, want %v", title, got, want)
		}
	}
}

func kothRoom() *Room {
	room := &Room{Number: 6, MapIndex: 515, Title: "koth", Dedicated: true, RoundLimit: 1, ObjectiveLimit: kothGoal, Users: []RoomUser{
		{ID: 11, Team: 1, SteamID: "a"}, {ID: 12, Team: 2, SteamID: "b"}, {ID: 13, Team: 1, SteamID: "c"},
	}}
	room.ResetMatch()
	room.StartKoth()
	room.NextRound()
	return room
}

func TestKothScoresTheTeamAloneOnTheHill(t *testing.T) {
	room := kothRoom()
	now := time.Now()
	score := func() (int, int, uint8) {
		t.Helper()
		a, b, holder, _, _, _ := room.kothScore()
		return a, b, holder
	}

	// No hill yet: standing anywhere scores nothing.
	room.kothOccupants(0b001)
	if a, b, holder := score(); a != 0 || b != 0 || holder != 0 {
		t.Fatalf("before the first hill: %d-%d, holder %d", a, b, holder)
	}
	if hill := room.kothAsk(now); hill != 1 {
		t.Fatalf("first hill asked = %d, want 1", hill)
	}
	if hill := room.kothAsk(now.Add(time.Second)); hill != 0 {
		t.Fatalf("asked for hill %d again a second later", hill)
	}
	if hill := room.kothAsk(now.Add(kothAskAgain)); hill != 1 {
		t.Fatalf("an unanswered request was repeated as hill %d, want 1", hill)
	}
	if ok, first := room.kothHillPlaced(1, now); !ok || !first {
		t.Fatalf("hill 1 placed: ok=%v first=%v", ok, first)
	}

	room.kothOccupants(0b001) // seat 1, team 1
	if a, b, holder := score(); a != 1 || b != 0 || holder != 1 {
		t.Fatalf("team 1 alone: %d-%d, holder %d", a, b, holder)
	}
	room.kothOccupants(0b011) // seats 1 and 2: both teams
	if a, b, holder := score(); a != 1 || b != 0 || holder != 0 {
		t.Fatalf("contested: %d-%d, holder %d", a, b, holder)
	}
	room.SetDown(11, true) // down in the lobby's books (Team Deathmatch never clears it): no matter
	if a, b, holder := score(); a != 1 || b != 0 || holder != 0 {
		t.Fatalf("contested, one marked down: %d-%d, holder %d", a, b, holder)
	}
	room.kothOccupants(0b010) // seat 1 died: the dedi stops reporting it
	if a, b, holder := score(); a != 1 || b != 1 || holder != 2 {
		t.Fatalf("team 1's player dead: %d-%d, holder %d", a, b, holder)
	}
	room.kothOccupants(0)
	if a, b, holder := score(); a != 1 || b != 1 || holder != 0 {
		t.Fatalf("empty hill: %d-%d, holder %d", a, b, holder)
	}

	// The minute is up: the next hill is asked for and the old one stops scoring.
	room.kothOccupants(0b100)
	if hill := room.kothAsk(now.Add(kothMoveEvery - time.Second)); hill != 0 {
		t.Fatalf("hill %d asked before the minute was up", hill)
	}
	if hill := room.kothAsk(now.Add(kothMoveEvery)); hill != 2 {
		t.Fatalf("after a minute asked for hill %d, want 2", hill)
	}
	if a, _, holder := score(); a != 1 || holder != 0 {
		t.Fatalf("scored on a hill that is moving: team 1 has %d, holder %d", a, holder)
	}
	room.kothOccupants(0b100) // a report for the old hill
	if ok, _ := room.kothHillPlaced(1, now); ok {
		t.Fatal("a late answer for hill 1 was taken as hill 2")
	}
	if a, _, _ := score(); a != 1 {
		t.Fatalf("an occupant report between hills scored: team 1 has %d", a)
	}
	if ok, first := room.kothHillPlaced(2, now.Add(kothMoveEvery)); !ok || first {
		t.Fatalf("hill 2 placed: ok=%v first=%v", ok, first)
	}
	room.kothOccupants(0b100) // seat 3, team 1
	if a, _, holder := score(); a != 2 || holder != 1 {
		t.Fatalf("on hill 2: team 1 has %d, holder %d", a, holder)
	}
}

func TestKothGoalWins(t *testing.T) {
	room := kothRoom()
	now := time.Now()
	room.kothAsk(now)
	room.kothHillPlaced(1, now)
	room.kothOccupants(0b010) // seat 2, team 2
	for i := 1; i <= kothGoal; i++ {
		_, b, _, winner, send, _ := room.kothScore()
		if b != i || !send {
			t.Fatalf("second %d: team 2 has %d, send=%v", i, b, send)
		}
		if (winner != 0) != (i == kothGoal) {
			t.Fatalf("second %d: winner %d", i, winner)
		}
	}
	if _, b, _, winner, _, _ := room.kothScore(); b != kothGoal || winner != 0 {
		t.Fatalf("past the goal: %d points, winner %d again", b, winner)
	}
}

// The whole exchange: the round begins, the dedi is asked for a hill, reports
// it and who stands on it, and the players' top bar gets the points.
func TestKothMatchFlow(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	lobby := &Lobby{logger: log, catalog: loadCatalog(t), matches: newMatchSessions()}
	var timers []func()
	lobby.after = func(_ time.Duration, f func()) { timers = append(timers, f) }
	room := &Room{Number: 6, MapIndex: 515, Title: "King of the Hill", Dedicated: true, RoundLimit: 1, ObjectiveLimit: kothGoal,
		Users: []RoomUser{{ID: 11, Team: 1, SteamID: "a"}, {ID: 12, Team: 2, SteamID: "b"}}}
	if !lobby.wantsKoth(room) {
		t.Fatal("a Team Deathmatch room titled King of the Hill does not want the mode")
	}
	room.ResetMatch()
	room.StartKoth()

	playerSide, playerConn := net.Pipe()
	dediSide, dediConn := net.Pipe()
	defer playerSide.Close()
	defer dediSide.Close()
	for _, c := range []net.Conn{playerSide, playerConn, dediSide, dediConn} {
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	}
	host := &Session{conn: dediConn, State: &sessionData{room: room, match: true, dedi: true}}
	player := &Session{conn: playerConn, State: &sessionData{room: room, match: true, player: models.Player{SteamID: "a"}}}
	lobby.matches.join(room.Number, host)
	lobby.matches.join(room.Number, player)

	done := make(chan error, 1)
	go func() {
		defer playerConn.Close()
		defer dediConn.Close()
		if err := lobby.beginRound(host, Message{ID: rmiRequestBeginRound}); err != nil {
			done <- err
			return
		}
		if err := lobby.occupy(host, Message{ID: rmiRequestOccupy, Body: []byte{1, 0, kothPlaced}}); err != nil {
			done <- err
			return
		}
		if err := lobby.occupy(host, Message{ID: rmiRequestOccupy, Body: []byte{0b01, 0, kothOccupants}}); err != nil {
			done <- err
			return
		}
		// A player's own control point request must not reach the hill.
		if err := lobby.occupy(player, Message{ID: rmiRequestOccupy, Body: []byte{0b10, 0, kothOccupants}}); err != nil {
			done <- err
			return
		}
		if len(timers) != 1 {
			t.Errorf("%d timers after the round began, want the hill's beat", len(timers))
			done <- nil
			return
		}
		timers[0]()
		done <- nil
	}()
	var dediRaw []byte
	dediRead := make(chan struct{})
	go func() { dediRaw, _ = io.ReadAll(dediSide); close(dediRead) }()
	playerRaw, err := io.ReadAll(playerSide)
	if err != nil {
		t.Fatal(err)
	}
	<-dediRead
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	var dediIDs []uint16
	var place, lean []byte
	var dediScores [][]byte
	for _, m := range readPlainMessages(t, dediRaw) {
		dediIDs = append(dediIDs, m.ID)
		switch m.ID {
		case rmiNotifyOccupy:
			if len(m.Body) == 3 && m.Body[1] == kothCmdLean {
				lean = m.Body
				if place != nil {
					t.Fatal("the lean came after the hill it is for")
				}
				continue
			}
			place = m.Body
		case rmiNotifyTeamScore:
			dediScores = append(dediScores, m.Body)
		case rmiNotifyGameChatAll:
			t.Fatal("the dedi was sent a chat notice, which is for players only")
		}
	}
	// The host is what puts the score on the players' HUD.
	if len(dediScores) != 2 || !bytes.Equal(dediScores[1], []byte{1, 0}) {
		t.Fatalf("score rows to the dedi %v, want 0-0 then 1-0", dediScores)
	}
	if !bytes.Equal(lean, []byte{kothMagic, kothCmdLean, 100}) {
		t.Fatalf("lean for the first hill %v, want none (a level score)", lean)
	}
	if !bytes.Equal(place, []byte{kothMagic, kothCmdPlace, 1}) {
		t.Fatalf("dedi messages %#x, hill command %v, want place hill 1", dediIDs, place)
	}
	var scores [][]byte
	chats := 0
	for _, m := range readPlainMessages(t, playerRaw) {
		switch m.ID {
		case rmiNotifyTeamScore:
			scores = append(scores, m.Body)
		case rmiNotifyGameChatAll:
			chats++
		case rmiNotifyOccupy:
			t.Fatal("a hill row was relayed to a player as a control point event")
		}
	}
	if chats != 2 {
		t.Fatalf("players got %d notices, want the rules and the hill being up", chats)
	}
	if len(scores) != 2 || !bytes.Equal(scores[0], []byte{0, 0}) || !bytes.Equal(scores[1], []byte{1, 0}) {
		t.Fatalf("top bar rows %v, want 0-0 then 1-0", scores)
	}
	if a, b := room.KothPoints(); a != 1 || b != 0 {
		t.Fatalf("points %d-%d, want 1-0", a, b)
	}
	if len(timers) != 2 {
		t.Fatalf("%d timers, want the next beat queued", len(timers))
	}
}

func TestKothTimeUpGoesToTheTeamWithMorePoints(t *testing.T) {
	room := kothRoom()
	now := time.Now()
	room.kothAsk(now)
	room.kothHillPlaced(1, now)
	room.kothOccupants(0b010)
	room.kothScore()
	room.Users[0].Score.Kills = 30 // team 1 has the kills, team 2 the hill
	if got := winnerForScore(room.KothPoints()); got != 2 {
		t.Fatalf("winner on points = team %d, want 2", got)
	}
}

// The host screen's King of the Hill entries are the Team Deathmatch maps
// again, 7000 higher: such a room plays the mode whatever its title is.
func TestKothMapEntries(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	lobby := &Lobby{logger: log, catalog: loadCatalog(t), matches: newMatchSessions()}
	entries := 0
	for index, info := range lobby.catalog.Maps {
		if !kothMap(index) {
			continue
		}
		entries++
		base, ok := lobby.catalog.Maps[index-7000]
		if !ok || base.MapMode != mapModeTeamDeathmatch || info.MapMode != mapModeTeamDeathmatch || info.MapName != base.MapName {
			t.Errorf("map %d is not the Team Deathmatch map %d again: %+v", index, index-7000, info)
		}
		room := &Room{Number: 1, MapIndex: index, Title: "F.E.A.R. Online"}
		if !lobby.wantsKoth(room) {
			t.Errorf("a room on map %d does not play King of the Hill", index)
		}
	}
	if entries != 11 {
		t.Fatalf("%d King of the Hill map entries, want 11", entries)
	}
	if lobby.wantsKoth(&Room{Number: 1, MapIndex: 515, Title: "F.E.A.R. Online"}) {
		t.Fatal("a plain Team Deathmatch room plays King of the Hill")
	}
}

func TestKothLeanFavoursTheTeamBehind(t *testing.T) {
	for _, c := range []struct{ team1, team2, want int }{
		{0, 0, 0},
		{10, 10, 0},
		{31, 0, 14},           // team 1 leads: towards team 2's spawn
		{0, 31, -14},          // and the other way round
		{kothGoal / 4, 0, 29}, // a quarter of the goal is (all but) the full lean
		{200, 20, kothLeanMost},
		{20, 200, -kothLeanMost},
	} {
		if got := kothLean(c.team1, c.team2); got != c.want {
			t.Errorf("kothLean(%d, %d) = %d, want %d", c.team1, c.team2, got, c.want)
		}
	}
}
