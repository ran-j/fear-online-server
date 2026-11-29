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

func demolitionRoom() *Room {
	// Seat 2's original user left, so seats and ids differ: seat 2 is user 3.
	return &Room{Users: []RoomUser{{ID: 1, Team: 1}, {ID: 3, Team: 2}, {ID: 4, Team: 1}, {ID: 5, Team: 2}}}
}

func TestDemolitionBombDecidesTheRound(t *testing.T) {
	room := demolitionRoom()
	room.ResetMatch()
	room.NextRound()
	room.RecordBomb(1, bombPlanted)
	room.RecordBomb(1, bombExploded)
	if got, ended := room.endDemolitionRound(false); !ended || got != 1 {
		t.Fatalf("exploded bomb: round to team %d, want the planters (1)", got)
	}
	room.ScoreRound(1)
	room.FinishRound()
	if _, ended := room.endDemolitionRound(true); ended {
		t.Fatal("late timeout scored the round a second time")
	}
	room.NextRound()

	room.RecordBomb(3, bombPlanted) // seat 3 = user 4, team 1
	room.SetDown(1, true)
	room.SetDown(4, true)
	if _, ended := room.endDemolitionRound(false); ended {
		t.Fatal("attackers eliminated while their bomb is still active")
	}
	room.RecordBomb(2, bombDefused)  // seat 2 = user 3, team 2
	room.RecordBomb(0, bombExploded) // too late, already defused
	if got, ended := room.endDemolitionRound(false); !ended || got != 2 {
		t.Fatalf("defused bomb: round to team %d, want the defusers (2)", got)
	}
	room.ScoreRound(2)
	room.FinishRound()
	room.NextRound()

	// No bomb: team 2 wiped out.
	room.SetDown(3, true)
	room.SetDown(5, true)
	if got, ended := room.endDemolitionRound(false); !ended || got != 1 {
		t.Fatalf("elimination: round to team %d, want 1", got)
	}
	room.ScoreRound(1)
	room.FinishRound()
	room.NextRound()

	if got, ended := room.endDemolitionRound(false); ended {
		t.Fatalf("a fresh round already has winner %d", got)
	}
	// Team 2 has more kills but team 1 won two rounds of three.
	room.Users[1].Score.Kills = 20
	if got := matchWinner(room, room.Members(), time.Now()); got != 1 {
		t.Fatalf("match to team %d, want 1 on rounds", got)
	}
}

func TestRunawayRoundsGoToSurvivors(t *testing.T) {
	room := &Room{Users: []RoomUser{{ID: 1, Team: 1}, {ID: 2, Team: 1}}}
	room.ResetMatch()
	room.NextRound()
	room.SetDown(1, true)
	if got, ended := room.endRunawayRound(); !ended || got != pveTeamPlayers {
		t.Fatalf("one survivor: round to %d, want the players", got)
	}
	room.ScoreRound(pveTeamPlayers)
	room.FinishRound()
	room.NextRound()
	room.SetDown(1, true)
	room.SetDown(2, true)
	if got, ended := room.endRunawayRound(); !ended || got != pveTeamAI {
		t.Fatalf("nobody left: round to %d, want the AI", got)
	}
}

func TestRunawayRoundEndDoesNotEndTheMatch(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	lobby := &Lobby{logger: log, catalog: loadCatalog(t), matches: newMatchSessions()}
	room := &Room{Number: 4, MapIndex: 423, RoundLimit: 5, Users: []RoomUser{{ID: 1, Team: 1}}}
	if lobby.mapMode(room) != mapModeRunaway || lobby.isPvE(room) {
		t.Fatal("map 423 should be Run Away and not PvE")
	}

	room.ResetMatch()
	room.NextRound()
	lobby.endRound(room, "rounds played")
	if room.Round != 2 || !room.TryFinish() {
		t.Fatalf("after round 1 of 5: round %d, the match must still be running", room.Round)
	}
	if wins := room.RoundWins(); wins[pveTeamPlayers] != 1 {
		t.Fatalf("round wins %v, want the surviving players credited", wins)
	}
}

