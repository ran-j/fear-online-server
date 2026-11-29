package proudnet

import (
	"bytes"
	"context"
	"io"
	"net"
	"testing"
	"time"

	"go-service-template/internal/catalog"
	"go-service-template/internal/models"
	"go-service-template/internal/repositories"
	"go-service-template/internal/services"
	"go-service-template/pkg/logger"

	"github.com/stretchr/testify/mock"
)

// RequestBreakCustomItem (0x9862) and RequestEquipCustomItem (0x9861) are the
// part's serial and nothing else (ZNetwork Send_HANGAR_CUSTOM_BREAK / _EQUIP
// take one unsigned short). A live client sent 0x9862 with body 09 00 and was
// refused as "too short" while the handlers expected [weapon][part]. The
// answers are the same serial; the slot row before them carries the weapon
// and whether the part is on it.
func TestCustomPartComesOffAndGoesBackOnByItsSerialAlone(t *testing.T) {
	const (
		weaponSerial = 10
		partSerial   = 9
		slot         = models.SlotCustomPartFirst + 1
	)
	gameCatalog, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	repo := repositories.NewMemoryPlayerRepository()
	if err := repo.Create(context.Background(), models.Player{
		SteamID: "steam-1",
		Inventory: []models.InventoryItem{
			{Serial: weaponSerial, ItemIndex: 21600101, ItemType: models.SlotWeaponFirst},
			{Serial: partSerial, ItemIndex: 62400201, ItemType: slot},
		},
		Attachments: models.Attachments{{ParentSerial: weaponSerial, ChildSerial: partSerial, Slot: slot}},
	}); err != nil {
		t.Fatal(err)
	}
	players := services.NewPlayerService(repo, gameCatalog, 0, 0)
	player, found, err := repo.Find(context.Background(), "steam-1")
	if err != nil || !found {
		t.Fatal(err, found)
	}
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	items := NewItems(players, log)

	run := func(handler func(*Session, Message) error, id uint16) []Message {
		t.Helper()
		client, conn := net.Pipe()
		defer client.Close()
		client.SetDeadline(time.Now().Add(2 * time.Second))
		conn.SetDeadline(time.Now().Add(2 * time.Second))
		session := &Session{conn: conn, State: &sessionData{player: player}}
		go func() {
			if err := handler(session, Message{ID: id, Body: []byte{partSerial, 0}}); err != nil {
				t.Error(err)
			}
			conn.Close()
		}()
		raw, err := io.ReadAll(client)
		if err != nil {
			t.Fatal(err)
		}
		return readPlainMessages(t, raw)
	}
	want := func(sent []Message, answer uint16, active byte) {
		t.Helper()
		if len(sent) != 2 {
			t.Fatalf("sent %d message(s), want the slot row and the answer: %+v", len(sent), sent)
		}
		row := []byte{partSerial, 0, weaponSerial, 0, slot, active}
		if sent[0].ID != rmiSendEquip || !bytes.Equal(sent[0].Body, row) {
			t.Fatalf("slot row %04x %x, want %04x %x", sent[0].ID, sent[0].Body, rmiSendEquip, row)
		}
		if sent[1].ID != answer || !bytes.Equal(sent[1].Body, []byte{partSerial, 0}) {
			t.Fatalf("answer %04x %x, want %04x [u16 part serial]", sent[1].ID, sent[1].Body, answer)
		}
	}

	want(run(items.breakCustom, rmiRequestBreakCustomItem), rmiAnswerBreakCustomItem, slotInactive)
	stored, _, _ := repo.Find(context.Background(), "steam-1")
	if len(stored.Attachments) != 1 || !stored.Attachments[0].Off || stored.Attachments[0].ParentSerial != weaponSerial {
		t.Fatalf("after taking the part off: %+v, want it kept with its weapon, off", stored.Attachments)
	}
	// Off the weapon: not in the match loadout, and listed as owned but off.
	stored.Loadout = models.Loadout{{Slot: models.SlotWeaponFirst, Serial: weaponSerial}}
	if got := buildUserEquip(1, stored, 1, gameCatalog).Custom[slot-models.SlotCustomPartFirst]; got != 0 {
		t.Fatalf("a part that is off went into the match as %d", got)
	}
	list := customEquipList(stored)
	if !bytes.Equal(list[len(list)-6:], []byte{partSerial, 0, weaponSerial, 0, slot, slotInactive}) {
		t.Fatalf("login row for a part that is off: %x", list)
	}

	want(run(items.equipCustom, rmiRequestEquipCustomItem), rmiAnswerEquipCustomItem, slotActive)
	stored, _, _ = repo.Find(context.Background(), "steam-1")
	if len(stored.Attachments) != 1 || stored.Attachments[0].Off {
		t.Fatalf("after putting the part back: %+v", stored.Attachments)
	}
	stored.Loadout = models.Loadout{{Slot: models.SlotWeaponFirst, Serial: weaponSerial}}
	if got := buildUserEquip(1, stored, 1, gameCatalog).Custom[slot-models.SlotCustomPartFirst]; got != 62400201 {
		t.Fatalf("the part that is back on went into the match as %d", got)
	}
}
