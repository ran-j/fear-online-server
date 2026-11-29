package proudnet

import (
	"os"
	"strconv"
	"testing"
	"time"

	"go-service-template/internal/repositories"
	"go-service-template/internal/services"
	"go-service-template/pkg/logger"

	"github.com/stretchr/testify/mock"
)

// TestLokiSmoke hands a match to a real LokiServer.exe, with no players, so
// the dedicated server's start-up (GameServer.dll on EngineServer.dll through
// the ZNetwork proxy's engine adapter) can be watched without anyone playing.
// Opt-in: set LOKI_SMOKE=1 and start LokiServer with +GAMEIP 127.0.0.1
// +GAMEPORT <LOKI_SMOKE_PORT, default 30013>. Then read LokiServer's logs.
func TestLokiSmoke(t *testing.T) {
	if os.Getenv("LOKI_SMOKE") != "1" {
		t.Skip("set LOKI_SMOKE=1 to run against a real LokiServer")
	}
	port := "30013"
	if p := os.Getenv("LOKI_SMOKE_PORT"); p != "" {
		port = p
	}
	mapIndex, _ := strconv.Atoi(os.Getenv("LOKI_SMOKE_MAP"))
	if mapIndex == 0 {
		mapIndex = 515 // TAM_Rooftop, team deathmatch
	}
	hold := 90 * time.Second
	if s, err := time.ParseDuration(os.Getenv("LOKI_SMOKE_HOLD")); err == nil {
		hold = s
	}

	log := &logger.Mock{}
	log.On("Info", mock.Anything).Run(func(a mock.Arguments) { t.Log(a.Get(0)) }).Return()
	log.On("Error", mock.Anything).Run(func(a mock.Arguments) { t.Log("ERROR ", a.Get(0)) }).Return()
	log.On("Debug", mock.Anything).Run(func(a mock.Arguments) { t.Log("DEBUG ", a.Get(0)) }).Return()
	log.On("Warn", mock.Anything).Run(func(a mock.Arguments) { t.Log("WARN ", a.Get(0)) }).Return()

	keys, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(log, keys, "127.0.0.1", 0)
	lobby := NewLobby(log, nil, services.NewPlayerService(repositories.NewMemoryPlayerRepository(), nil, 0, 0), NewRoomRegistry())
	lobby.Register(server)
	pool := NewDediPool(log, 0)
	pool.Register(server)
	lobby.UseDedicated(pool)
	if err := server.Listen("127.0.0.1:" + port); err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	deadline := time.Now().Add(2 * time.Minute)
	for pool.Free() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no LokiServer joined")
		}
		time.Sleep(200 * time.Millisecond)
	}
	room := &Room{Number: 1, Title: "smoke", MapIndex: uint32(mapIndex), MapName: "smoke",
		MaxUsers: 16, DisplayModeIndex: 1, RoundLimit: 1, ObjectiveLimit: 10, LeaderID: 1,
		Users: []RoomUser{{ID: 1, Team: 1, Name: "smoke"}}}
	d, ok := pool.claim(room)
	if !ok {
		t.Fatal("claim failed")
	}
	room.Host, room.HostPort, room.Dedicated = d.addr, d.port, true
	restart := os.Getenv("LOKI_SMOKE_ROUND_RESTART") == "1"
	if restart {
		room.ResetMatch() // a match in play, so the host may begin rounds
	}
	lobby.matches.begin(room.Number)
	lobby.hostOnDedi(room, d)

	// LOKI_SMOKE_ROUND_RESTART=1: once the world is up, end the round the way
	// a PvE wipe does (checkScenarioDefeat) and expect the host to ask for
	// the round again.
	if restart {
		wait := 25 * time.Second
		if w, err := time.ParseDuration(os.Getenv("LOKI_SMOKE_RESTART_WAIT")); err == nil {
			wait = w
		}
		time.Sleep(wait)
		before := room.roundPosition().attempt
		// As checkScenarioDefeat does: say a restart is coming first.
		coming := room.roundPosition().number
		if n, err := strconv.Atoi(os.Getenv("LOKI_SMOKE_COMING_ROUND")); err == nil && n > 0 {
			coming = uint8(n) // the host's own round, when the smoke room has not begun one
		}
		lobby.kothTellDedi(room, dediCmdRestartComing, coming)
		if err := d.session.SendPlain(Message{ID: rmiNotifyRoundEnd}); err != nil {
			t.Fatal(err)
		}
		t.Logf("sent NotifyRoundEnd (round attempts so far: %d)", before)
		for i := 0; i < 60 && room.roundPosition().attempt == before; i++ {
			time.Sleep(500 * time.Millisecond)
		}
		if room.roundPosition().attempt == before {
			t.Log("ROUND RESTART: the host did NOT ask to begin the round")
		} else {
			t.Logf("ROUND RESTART: the host began round %d again", room.roundPosition().number)
		}
		// What the lobby sends after a wipe restart: the dedi fades the
		// players' screens back in.
		// LOKI_SMOKE_RESTART_ROUND=<n>: name another round in the command, to
		// try a level's restart handling for a round the run is not in.
		fadeRound := room.roundPosition().number
		if n, err := strconv.Atoi(os.Getenv("LOKI_SMOKE_RESTART_ROUND")); err == nil && n > 0 {
			fadeRound = uint8(n)
		}
		lobby.kothTellDedi(room, dediCmdRestartFade, fadeRound)
		t.Logf("sent the restart fade-in command for round %d", fadeRound)
	}

	// LOKI_SMOKE_KOTH=1 (worker started with FEAR_KOTH_TEST=1): once the world
	// is up, ask the dedi for a hill twice, so the effect and the marker are
	// spawned, removed and spawned again, and expect it to report each one.
	if os.Getenv("LOKI_SMOKE_KOTH") == "1" {
		room.ResetMatch()
		room.StartKoth()
		time.Sleep(25 * time.Second)
		for hill := uint8(1); hill <= 2; hill++ {
			if asked := room.kothAsk(time.Now().Add(time.Duration(hill) * 2 * kothMoveEvery)); asked != hill {
				t.Logf("KOTH: asked for hill %d, expected %d", asked, hill)
			}
			lobby.kothTellDedi(room, kothCmdPlace, hill)
			t.Logf("KOTH: asked the dedi for hill %d", hill)
			time.Sleep(5 * time.Second)
			room.mu.RLock()
			placed := room.koth.hill
			room.mu.RUnlock()
			t.Logf("KOTH: hill in place after 5 s: %d", placed)
			room.kothHillPlaced(hill, time.Now().Add(-2*kothMoveEvery)) // let the next one be asked for
		}
	}

	// LOKI_SMOKE_GUNGAME=1: once the world is up, send seat 1 a Gun Game
	// weapon row marked for a live swap. With nobody in the match the proxy
	// should log that the seat has no player yet (and not crash).
	if os.Getenv("LOKI_SMOKE_GUNGAME") == "1" {
		time.Sleep(15 * time.Second)
		equip := gameUserEquip{UserIndex: 1, Weapon: [5]uint32{gunGameGuns[0], gunGameStrip, 0, gunGameStrip, gunGameLive}}
		if err := d.session.SendPlain(Message{ID: rmiNotifyUserWeaponInfo, Body: equip.row()[:1+(5+6)*4]}); err != nil {
			t.Fatal(err)
		}
		t.Log("sent a live gun game weapon row for seat 1")
	}

	// Keep the lobby up while LokiServer loads the world; it exits by
	// itself only when told to (release) or when it crashes.
	end := time.Now().Add(hold)
	for time.Now().Before(end) {
		pool.mu.Lock()
		connected := len(pool.servers)
		pool.mu.Unlock()
		if connected == 0 {
			t.Log("LokiServer disconnected")
			return
		}
		time.Sleep(time.Second)
	}
	t.Log("LokiServer still connected after the hold")
}
