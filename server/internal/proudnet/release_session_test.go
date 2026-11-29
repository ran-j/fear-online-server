package proudnet

import (
	"testing"

	"go-service-template/internal/models"
)

// A player holds two connections while a match runs: the lobby one that owns
// the room seat, and the in-game one. Only losing the lobby connection may
// unseat them, or the next START finds an empty seat and the match never opens.
func TestReleaseSessionKeepsSeatOfMatchConnection(t *testing.T) {
	newRoom := func(server *Server) *Room {
		rooms := NewRoomRegistry()
		server.UseRooms(rooms)
		room := &Room{MaxUsers: 4}
		room.AddUser(RoomUser{Name: "leader"})
		room.AddUser(RoomUser{Name: "guest"})
		rooms.Open(room)
		return room
	}

	t.Run("dropping the match connection keeps the seat", func(t *testing.T) {
		server := NewServer(nil, nil, "", 0)
		room := newRoom(server)
		session := &Session{}
		bindMatchSession(session, models.Player{Name: "leader"}, room, 1, 1)

		server.releaseSession(session)

		if _, seated := room.Member(1); !seated {
			t.Fatal("user 1 lost their seat when only the match connection closed")
		}
	})

	t.Run("dropping the lobby connection frees the seat", func(t *testing.T) {
		server := NewServer(nil, nil, "", 0)
		room := newRoom(server)
		session := &Session{State: &sessionData{}}
		setSessionRoom(session, room)
		setSessionRoomUser(session, 1)

		server.releaseSession(session)

		if _, seated := room.Member(1); seated {
			t.Fatal("user 1 kept their seat after their lobby connection closed")
		}
	})
}
