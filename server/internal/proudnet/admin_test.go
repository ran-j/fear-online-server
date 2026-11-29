package proudnet

import (
	"bytes"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"

	"go-service-template/internal/models"
	"go-service-template/pkg/logger"
)

// The admin panel's console runs commands with owner rights and collects the
// answers instead of sending them to a session.
func TestConsoleRunsAsOwner(t *testing.T) {
	cmd := NewCommands(&Lobby{}, nil, nil, nil, []string{"owner"})
	cmd.gms.added["helper"] = "Helper"
	lines := cmd.Console("panel", "gm list")
	if len(lines) != 1 || !strings.Contains(lines[0], "Helper") {
		t.Fatalf("gm list: %q", lines)
	}
	if got := cmd.Console("panel", "/help"); len(got) < 3 || !strings.HasPrefix(got[len(got)-1], "Owner:") {
		t.Errorf("help did not include the owner commands: %q", got)
	}
	if got := cmd.Console("panel", "/rename Someone"); !strings.Contains(got[0], "players in game") {
		t.Errorf("rename from the console: %q", got)
	}
	if got := cmd.Console("panel", "/ban Someone"); !strings.Contains(got[0], "Usage") {
		t.Errorf("ban without length: %q", got)
	}
}

// Status lists real players (not the dedicated servers' connections), their
// rooms and the match servers.
func TestAdminStatus(t *testing.T) {
	lobby := &Lobby{sessions: NewSessionRegistry(), rooms: NewRoomRegistry(), matches: newMatchSessions(), dedis: NewDediPool(nil, 0)}
	cmd := NewCommands(lobby, nil, nil, nil, []string{"owner"})
	room := &Room{Title: "fun", MapName: "Tarmac", MaxUsers: 8, Users: []RoomUser{{ID: 1, Name: "Bee"}}}
	lobby.rooms.Open(room)
	bee := &Session{State: &sessionData{player: models.Player{Name: "Bee", SteamID: "b", Level: 4}, room: room}}
	ann := &Session{State: &sessionData{player: models.Player{Name: "ann", SteamID: "owner", Silenced: true}}}
	dedi := &Session{State: &sessionData{player: models.Player{Name: "loki", SteamID: "dedi"}, dedi: true}}
	lobby.sessions.Bind("b", bee)
	lobby.sessions.Bind("owner", ann)
	lobby.sessions.Bind("dedi", dedi)
	lobby.dedis.servers = append(lobby.dedis.servers, &dediServer{session: dedi, id: 7, port: 27901})

	st := cmd.Status()
	if len(st.Players) != 2 || st.Players[0].Name != "ann" || st.Players[1].Name != "Bee" {
		t.Fatalf("players %+v", st.Players)
	}
	if !st.Players[0].GM || !st.Players[0].Muted || st.Players[1].Room != room.Number || st.Players[1].Level != 4 {
		t.Errorf("player details %+v", st.Players)
	}
	if len(st.Rooms) != 1 || st.Rooms[0].Map != "Tarmac" || len(st.Rooms[0].Players) != 1 {
		t.Errorf("rooms %+v", st.Rooms)
	}
	if len(st.Workers) != 1 || st.Workers[0].ID != 7 || st.Workers[0].Busy {
		t.Errorf("workers %+v", st.Workers)
	}
}

// /exit typed in a match asks that match's dedicated server to take the
// player off a turret; outside a match it says so.
func TestTurretExitCommand(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	lobby := &Lobby{logger: log, sessions: NewSessionRegistry(), rooms: NewRoomRegistry(), matches: newMatchSessions()}
	cmd := NewCommands(lobby, nil, nil, nil, []string{"owner"})
	room := &Room{Number: 9, Dedicated: true, Users: []RoomUser{{ID: 1, Name: "Bee"}}}

	dediClient, dediConn := net.Pipe()
	defer dediClient.Close()
	_ = dediClient.SetDeadline(time.Now().Add(2 * time.Second))
	dedi := &Session{conn: dediConn, State: &sessionData{room: room, match: true, dedi: true}}
	lobby.matches.join(room.Number, dedi)

	var lines []string
	say := func(line string) { lines = append(lines, line) }
	player := &Session{State: &sessionData{player: models.Player{Name: "Bee", SteamID: "b"}, room: room, match: true, wireSeat: 3}}
	go func() {
		cmd.exec(commandCaller{session: player, player: models.Player{Name: "Bee", SteamID: "b"}, say: say}, "/exit")
		dediConn.Close()
	}()
	raw, _ := io.ReadAll(dediClient)
	msgs := readPlainMessages(t, raw)
	if len(msgs) != 1 || msgs[0].ID != rmiNotifyOccupy || !bytes.Equal(msgs[0].Body, []byte{kothMagic, dediCmdTurretExit, 3}) {
		t.Fatalf("the dedicated server got %+v, want one turret exit for seat 3", msgs)
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "taken off") {
		t.Errorf("answer %q", lines)
	}

	lines = nil
	waiting := &Session{State: &sessionData{player: models.Player{Name: "Bee", SteamID: "b"}, room: room}}
	cmd.exec(commandCaller{session: waiting, player: models.Player{Name: "Bee", SteamID: "b"}, say: say}, "/exit")
	if len(lines) != 1 || !strings.Contains(lines[0], "in a match") {
		t.Errorf("outside a match: %q", lines)
	}
}
