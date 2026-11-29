package proudnet

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go-service-template/internal/models"
	"go-service-template/internal/repositories"
	"go-service-template/internal/services"
	"go-service-template/pkg/logger"

	"github.com/stretchr/testify/mock"
)

func TestPingSummaryPerPlayer(t *testing.T) {
	r := &Room{}
	r.ResetMatch()
	for _, ms := range []uint16{100, 200, 150, 0, 9999} { // 0 and 9999 are not real samples
		r.RecordPing("AXEL", ms)
	}
	r.RecordPing("Raven", 40)
	s := r.PingSummary()
	if got := s["AXEL"]; got["avg"] != 150 || got["min"] != 100 || got["max"] != 200 || got["samples"] != 3 {
		t.Fatalf("AXEL summary %v", got)
	}
	if line := pingLine(s); line != "AXEL avg 150ms (min 100, max 200, 3 samples); Raven avg 40ms (min 40, max 40, 1 samples)" {
		t.Fatalf("log line %q", line)
	}
	r.ResetMatch()
	if r.PingSummary() != nil {
		t.Fatal("a new match starts without the old pings")
	}
}

func readAudit(t *testing.T, path string) []map[string]interface{} {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []map[string]interface{}
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		var entry map[string]interface{}
		if err := json.Unmarshal(scan.Bytes(), &entry); err != nil {
			t.Fatal(err)
		}
		out = append(out, entry)
	}
	return out
}

// A dedicated match everybody leaves now leaves a trace: who quit, who
// dropped (no leave request: a crash), the abandon, and the pings.
func TestAbandonedMatchIsAudited(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	lobby := NewLobby(log, loadCatalog(t), services.NewPlayerService(repositories.NewMemoryPlayerRepository(), nil, 0, 0), nil)
	auditPath := filepath.Join(t.TempDir(), "audit.jsonl")
	lobby.audit = newAuditLog(auditPath)
	lobby.sessions = NewSessionRegistry()
	lobby.dedis = NewDediPool(nil, 27888)
	lobby.dedis.afterFunc = func(time.Duration, func()) {}
	host := &Session{conn: &mailTestConnection{}, State: &sessionData{dedi: true}}
	lobby.dedis.servers = []*dediServer{{session: host, id: 1, addr: "127.0.0.1", port: 27901}}

	room := &Room{Number: 6, MapIndex: 9802, MapName: "Rag_Town", Dedicated: true,
		Users: []RoomUser{{ID: 1, Team: 1, Name: "AXEL", SteamID: "a"}, {ID: 2, Team: 2, Name: "Gunner63", SteamID: "b"}}}
	room.ResetMatch()
	axel := &Session{conn: &mailTestConnection{}, State: &sessionData{room: room, roomUser: 1, match: true, wireSeat: 1,
		player: models.Player{SteamID: "a", Name: "AXEL"}}}
	gunner := &Session{conn: &mailTestConnection{}, State: &sessionData{room: room, roomUser: 2, match: true, wireSeat: 2,
		player: models.Player{SteamID: "b", Name: "Gunner63"}}}
	hostInMatch := &Session{conn: &mailTestConnection{}, State: &sessionData{room: room, dedi: true}}
	for _, s := range []*Session{hostInMatch, axel, gunner} {
		lobby.matches.join(room.Number, s)
	}

	// The host reports seat 1 at 180 ms and seat 2 at 60 ms.
	if err := lobby.dediUserPing(hostInMatch, Message{ID: rmiRequestDediUserPing, Body: []byte{1, 180, 0}}); err != nil {
		t.Fatal(err)
	}
	if err := lobby.dediUserPing(hostInMatch, Message{ID: rmiRequestDediUserPing, Body: []byte{2, 60, 0}}); err != nil {
		t.Fatal(err)
	}

	// Gunner63 quits (the client sends both leave requests), AXEL crashes.
	_ = lobby.matchLeave(gunner, Message{ID: rmiRequestRoomGameLeave})
	_ = lobby.matchLeave(gunner, Message{ID: rmiRequestGameLeave})
	lobby.releaseMatchSession(axel)
	lobby.leaveMatch(room, hostInMatch)

	var leaves, abandons int
	for _, e := range readAudit(t, auditPath) {
		switch e["event"] {
		case "match_leave":
			leaves++
			want := map[string]string{"Gunner63": "quit", "AXEL": "dropped"}[e["player"].(string)]
			if e["how"] != want {
				t.Fatalf("%v left %v, want %s", e["player"], e["how"], want)
			}
		case "match_abandon":
			abandons++
			pings, _ := json.Marshal(e["pings"])
			if !strings.Contains(string(pings), `"AXEL":{"avg":180`) || !strings.Contains(string(pings), `"Gunner63":{"avg":60`) {
				t.Fatalf("abandon pings %s", pings)
			}
		}
	}
	if leaves != 2 || abandons != 1 {
		t.Fatalf("%d leave and %d abandon entries, want 2 and 1", leaves, abandons)
	}
}

// The fifth hit counter wrapped past 16 signed bits made every report be
// thrown away; now only that counter is skipped.
func TestWrappedHitTotalKeepsTheReport(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Warn", mock.Anything).Return()
	players := services.NewPlayerService(repositories.NewMemoryPlayerRepository(), loadCatalog(t), 1000, 0)
	player, err := players.LoginBySteam(t.Context(), "76561198000000077")
	if err != nil {
		t.Fatal(err)
	}
	p := &Progression{players: players, logger: log}
	session := &Session{conn: &mailTestConnection{}, State: &sessionData{player: player}}
	body := []byte{17, 0, 122, 0, 34, 0, 39, 0, 0x00, 0x80} // AXEL's report: total 32768
	if err := p.recordHitCount(session, Message{ID: rmiRequestHitCount, Body: body}); err != nil {
		t.Fatal(err)
	}
	got, _ := resolvePlayer(session)
	if h := got.Records.Hit; h.Head != 17 || h.Arms != 122 || h.Body != 34 || h.Legs != 39 || h.Miss != 0 {
		t.Fatalf("saved %+v", h)
	}
	body[8], body[9] = 5, 0
	_ = p.recordHitCount(session, Message{ID: rmiRequestHitCount, Body: body})
	got, _ = resolvePlayer(session)
	if got.Records.Hit.Miss != 5 || got.Records.Hit.Head != 34 {
		t.Fatalf("second report saved %+v", got.Records.Hit)
	}
}