// wipeLobby is a lobby with one player in a match on mapIndex, in round two,
// whose timers are collected instead of run.
func wipeLobby(t *testing.T, mapIndex uint32) (*Lobby, *Room, *[]func()) {
	t.Helper()
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	lobby := &Lobby{logger: log, catalog: loadCatalog(t), matches: newMatchSessions()}
	timers := &[]func(){}
	lobby.after = func(_ time.Duration, callback func()) { *timers = append(*timers, callback) }
	room := &Room{Number: 4, MapIndex: mapIndex, RoundLimit: 5, Dedicated: true, Users: []RoomUser{
		{ID: 9, SteamID: "player"},
	}}
	room.ResetMatch()
	room.NextRound()
	room.FinishRound()
	room.NextRound()
	return lobby, room, timers
}

// A wipe puts the players back at the start of the round they died in. It
// used to end a scenario as failed, and to move a Run Away match on to the
// next round, which skipped the part of the map the players never finished.
// (On Run Away the worker's proxy also puts the round's fire back.)
func TestWipeRestartsTheRoundFromItsCheckpoint(t *testing.T) {
	for name, mapIndex := range map[string]uint32{"scenario": 704, "run away": 423} {
		t.Run(name, func(t *testing.T) {
			lobby, room, timers := wipeLobby(t, mapIndex)
			client, conn := net.Pipe()
			defer client.Close()
			_ = client.SetDeadline(time.Now().Add(2 * time.Second))
			_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
			host := &Session{conn: conn, State: &sessionData{room: room, match: true, dedi: true}}
			player := &Session{conn: conn, State: &sessionData{
				room: room, match: true, player: models.Player{SteamID: "player"},
			}}
			lobby.matches.join(room.Number, player)
			done := make(chan error, 1)
			go func() {
				defer conn.Close()
				body := make([]byte, deathReportBytes)
				body[1] = 1 // AI killed the player in seat 1.
				if err := lobby.death(host, Message{ID: rmiRequestDeath, Body: body}); err != nil {
					done <- err
					return
				}
				if len(*timers) != 1 {
					t.Errorf("%d timers after the wipe, want the defeat check", len(*timers))
					done <- nil
					return
				}
				(*timers)[0]()
				done <- lobby.beginRound(host, Message{ID: rmiRequestBeginRound})
			}()
			raw, err := io.ReadAll(client)
			if err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			msgs := readPlainMessages(t, raw)
			want := []uint16{rmiAnswerDeathOK, rmiNotifyDeath, rmiNotifyGameUserInfo, rmiNotifyGameChatAll, rmiNotifyRoundEnd,
				rmiAnswerBeginRoundOK, rmiNotifyRoundBegin}
			if len(msgs) != len(want) {
				t.Fatalf("got %v, want exactly one round end and begin", msgs)
			}
			for i, id := range want {
				if msgs[i].ID != id {
					t.Fatalf("message %d = %#x, want %#x", i, msgs[i].ID, id)
				}
			}
			if !bytes.Equal(msgs[len(msgs)-1].Body, []byte{2}) {
				t.Fatalf("round begin body = %v, want round two again", msgs[len(msgs)-1].Body)
			}
			if wins := room.RoundWins(); !room.InMatch() || room.Round != 2 || wins[pveTeamAI] != 0 {
				t.Fatalf("after the restart: running=%v, round %d, wins=%v", room.InMatch(), room.Round, wins)
			}
			if room.AllDown([]uint32{9}) {
				t.Fatal("the player is still counted as down after the restart")
			}
			// The watchdog finds the round begun again and leaves the match alone.
			if len(*timers) != 2 {
				t.Fatalf("%d timers, want the defeat check and the restart watchdog", len(*timers))
			}
			(*timers)[1]()
			if !room.InMatch() {
				t.Fatal("the watchdog ended a match whose round restarted")
			}
		})
	}
}

func TestWipeChecksApplyOnlyToTheirOwnAttempt(t *testing.T) {
	room := &Room{Users: []RoomUser{{ID: 1}}}
	room.ResetMatch()
	room.NextRound()
	room.SetDown(1, true)
	position := room.roundPosition()
	seats := []uint32{1}
	now := time.Now().Add(time.Minute)

	room.SetDown(1, false)
	if _, _, ok := room.retryRound(position, seats, now); ok {
		t.Fatal("the player revived before the defeat check")
	}

	// The same round begun again is a different attempt.
	room.SetDown(1, true)
	if _, retry, ok := room.retryRound(position, seats, now); !ok || !retry {
		t.Fatal("a standing wipe did not restart the round")
	}
	if _, _, ok := room.retryRound(position, seats, now); ok {
		t.Fatal("one wipe restarted the round twice")
	}
	room.NextRound()
	room.SetDown(1, true)
	if _, _, ok := room.retryRound(position, seats, now); ok {
		t.Fatal("a delayed defeat check restarted a later attempt")
	}
	if _, stalled := room.restartStalled(position); stalled {
		t.Fatal("the watchdog of an earlier attempt claimed this one")
	}
}

