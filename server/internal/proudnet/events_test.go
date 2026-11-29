package proudnet

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go-service-template/internal/repositories"
	"go-service-template/internal/services"
	"go-service-template/pkg/logger"

	"github.com/stretchr/testify/mock"
)

func writeEvents(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "events.json")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestEventsWindowCoverAndRows(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	path := writeEvents(t, `[
		{"name":"xmas","type":"all","exp":50,"point":50,"start":"2026-12-24T00:00:00Z","end":"2026-12-26T00:00:00Z"},
		{"name":"tdm","type":"mode","mode":5,"exp":20},
		{"name":"rooftop","type":"map","map":515,"exp":10,"point":30},
		{"name":"later","type":"all","exp":100,"start":"2027-01-01T00:00:00Z"}
	]`)
	events, err := NewEvents(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(events.Active(now)); got != 3 {
		t.Fatalf("%d events running, want 3 (the 2027 one has not started)", got)
	}
	if exp, point, any := events.Bonus(515, 5, now); !any || exp != 80 || point != 80 {
		t.Fatalf("map 515 (Team Deathmatch): exp %d point %d, want 80 / 80", exp, point)
	}
	if exp, point, _ := events.Bonus(600, 3, now); exp != 50 || point != 50 {
		t.Fatalf("another map and mode: exp %d point %d, want only the all-matches event", exp, point)
	}
	if _, _, any := events.Bonus(600, 3, now.Add(72*time.Hour)); any {
		t.Fatal("after xmas ends nothing applies there")
	}

	rows := buffList(events.Active(now))
	// xmas: one "both" row; tdm: an EXP row; rooftop: EXP and point rows.
	if rows[0] != 4 {
		t.Fatalf("%d rows, want 4", rows[0])
	}
	first := rows[1 : 1+12]
	want := append(appendUint32(nil, 1), eventTypeAll, 0)
	want = appendUint16(want, 0)
	want = append(want, eventKindBoth)
	want = appendUint16(want, 50)
	want = append(want, 0)
	if !bytes.Equal(first, want) {
		t.Fatalf("first row %x, want %x", first, want)
	}
	if problem := checkWire("s2c", rmiNotifyEventBuffList, rows); problem != "" {
		t.Fatal(problem)
	}

	if _, err := NewEvents(writeEvents(t, `[{"type":"weekly","exp":5}]`), nil); err == nil {
		t.Fatal("an unknown event type must be refused")
	}
	if e, err := NewEvents(filepath.Join(t.TempDir(), "none.json"), nil); err != nil || len(e.Active(now)) != 0 {
		t.Fatal("a missing file means no events")
	}
}

func TestEventBonusIsPaidAndShown(t *testing.T) {
	cat := loadCatalog(t)
	players := services.NewPlayerService(repositories.NewMemoryPlayerRepository(), cat, 1000, 0)
	ctx := context.Background()
	p, _ := players.LoginBySteam(ctx, "76561198000000060")
	q, _ := players.LoginBySteam(ctx, "76561198000000061")
	outcome := services.MatchOutcome{MapIndex: 515, Kills: 4, Result: services.MatchWin, Team: 1}
	_, plain, _ := players.FinishMatch(ctx, p.SteamID, outcome)
	outcome.EventExp, outcome.EventPoint = 100, 50
	_, evented, _ := players.FinishMatch(ctx, q.SteamID, outcome)
	// EXP has no random part (points also get reward-table rolls), so the
	// +100% event exactly doubles it.
	if !evented.Event || evented.Exp != plain.Exp*2 {
		t.Fatalf("plain %d exp, event %d exp (flag %t)", plain.Exp, evented.Exp, evented.Event)
	}
	_, base := services.MatchPay(outcome)
	if evented.Point < base+base/2 {
		t.Fatalf("event points %d, want at least the base %d plus 50%%", evented.Point, base)
	}
	row := appendUserResult(nil, 1, RoomUser{}, resultExtras{Event: evented.Event})
	if row[14] != 1 {
		t.Fatalf("bIsEventTime = %d, want 1", row[14])
	}
}

func TestEventChangesReachOnlinePlayers(t *testing.T) {
	path := writeEvents(t, `[]`)
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	events, _ := NewEvents(path, log)
	registry := NewSessionRegistry()
	client, conn := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(2 * time.Second))
	player := &Session{conn: conn}
	registry.Bind("p", player)
	events.lastActive = activeKey(events.Active(time.Now()))

	events.tick(registry, time.Now()) // nothing changed: nothing sent
	// The file is edited: an event starts.
	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(path, []byte(`[{"type":"all","exp":25,"point":25}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Second)
	os.Chtimes(path, future, future)
	go func() {
		events.tick(registry, time.Now())
		conn.Close()
	}()
	raw, _ := io.ReadAll(client)
	msgs := readPlainMessages(t, raw)
	if len(msgs) != 2 || msgs[0].ID != rmiNotifyClearEventBuff || msgs[1].ID != rmiNotifyEventBuffList || msgs[1].Body[0] != 1 {
		t.Fatalf("online player got %+v, want a clear then the one event", msgs)
	}
}

func TestEventsExampleFileLoads(t *testing.T) {
	e, err := NewEvents(filepath.Join("..", "..", "events.example.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.list) != 3 {
		t.Fatalf("%d example events, want 3", len(e.list))
	}
}

// Watch must return at once (it used to take e.mu and then call Active,
// which takes it again, and hung the server at startup).
func TestEventsWatchReturns(t *testing.T) {
	e, _ := NewEvents(writeEvents(t, `[{"type":"all","exp":10}]`), nil)
	done := make(chan struct{})
	go func() {
		e.Watch(NewSessionRegistry(), time.Hour)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Watch did not return")
	}
}

func TestGhostKingFollowsTheSoulLeader(t *testing.T) {
	r := &Room{}
	r.ResetMatch()
	steps := []struct {
		seat  uint8
		souls int
		typ   uint8
		king  uint8
		moved bool
	}{
		{2, 10, 2, 2, true},             // first souls: seat 2 is king
		{3, 10, 2, 2, false},            // a tie keeps the reigning king
		{3, 5, 2, 3, true},              // seat 3 pulls ahead
		{3, 10, ghostTypeDrop, 2, true}, // seat 3 dies and drops 10: back to seat 2
		{2, 10, ghostTypeDrop, 3, true}, // seat 2 drops everything; seat 3 (5) leads
		{3, 50, ghostTypeDrop, 0, true}, // nobody has souls: no king
	}
	for i, s := range steps {
		king, moved, _ := r.RecordGhost(s.seat, s.souls, s.typ)
		if king != s.king || moved != s.moved {
			t.Fatalf("step %d: king %d moved %t, want %d %t", i, king, moved, s.king, s.moved)
		}
	}
	r.ResetMatch()
	if king, _, _ := r.RecordGhost(5, 1, 2); king != 5 {
		t.Fatalf("a new match starts without the old souls, king %d", king)
	}
}

func TestGhostReportCrownsKingInTheMatch(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	lobby := &Lobby{logger: log, matches: newMatchSessions()}
	room := &Room{Number: 4}
	room.ResetMatch()
	client, conn := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(2 * time.Second))
	player := &Session{conn: conn, State: &sessionData{room: room, match: true}}
	host := &Session{State: &sessionData{room: room, match: true}}
	lobby.matches.join(room.Number, player)

	body := []byte{2, 20, 0, 2} // seat 2 picks up 20 souls
	hostOut, hostConn := net.Pipe()
	defer hostOut.Close()
	host.conn = hostConn
	go io.Copy(io.Discard, hostOut)
	go func() {
		lobby.ghost(host, Message{ID: rmiRequestGhost, Body: body})
		conn.Close()
	}()
	raw, _ := io.ReadAll(client)
	msgs := readPlainMessages(t, raw)
	if len(msgs) != 2 || msgs[0].ID != rmiNotifyGhost || msgs[1].ID != rmiNotifyGhostKing || !bytes.Equal(msgs[1].Body, []byte{2}) {
		t.Fatalf("match got %+v, want the relay then Ghost King seat 2", msgs)
	}
	if !bytes.Equal(msgs[0].Body, []byte{2, 20, 0}) {
		t.Fatalf("NotifyGhost body %x, want seat 2 with 20 souls", msgs[0].Body)
	}
}

// NotifyGhost carries the seat's running total (the client shows it as the
// score), not the amount of one pickup.
func TestGhostNotifySendsTotals(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	lobby := &Lobby{logger: log, matches: newMatchSessions()}
	room := &Room{Number: 5}
	room.ResetMatch()
	client, conn := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(2 * time.Second))
	player := &Session{conn: conn, State: &sessionData{room: room, match: true}}
	host := &Session{State: &sessionData{room: room, match: true}}
	lobby.matches.join(room.Number, player)
	hostOut, hostConn := net.Pipe()
	defer hostOut.Close()
	host.conn = hostConn
	go io.Copy(io.Discard, hostOut)
	go func() {
		lobby.ghost(host, Message{ID: rmiRequestGhost, Body: []byte{1, 50, 0, 1}}) // +50
		lobby.ghost(host, Message{ID: rmiRequestGhost, Body: []byte{1, 30, 0, 1}}) // +30
		lobby.ghost(host, Message{ID: rmiRequestGhost, Body: []byte{1, 40, 0, 3}}) // drop 40
		conn.Close()
	}()
	raw, _ := io.ReadAll(client)
	var totals []int
	for _, m := range readPlainMessages(t, raw) {
		if m.ID == rmiNotifyGhost {
			totals = append(totals, int(m.Body[1])|int(m.Body[2])<<8)
		}
	}
	if len(totals) != 3 || totals[0] != 50 || totals[1] != 80 || totals[2] != 40 {
		t.Fatalf("NotifyGhost totals %v, want [50 80 40]", totals)
	}
}

// After a match the room's "game in progress" flag must be cleared on the
// clients (NotifyRoomGame [0]), or START stays a join-in-progress button.
func TestMatchOverClearsRoomGameFlag(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	registry := NewSessionRegistry()
	lobby := &Lobby{logger: log, matches: newMatchSessions(), sessions: registry}
	room := &Room{Number: 8, Users: []RoomUser{{ID: 1, SteamID: "a"}}}
	room.ResetMatch()
	client, conn := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(2 * time.Second))
	member := &Session{conn: conn, State: &sessionData{room: room, roomUser: 1}}
	registry.Bind("a", member)

	go func() {
		lobby.breakMatch(room, "test")
		conn.Close()
	}()
	raw, _ := io.ReadAll(client)
	found := false
	for _, m := range readPlainMessages(t, raw) {
		if m.ID == rmiNotifyRoomGame && bytes.Equal(m.Body, []byte{0}) {
			found = true
		}
	}
	if !found {
		t.Fatal("room members were not told the game is over (NotifyRoomGame [0])")
	}
}
