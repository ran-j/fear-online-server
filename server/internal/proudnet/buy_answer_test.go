package proudnet

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"go-service-template/internal/catalog"
	"go-service-template/internal/repositories"
	"go-service-template/internal/services"
	"go-service-template/pkg/logger"

	"github.com/stretchr/testify/mock"
)

// The menu's ItemBuyOk(serial, itemIndex) needs the bought item's index: the
// clan mark window only learns its Clan Mark Change ticket arrived from it.
func TestBuyAnswerCarriesTheItemIndex(t *testing.T) {
	gameCatalog, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	players := services.NewPlayerService(repositories.NewMemoryPlayerRepository(), gameCatalog, 100000, 100000)
	player, err := players.LoginBySteam(context.Background(), "76561198000000077")
	if err != nil {
		t.Fatal(err)
	}
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	items := NewItems(players, log)

	client, conn := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(2 * time.Second))
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	session := &Session{conn: conn, State: &sessionData{player: player}}

	const clanMarkChange = 44510502
	go func() {
		if err := items.buy(session, Message{ID: rmiRequestBuyItem, Body: appendUint32(nil, clanMarkChange)}); err != nil {
			t.Error(err)
		}
		conn.Close()
	}()
	raw, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range readPlainMessages(t, raw) {
		if msg.ID != rmiAnswerBuyItem {
			continue
		}
		if len(msg.Body) != 6 {
			t.Fatalf("AnswerBuyItemSuccess body %x, want [u16 serial][u32 item]", msg.Body)
		}
		if got := binary.LittleEndian.Uint32(msg.Body[2:]); got != clanMarkChange {
			t.Fatalf("answer names item %d, want %d", got, clanMarkChange)
		}
		return
	}
	t.Fatal("no AnswerBuyItemSuccess sent")
}