func TestRepeatedQuickWipesEndTheMission(t *testing.T) {
	room := &Room{Users: []RoomUser{{ID: 1}}}
	room.ResetMatch()
	seats := []uint32{1}
	wipe := func(after time.Duration) (retry bool) {
		t.Helper()
		room.NextRound()
		room.SetDown(1, true)
		_, retry, ok := room.retryRound(room.roundPosition(), seats, time.Now().Add(after))
		if !ok {
			t.Fatal("wipe not taken")
		}
		return retry
	}
	// Slow wipes can go on for ever.
	for i := 0; i < 10; i++ {
		if !wipe(pveQuickWipe + time.Second) {
			t.Fatalf("wipe %d after a real attempt ended the mission", i+1)
		}
	}
	// A slow one in between resets the count.
	if !wipe(time.Second) || !wipe(time.Second) || !wipe(time.Minute) || !wipe(time.Second) || !wipe(time.Second) {
		t.Fatal("two quick wipes ended the mission")
	}
	if wipe(time.Second) {
		t.Fatalf("%d wipes right after the restart did not end the mission", pveQuickWipeLimit)
	}
}

func TestStalledRestartEndsTheMatch(t *testing.T) {
	lobby, room, timers := wipeLobby(t, 704)
	room.SetDown(9, true)
	client, conn := net.Pipe()
	defer client.Close()
	defer conn.Close()
	go func() { _, _ = io.Copy(io.Discard, client) }()
	player := &Session{conn: conn, State: &sessionData{room: room, match: true, player: models.Player{SteamID: "player"}}}
	lobby.matches.join(room.Number, player)
	lobby.checkScenarioDefeat(room)
	if len(*timers) != 1 {
		t.Fatalf("%d timers, want the defeat check", len(*timers))
	}
	(*timers)[0]()
	if len(*timers) != 2 || !room.InMatch() {
		t.Fatalf("after the defeat check: %d timers, running=%v", len(*timers), room.InMatch())
	}
	// The host never asks to begin the round again.
	(*timers)[1]()
	if room.InMatch() {
		t.Fatal("a restart the host never began left the match hanging")
	}
}

func TestSearchUserClanRow(t *testing.T) {
	clan := models.Clan{Name: "raven", Level: 3, Members: []models.ClanMember{{SteamID: "a"}, {SteamID: "b"}}}
	row := searchUserClan(clan, 1, 0)
	name, n, err := ReadProudString(row, 0)
	if err != nil || name != "raven" {
		t.Fatalf("name %q %v", name, err)
	}
	tail := row[n:]
	if len(tail) != 4+4+4+1+8+3 {
		t.Fatalf("row after the name is %d bytes, want 24", len(tail))
	}
	if tail[21] != 3 || tail[22] != 2 || tail[23] < 2 {
		t.Fatalf("level/count/max %v", tail[21:])
	}
}

func TestMapQuestListSplitsMapsAndKeepsOldTotals(t *testing.T) {
	p := models.Player{Records: models.Records{
		// 5 PvP games in total, 3 of them on tracked maps; 2 PvE runs, both tracked.
		PvP:  models.PvPRecord{Games: 5, Win: 3, Lose: 2, Kill: 30, Death: 10},
		PvE:  models.PvERecord{Games: 2, Complete: 1, NpcKill: 40, Death: 2},
		Maps: []models.MapRecord{{Map: 515, Win: 2, Lose: 1, Kill: 20, Death: 6}, {Map: 423, PvE: true, Win: 1, Lose: 1, Kill: 40, Death: 2}},
	}}
	body := mapQuestList(p)
	n, off, err := DecodeVarInt(body, 0)
	if err != nil || n != 3 {
		t.Fatalf("%d rows (%v), want 515, 423 and the legacy PvP row", n, err)
	}
	rowLen := 2 + 11*4
	if len(body)-off != n*rowLen {
		t.Fatalf("body %d bytes for %d rows", len(body)-off, n)
	}
	u16 := func(i int) uint16 { return uint16(body[i]) | uint16(body[i+1])<<8 }
	u32 := func(i int) uint32 { return uint32(u16(i)) | uint32(u16(i+2))<<16 }
	legacy := off + 2*rowLen
	if u16(legacy) != mapQuestPvPMap || u32(legacy+2) != 1 || u32(legacy+10) != 1 || u32(legacy+14) != 10 {
		t.Fatalf("legacy row map %d win %d lose %d kill %d, want the 1 win, 1 loss, 10 kills not on a map", u16(legacy), u32(legacy+2), u32(legacy+10), u32(legacy+14))
	}
	if empty := mapQuestList(models.Player{}); len(empty) < 1 || empty[0] != 2 {
		t.Fatalf("a new player still gets the two placeholder rows, got %x", empty)
	}
}

