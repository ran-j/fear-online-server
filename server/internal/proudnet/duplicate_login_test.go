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

func TestSecondLoginKicksTheFirstLobbyConnection(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	server := &Server{sessions: NewSessionRegistry()}
	player := models.Player{SteamID: "765", Name: "Raven"}

	client, conn := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(2 * time.Second))
	old := &Session{conn: conn, server: server, State: &sessionData{player: player, lobby: true}}
	match := &Session{server: server, State: &sessionData{player: player, match: true}}
	server.sessions.Bind(player.SteamID, old)
	server.sessions.Bind(player.SteamID, match)

	fresh := &Session{server: server}
	h := &Handlers{logger: log}
	go h.kickDuplicateLogins(fresh, player)

	raw, _ := io.ReadAll(client) // ends when the old connection is closed
	msgs := readPlainMessages(t, raw)
	if len(msgs) != 1 || msgs[0].ID != rmiSendKickDuplicateLogin {
		t.Fatalf("old connection got %+v, want SendKickDuplicateLogin", msgs)
	}
}
