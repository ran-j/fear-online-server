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

func TestSeatNumbersMapToRoomUsers(t *testing.T) {
	// Player 2 left: seats 1 and 2 are now users 1 and 3.
	users := []RoomUser{{ID: 1}, {ID: 3}}
	for seat, want := range map[byte]uint32{0: 0, 1: 1, 2: 3, 9: 9} {
		if got := seatUserID(users, seat); got != want {
			t.Errorf("seat %d -> user %d, want %d", seat, got, want)
		}
	}
}

func TestPvEDefeatNeedsEveryPlayerInTheMatchDown(t *testing.T) {
	lobby := &Lobby{matches: newMatchSessions()}
	room := &Room{Number: 7, Users: []RoomUser{{ID: 1, SteamID: "a"}, {ID: 2, SteamID: "b"}}}
	inMatch := func(steamID string) *Session {
		s := &Session{State: &sessionData{player: models.Player{SteamID: steamID}, match: true}}
		lobby.matches.join(room.Number, s)
		return s
	}
	inMatch("a")
	inMatch("b")
	lobby.matches.join(room.Number, &Session{State: &sessionData{dedi: true}}) // LokiServer never counts

	room.SetDown(1, true)
	if lobby.pveAllDown(room) {
		t.Fatal("one of two players down ended the mission")
	}
	room.SetDown(2, true)
	if !lobby.pveAllDown(room) {
		t.Fatal("both players down is not a defeat")
	}
	room.SetDown(2, false) // revived
	if lobby.pveAllDown(room) {
		t.Fatal("a revived player still counted as down")
	}
}

func TestMatchEndsOnce(t *testing.T) {
	room := &Room{}
	if !room.TryFinish() || room.TryFinish() {
		t.Fatal("a match must be finished exactly once")
	}
	room.ResetMatch()
	if !room.TryFinish() {
		t.Fatal("a new match can be finished again")
	}
}

func TestLeavingTheMatchIsAnnouncedWithOriginalSeat(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	lobby := &Lobby{logger: log, matches: newMatchSessions()}
	room := &Room{Number: 3, Users: []RoomUser{{ID: 1, SteamID: "a"}, {ID: 4, SteamID: "b"}}}

	// Another player already left, so the lobby lists b second but its
	// existing match seat is still three.
	leaver := &Session{State: &sessionData{player: models.Player{SteamID: "b"}, room: room, wireSeat: 3, match: true}}
	client, conn := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(2 * time.Second))
	stayer := &Session{conn: conn, State: &sessionData{player: models.Player{SteamID: "a"}, room: room, match: true}}
	lobby.matches.join(room.Number, leaver)
	lobby.matches.join(room.Number, stayer)

	go func() {
		lobby.leaveMatch(room, leaver)
		conn.Close()
	}()
	raw, _ := io.ReadAll(client)
	msgs := readPlainMessages(t, raw)
	if len(msgs) != 1 || msgs[0].ID != rmiNotifyLeave || !bytes.Equal(msgs[0].Body, []byte{3, 0}) {
		t.Fatalf("stayer got %+v, want NotifyLeave for seat 3", msgs)
	}
	if lobby.matches.has(room.Number, leaver) {
		t.Fatal("leaver still in the match")
	}
}

func TestListenHostLeavingBreaksTheMatch(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	lobby := &Lobby{logger: log, matches: newMatchSessions()}
	room := &Room{Number: 3, Users: []RoomUser{{ID: 1, SteamID: "a"}, {ID: 4, SteamID: "b"}}}
	room.ResetMatch()
	room.HostUser = 4

	host := &Session{State: &sessionData{player: models.Player{SteamID: "b"}, room: room, roomUser: 4, match: true}}
	client, conn := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(2 * time.Second))
	stayer := &Session{conn: conn, State: &sessionData{player: models.Player{SteamID: "a"}, room: room, roomUser: 1, match: true}}
	lobby.matches.join(room.Number, host)
	lobby.matches.join(room.Number, stayer)

	go func() {
		lobby.leaveMatch(room, host)
		conn.Close()
	}()
	raw, _ := io.ReadAll(client)
	msgs := readPlainMessages(t, raw)
	if len(msgs) != 1 || msgs[0].ID != rmiNotifyGameBreak || len(msgs[0].Body) != 0 {
		t.Fatalf("the others should get only NotifyGameBreak, got %+v", msgs)
	}
	if room.InMatch() || room.State != roomStateWaiting {
		t.Fatal("the room should be back to waiting")
	}
	if room.TryFinish() {
		t.Fatal("a broken match must not be finished (paid) afterwards")
	}
}

func TestLobbyDisconnectNotifiesMatchBeforeRemovingTheSeat(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	lobby := &Lobby{logger: log, matches: newMatchSessions()}
	room := &Room{Number: 3, Users: []RoomUser{{ID: 1, SteamID: "a"}, {ID: 4, SteamID: "b"}}}
	player := models.Player{SteamID: "b"}
	lobbySession := &Session{State: &sessionData{player: player, room: room, roomUser: 4}}
	matchSession := &Session{State: &sessionData{player: player, room: room, roomUser: 4, match: true}}

	client, conn := net.Pipe()
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(2 * time.Second))
	lobby.matches.join(room.Number, matchSession)
	lobby.matches.join(room.Number, &Session{conn: conn, State: &sessionData{room: room, match: true}})
	go func() {
		defer conn.Close()
		lobby.releaseMatchSession(lobbySession)
		room.RemoveUser(4)
		lobby.releaseMatchSession(matchSession)
	}()
	raw, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	msgs := readPlainMessages(t, raw)
	if len(msgs) != 1 || msgs[0].ID != rmiNotifyLeave || !bytes.Equal(msgs[0].Body, []byte{2, 0}) {
		t.Fatalf("got %v, want one departure for seat 2", msgs)
	}
	if lobby.matches.has(room.Number, matchSession) {
		t.Fatal("disconnected player is still in the match")
	}
}