func TestHeadshotsCountForTheKiller(t *testing.T) {
	room := &Room{Users: []RoomUser{{ID: 1, Team: 1}, {ID: 2, Team: 2}}}
	room.RecordDeath(1, 2, 0)
	room.RecordHeadshot(1)
	if u, _ := room.Member(1); u.Score.Headshots != 1 || u.Score.Kills != 1 {
		t.Fatalf("killer score %+v", u.Score)
	}
}

func TestRunawayCountsPlayersOnEitherTeam(t *testing.T) {
	room := &Room{Users: []RoomUser{{ID: 1, Team: 1}, {ID: 2, Team: 2}}}
	room.ResetMatch()
	room.NextRound()
	room.SetDown(1, true)
	if got, ended := room.endRunawayRound(); !ended || got != pveTeamPlayers {
		t.Fatalf("player 2 (team 2) still up: round to %d, want the players", got)
	}
	room.ScoreRound(pveTeamPlayers)
	room.FinishRound()
	room.NextRound()
	room.SetDown(1, true)
	room.SetDown(2, true)
	if got, ended := room.endRunawayRound(); !ended || got != pveTeamAI {
		t.Fatalf("everyone down: round to %d, want the AI", got)
	}
}

// Before a checkpoint restart ends the round, the match's dedicated server is
// told it is coming (it keeps the area the team had reached), and after the
// round begins again it gets the restart command for that round.
func TestWipeTellsTheWorkerARestartIsComing(t *testing.T) {
	lobby, room, timers := wipeLobby(t, 704)
	client, conn := net.Pipe()
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(2 * time.Second))
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	host := &Session{conn: conn, State: &sessionData{room: room, match: true, dedi: true}}
	player := &Session{conn: conn, State: &sessionData{room: room, match: true, player: models.Player{SteamID: "player"}}}
	lobby.matches.join(room.Number, host)
	lobby.matches.join(room.Number, player)
	done := make(chan error, 1)
	go func() {
		defer conn.Close()
		body := make([]byte, deathReportBytes)
		body[1] = 1
		if err := lobby.death(host, Message{ID: rmiRequestDeath, Body: body}); err != nil {
			done <- err
			return
		}
		(*timers)[0]()
		done <- lobby.beginRound(host, Message{ID: rmiRequestBeginRound})
	}()
	raw, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	coming, ended, began, fade := -1, -1, -1, -1
	for i, msg := range readPlainMessages(t, raw) {
		switch {
		case msg.ID == rmiNotifyOccupy && bytes.Equal(msg.Body, []byte{kothMagic, dediCmdRestartComing, 2}):
			coming = i
		case msg.ID == rmiNotifyOccupy && bytes.Equal(msg.Body, []byte{kothMagic, dediCmdRestartFade, 2}):
			fade = i
		case msg.ID == rmiNotifyRoundEnd:
			ended = i
		case msg.ID == rmiNotifyRoundBegin:
			began = i
		}
	}
	if coming < 0 || ended < 0 || began < 0 || fade < 0 || !(coming < ended && ended < began && began < fade) {
		t.Fatalf("order: coming %d, round end %d, round begin %d, restart %d", coming, ended, began, fade)
	}
}

// The fire notice goes with the rounds that have a fire wall.
func TestFireRounds(t *testing.T) {
	lobby := &Lobby{catalog: loadCatalog(t)}
	for _, tc := range []struct {
		mapIndex uint32
		round    uint8
		want     bool
	}{{423, 1, true}, {425, 5, true}, {729, 2, true}, {730, 4, true}, {731, 6, true}, {729, 3, false}, {731, 7, false}, {704, 2, false}} {
		if got := lobby.fireRound(&Room{MapIndex: tc.mapIndex}, tc.round); got != tc.want {
			t.Errorf("map %d round %d: fire %v, want %v", tc.mapIndex, tc.round, got, tc.want)
		}
	}
}
