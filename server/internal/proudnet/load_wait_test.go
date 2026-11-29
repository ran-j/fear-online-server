package proudnet

import (
	"io"
	"net"
	"testing"
	"time"

	"go-service-template/internal/models"
	"go-service-template/pkg/logger"

	"github.com/stretchr/testify/mock"
)

// loadingMatch is a dedicated match with two players: a has loaded, b has not.
func loadingMatch(t *testing.T) (lobby *Lobby, room *Room, a, b *Session, run func(func()) []Message, timers *[]func()) {
	t.Helper()
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	lobby = &Lobby{logger: log, matches: newMatchSessions()}
	timers = &[]func(){}
	lobby.after = func(_ time.Duration, f func()) { *timers = append(*timers, f) }
	room = &Room{Number: 3, Dedicated: true, Users: []RoomUser{{ID: 1, SteamID: "a"}, {ID: 2, SteamID: "b"}}}
	room.ResetMatch()
	client, conn := net.Pipe()
	t.Cleanup(func() { client.Close() })
	_ = client.SetDeadline(time.Now().Add(2 * time.Second))
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	dediSide, dediConn := net.Pipe()
	t.Cleanup(func() { dediSide.Close(); dediConn.Close() })
	go func() { _, _ = io.Copy(io.Discard, dediSide) }()
	dedi := &Session{conn: dediConn, State: &sessionData{dedi: true, room: room, match: true}}
	a = &Session{conn: conn, State: &sessionData{player: models.Player{SteamID: "a"}, room: room, roomUser: 1, match: true}}
	b = &Session{State: &sessionData{player: models.Player{SteamID: "b"}, room: room, roomUser: 2, match: true}}
	lobby.matches.begin(room.Number)
	for _, s := range []*Session{dedi, a, b} {
		lobby.matches.join(room.Number, s)
	}
	lobby.matches.markReady(dedi)
	if lobby.matches.markLoaded(room.Number, a) {
		t.Fatal("the match went live with a player still loading")
	}
	// run does what the test asks of the lobby and returns what player a was sent.
	run = func(f func()) []Message {
		go func() {
			defer conn.Close()
			f()
		}()
		raw, _ := io.ReadAll(client)
		return readPlainMessages(t, raw)
	}
	return lobby, room, a, b, run, timers
}

// A player who drops while loading must not leave the rest on the loading
// screen: the players left have all loaded, so the match begins.
func TestMatchBeginsWhenTheLastLoadingPlayerDrops(t *testing.T) {
	lobby, room, _, b, run, _ := loadingMatch(t)
	got := run(func() { lobby.leaveMatch(room, b) })
	ids := []uint16{}
	for _, m := range got {
		ids = append(ids, m.ID)
	}
	if len(ids) != 2 || ids[0] != rmiNotifyLeave || ids[1] != rmiNotifyLoadComplete {
		t.Fatalf("the loaded player got %#x, want the departure and then load complete", ids)
	}
	if !lobby.matches.isLive(room.Number) {
		t.Fatal("the match is still waiting for the player who left")
	}
}

// One player never finishing must not hold the match for ever either.
func TestLoadWatchdogDropsStragglers(t *testing.T) {
	lobby, room, a, b, run, timers := loadingMatch(t)
	lobby.watchMatchLoad(room, lobby.matches.id(room.Number))
	if len(*timers) != 1 {
		t.Fatalf("%d timers, want the load watchdog", len(*timers))
	}
	got := run((*timers)[0])
	if lobby.matches.has(room.Number, b) || !lobby.matches.has(room.Number, a) {
		t.Fatal("the watchdog should drop the loading player and keep the loaded one")
	}
	if !lobby.matches.isLive(room.Number) {
		t.Fatal("the match did not begin once the straggler was dropped")
	}
	if n := len(got); n != 2 || got[1].ID != rmiNotifyLoadComplete {
		t.Fatalf("the loaded player got %d messages, want a departure and load complete", n)
	}
}

// A watchdog left over from an earlier match of the room does nothing.
func TestLoadWatchdogIgnoresALaterMatch(t *testing.T) {
	lobby, room, _, b, _, timers := loadingMatch(t)
	lobby.watchMatchLoad(room, "an-earlier-match")
	(*timers)[0]()
	if !lobby.matches.has(room.Number, b) {
		t.Fatal("an old watchdog dropped a player of the current match")
	}
}
