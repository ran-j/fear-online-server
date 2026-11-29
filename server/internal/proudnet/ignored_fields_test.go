package proudnet

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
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

// TestIgnoredRequestFields changes one field of a well-formed request at a
// time and reports the fields whose change makes no difference to anything
// the server sends back. A field the client fills in that the server never
// looks at is either really unused or a value the server should be using
// (the host's respawn seat was one). IGNORED_FIELDS=path writes the list.
func TestIgnoredRequestFields(t *testing.T) {
	path := os.Getenv("IGNORED_FIELDS")
	if path == "" {
		t.Skip("set IGNORED_FIELDS=<file> to run")
	}
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Warn", mock.Anything).Return()
	log.On("Debug", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()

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
	_ = ctx
	var capMu sync.Mutex
	var captured bytes.Buffer
	wireBody = func(dir string, msg Message) {
		if dir != "s2c" {
			return
		}
		capMu.Lock()
		fmt.Fprintf(&captured, "%04X:%x;", msg.ID, msg.Body)
		capMu.Unlock()
	}
	defer func() { wireBody = recordFields }()
	run := func(id uint16, body []byte) string {
		reseat()
		capMu.Lock()
		captured.Reset()
		capMu.Unlock()
		s.dispatch(session, Message{ID: id, Body: body})
		time.Sleep(2 * time.Millisecond)
		capMu.Lock()
		defer capMu.Unlock()
		return captured.String()
	}

	wireSpecOnce.Do(loadWireSpec)
	ids := make([]int, 0, len(s.handlers))
	for id := range s.handlers {
		ids = append(ids, int(id))
	}
	sort.Ints(ids)
	var report []string
	for _, id := range ids {
		spec, ok := wireSpec["c2s"][uint16(id)]
		if !ok || spec.fmt == nil {
			continue
		}
		var ignored []string
		for i, tok := range spec.fmt {
			if tok.kind == "loop" || tok.kind == "scalar" {
				continue
			}
			mutated := wireMutate(spec.fmt, i)
			if mutated == nil {
				continue
			}
			base := wireZero(spec.fmt)
			before := run(uint16(id), base)
			changed := run(uint16(id), mutated)
			after := run(uint16(id), base)
			if before == after && changed == before {
				ignored = append(ignored, fmt.Sprintf("%d:%s", i, tok.kind))
			}
		}
		if len(ignored) > 0 {
			report = append(report, fmt.Sprintf("%04X %s %v: no effect from fields %s", id, spec.name, tokKinds(spec.fmt), strings.Join(ignored, " ")))
		}
	}
	_ = os.WriteFile(path, []byte(strings.Join(report, "\n")+"\n"), 0o644)
	t.Logf("%d requests have fields with no effect", len(report))
}

// wireMutate is wireZero with field i set to a non-zero value.
func wireMutate(toks []wireTok, i int) []byte {
	var out []byte
	for k, tok := range toks {
		switch tok.kind {
		case "scalar":
			out = append(out, EncodeVarInt(0)...)
		case "str":
			if k == i {
				out = WriteProudString(out, "Zz9")
			} else {
				out = WriteProudString(out, "x")
			}
		case "loop":
		default:
			field := make([]byte, tok.size)
			if k == i {
				if tok.size == 0 {
					return nil
				}
				field[0] = 2
			}
			out = append(out, field...)
		}
	}
	return out
}

func tokKinds(toks []wireTok) []string {
	var out []string
	for _, t := range toks {
		out = append(out, t.kind)
	}
	return out
}

var _ = context.Background
var _ = io.Discard
var _ = net.Pipe
var _ = repositories.NewMemoryPlayerRepository
var _ = services.NewPlayerService
