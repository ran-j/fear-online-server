package proudnet

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"

	"go-service-template/internal/models"
)

// The menu builds its game options list one entry short for an account that
// is not adult, and then every row changes the option above it (the Gore row
// never changed gore). The flag is NotifyUserAdult 0x75D8 [u8], which nobody
// was sent; it goes out with the login pushes now.
func TestLoginTellsTheClientTheAccountIsAdult(t *testing.T) {
	client, conn := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(2 * time.Second))
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	session := &Session{conn: conn, State: &sessionData{player: models.Player{SteamID: "76561198000000001", Name: "Tester"}}}
	h := &Handlers{}
	go func() {
		if err := h.login(session, Message{}); err != nil {
			t.Error(err)
		}
		conn.Close()
	}()
	raw, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	answered := false
	for _, msg := range readPlainMessages(t, raw) {
		if msg.ID == rmiAnswerLogin {
			answered = true
		}
		if msg.ID == rmiNotifyUserAdult {
			if !answered {
				t.Fatal("the adult flag went out before the login answer")
			}
			if !bytes.Equal(msg.Body, []byte{1}) {
				t.Fatalf("NotifyUserAdult body %x, want 01", msg.Body)
			}
			return
		}
	}
	t.Fatal("no NotifyUserAdult (0x75D8) in the login pushes")
}
