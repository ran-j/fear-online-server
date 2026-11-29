package proudnet

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"go-service-template/internal/repositories"
	"go-service-template/internal/services"
	"go-service-template/pkg/logger"

	"github.com/stretchr/testify/mock"
)

// TestEveryHandlerSurvivesOddBodies sends every registered request an empty
// body, a one-byte body, garbage and a well-formed body built from the
// client's layout, from a logged-in player standing in a room, and lists the
// handlers that panic (each one a missing length check).
func TestEveryHandlerSurvivesOddBodies(t *testing.T) {
	var mu sync.Mutex
	var panics []string
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Warn", mock.Anything).Return()
	log.On("Debug", mock.Anything).Return()
	log.On("Error", mock.Anything).Run(func(args mock.Arguments) {
		msg := args.String(0)
		if strings.Contains(msg, "panicked") {
			mu.Lock()
			panics = append(panics, strings.SplitN(msg, " goroutine", 2)[0])
			mu.Unlock()
		}
	}).Return()

	cat := loadCatalog(t)
	playerRepo := repositories.NewMemoryPlayerRepository()
	players := services.NewPlayerService(playerRepo, cat, 1000, 0)
	clans := services.NewClanService(repositories.NewMemoryClanRepository(), playerRepo)
	mail := services.NewMailService(repositories.NewMemoryMailRepository(), players)

	s := NewServer(log, nil, "127.0.0.1", 0)
	rooms := NewRoomRegistry()
	s.UseRooms(rooms)
	s.UseClanPresence(NewClanPresence(clans, log))
	NewLoginHandlers(players, clans, log, []Channel{{ID: 1, Name: "c", Host: "127.0.0.1", Port: 1}}, NewCredentials()).Register(s)
	lobby := NewLobby(log, cat, players, rooms)
	lobby.after = func(_ time.Duration, _ func()) {}
	lobby.Register(s)
	NewItems(players, log).Register(s)
	prog := NewProgression(players, cat, log)
	prog.UseClans(clans)
	prog.Register(s)
	NewMailbox(mail, players, log).Register(s)
	NewClan(clans, players, log).Register(s)
	NewFriends(services.NewFriendService(playerRepo), clans, log).Register(s)
	chat := NewChat(players, clans, cat.Words, log)
	chat.Register(s)
	NewModeration(players, log).Register(s)
	NewDediPool(log, 27901).Register(s)
	lobby.UseClans(clans)
	lobby.UseHitRecords(prog)

	ctx := context.Background()
	player, err := players.LoginBySteam(ctx, "76561198000000001")
	if err != nil {
		t.Fatal(err)
	}
	client, conn := net.Pipe()
	go io.Copy(io.Discard, client)
	defer client.Close()
	session := &Session{conn: conn, server: s}
	bindPlayer(session, player)
	room := &Room{Number: 1, Title: "r", MapIndex: 515, MaxUsers: 16, DisplayModeIndex: 1, RoundLimit: 1}
	user, _ := room.AddUser(RoomUser{Name: player.Name, SteamID: player.SteamID, Team: 1})
	room.LeaderID = user.ID
	rooms.Open(room)
	setSessionRoom(session, room)
	setSessionRoomUser(session, user.ID)

	// reseat puts the player back in the room (an earlier request may have
	// taken them out), so each request is tried from a seated player.
	reseat := func() {
		if r, ok := rooms.Find(room.Number); !ok || r != room {
			rooms.Open(room)
		}
		if _, ok := room.Member(user.ID); !ok {
			room.mu.Lock()
			room.Users = append(room.Users, user)
			room.mu.Unlock()
		}
		room.LeaderID = user.ID
		setSessionRoom(session, room)
		setSessionRoomUser(session, user.ID)
	}
	wireSpecOnce.Do(loadWireSpec)
	ids := make([]int, 0, len(s.handlers))
	for id := range s.handlers {
		ids = append(ids, int(id))
	}
	sort.Ints(ids)
	var unhandled []string
	for id, msg := range wireSpec["c2s"] {
		if _, ok := s.handlers[id]; !ok {
			unhandled = append(unhandled, fmt.Sprintf("0x%04X %s", id, msg.name))
		}
	}
	sort.Strings(unhandled)
	t.Logf("client requests with no handler: %d\n  %s", len(unhandled), strings.Join(unhandled, "\n  "))
	var sentMu sync.Mutex
	sent := 0
	wireSeen = func(dir string, _ uint16) {
		if dir == "s2c" {
			sentMu.Lock()
			sent++
			sentMu.Unlock()
		}
	}
	defer func() { wireSeen = nil }()
	var silent, wellFormedErrs []string
	for _, id := range ids {
		bodies := [][]byte{nil, {0}, {0xff, 0xff, 0xff}, {1, 2, 3, 4, 5, 6, 7, 8, 9}}
		wellFormed := []byte(nil)
		if msg, ok := wireSpec["c2s"][uint16(id)]; ok && msg.fmt != nil {
			wellFormed = wireZero(msg.fmt)
		}
		for _, body := range bodies {
			s.dispatch(session, Message{ID: uint16(id), Body: body})
		}
		reseat()
		sentMu.Lock()
		before := sent
		sentMu.Unlock()
		errsBefore := len(log.Calls)
		s.dispatch(session, Message{ID: uint16(id), Body: wellFormed})
		for _, c := range log.Calls[errsBefore:] {
			if c.Method == "Error" {
				wellFormedErrs = append(wellFormedErrs, fmt.Sprintf("0x%04X: %v", id, c.Arguments[0]))
			}
		}
		sentMu.Lock()
		if sent == before {
			name := "?"
			if msg, ok := wireSpec["c2s"][uint16(id)]; ok {
				name = msg.name
			}
			silent = append(silent, fmt.Sprintf("0x%04X %s", id, name))
		}
		sentMu.Unlock()
	}
	t.Logf("requests answered with nothing (well-formed body): %d\n  %s", len(silent), strings.Join(silent, "\n  "))
	t.Logf("errors logged for well-formed bodies: %d\n  %s", len(wellFormedErrs), strings.Join(wellFormedErrs, "\n  "))
	errs := 0
	for _, c := range log.Calls {
		if c.Method == "Error" {
			errs++
		}
	}
	t.Logf("%d handlers, %d messages, %d errors logged, %d panics", len(ids), len(ids)*5, errs, len(panics))
	s.Handle(0xFFF0, func(_ *Session, m Message) error { _ = m.Body[5]; return nil })
	s.dispatch(session, Message{ID: 0xFFF0})
	if len(panics) == 0 {
		t.Fatal("the harness does not see panics")
	}
	panics = panics[:len(panics)-1]
	if len(panics) > 0 {
		sort.Strings(panics)
		for _, p := range panics {
			t.Error(p)
		}
	}
}

// wireZero builds a body that matches toks with zero values and empty lists.
func wireZero(toks []wireTok) []byte {
	var out []byte
	for _, tok := range toks {
		switch tok.kind {
		case "scalar":
			out = append(out, EncodeVarInt(0)...)
		case "str":
			out = WriteProudString(out, "x")
		case "loop":
		default:
			out = append(out, make([]byte, tok.size)...)
		}
	}
	return out
}

var _ = json.Marshal
var _ = fmt.Sprint
