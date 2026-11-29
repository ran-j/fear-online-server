package proudnet

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"

	"go-service-template/internal/models"
	"go-service-template/pkg/logger"
)

// seatAndRead seats a player in a room and returns what the client was sent.
func seatAndRead(t *testing.T, room *Room, player models.Player) []Message {
	t.Helper()
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	lobby := &Lobby{logger: log, matches: newMatchSessions(), sessions: NewSessionRegistry()}
	client, conn := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(2 * time.Second))
	session := &Session{conn: conn, State: &sessionData{player: player}}
	go func() {
		if !lobby.seatPlayer(session, player, room, 1) {
			t.Error("not seated")
		}
		conn.Close()
	}()
	raw, _ := io.ReadAll(client)
	return readPlainMessages(t, raw)
}

func roomGameFlag(msgs []Message) (sent bool, value byte) {
	for _, m := range msgs {
		if m.ID == rmiNotifyRoomGame && len(m.Body) == 1 {
			return true, m.Body[0]
		}
	}
	return false, 0
}

// joinFlag is the "join in progress" byte of the NotifyRoomInfo the client got.
func joinFlag(t *testing.T, room *Room, msgs []Message) byte {
	t.Helper()
	plain := roomInfoJoin(room, false)
	for _, m := range msgs {
		if m.ID == rmiNotifyRoomInfo {
			// the same layout as roomInfo; the join byte is the 7th from the end
			if len(m.Body) != len(plain) {
				t.Fatalf("room info is %d bytes, want %d", len(m.Body), len(plain))
			}
			return m.Body[len(m.Body)-4]
		}
	}
	t.Fatal("no room info")
	return 0
}

// Somebody who joins a room whose match is running must get the room's "game in progress" flag,
// or START is a plain READY that does nothing and the match has to be remade. A player who was in
// that match (dropped out) may go back in even where the room does not let others join.
func TestJoiningARunningMatch(t *testing.T) {
	room := &Room{Number: 4, MaxUsers: 16, Users: []RoomUser{{ID: 1, SteamID: "a", Team: 1}, {ID: 2, SteamID: "dropped", Team: 2}}}
	room.ResetMatch()  // the match starts with both in it
	room.RemoveUser(2) // one of them drops out

	msgs := seatAndRead(t, room, models.Player{SteamID: "dropped", Name: "Back"})
	if sent, v := roomGameFlag(msgs); !sent || v != 1 {
		t.Fatalf("rejoining player: NotifyRoomGame sent=%v value=%d, want [1]", sent, v)
	}
	if f := joinFlag(t, room, msgs); f != 1 {
		t.Fatalf("rejoining player sees join-in-progress %d, want 1 (room does not allow joining)", f)
	}

	msgs = seatAndRead(t, room, models.Player{SteamID: "stranger", Name: "New"})
	if sent, v := roomGameFlag(msgs); !sent || v != 1 {
		t.Fatalf("new player: NotifyRoomGame sent=%v value=%d, want [1]", sent, v)
	}
	if f := joinFlag(t, room, msgs); f != 0 {
		t.Fatalf("new player sees join-in-progress %d, want the room's own setting 0", f)
	}
}

// No match running: no game flag (the client keeps its READY button).
func TestJoiningAWaitingRoom(t *testing.T) {
	room := &Room{Number: 5, MaxUsers: 16, Users: []RoomUser{{ID: 1, SteamID: "a", Team: 1}}}
	msgs := seatAndRead(t, room, models.Player{SteamID: "b", Name: "B"})
	if sent, _ := roomGameFlag(msgs); sent {
		t.Fatal("NotifyRoomGame sent for a room with no match")
	}
	if !bytes.Equal(roomInfo(room), roomInfoJoin(room, false)) {
		t.Fatal("roomInfo changed")
	}
}

// A rejoining player who is not the room leader only has READY. Pressing it
// during the room's match sends them into the match.
func TestReadyDuringTheMatchRejoins(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	lobby := &Lobby{logger: log, matches: newMatchSessions(), sessions: NewSessionRegistry(), tickets: newMatchTickets()}
	room := &Room{Number: 4, MaxUsers: 4, Host: "203.0.113.10", LeaderID: 2, Users: []RoomUser{{ID: 1, SteamID: "back", Team: 1}, {ID: 2, SteamID: "lead", Team: 1}}}
	room.ResetMatch()
	lobby.matches.begin(room.Number)
	lobby.matches.live[room.Number] = true // everyone loaded: the match is on
	client, conn := net.Pipe()
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(2 * time.Second))
	session := &Session{conn: conn, State: &sessionData{player: models.Player{SteamID: "back"}, room: room, roomUser: 1}}
	go func() {
		if err := lobby.ready(session, Message{ID: rmiRequestRoomReady}); err != nil {
			t.Error(err)
		}
		conn.Close()
	}()
	raw, _ := io.ReadAll(client)
	var ids []uint16
	for _, m := range readPlainMessages(t, raw) {
		ids = append(ids, m.ID)
	}
	want := []uint16{rmiAnswerRoomReady, rmiAnswerGameIntrudeOK, rmiNotifyGameIntrude}
	if len(ids) != len(want) {
		t.Fatalf("sent %#x, want %#x", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("sent %#x, want %#x", ids, want)
		}
	}
	if user, _ := room.Member(1); user.WireState == wireStateReady {
		t.Error("READY during the match toggled the ready state instead")
	}
}

// Before and after a match READY is still READY.
func TestReadyOutsideAMatchToggles(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	lobby := &Lobby{logger: log, matches: newMatchSessions(), sessions: NewSessionRegistry()}
	room := &Room{Number: 4, MaxUsers: 4, LeaderID: 2, Users: []RoomUser{{ID: 1, SteamID: "a", Team: 1}, {ID: 2, SteamID: "lead", Team: 1}}}
	client, conn := net.Pipe()
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(2 * time.Second))
	session := &Session{conn: conn, State: &sessionData{player: models.Player{SteamID: "a"}, room: room, roomUser: 1}}
	go func() {
		_ = lobby.ready(session, Message{ID: rmiRequestRoomReady})
		conn.Close()
	}()
	_, _ = io.ReadAll(client)
	if user, _ := room.Member(1); user.WireState != wireStateReady {
		t.Fatalf("READY in a waiting room did not toggle (state %d)", user.WireState)
	}
}
