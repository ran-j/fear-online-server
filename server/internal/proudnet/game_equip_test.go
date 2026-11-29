package proudnet

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"go-service-template/internal/models"
	"go-service-template/internal/repositories"
	"go-service-template/internal/services"
	"go-service-template/pkg/logger"

	"github.com/stretchr/testify/mock"
)

func TestUserEquipReturnsHolidayGrenadeForRequestedMatchSeat(t *testing.T) {
	const christmasM67 = 24600502
	player := models.Player{
		SteamID: "holiday-m67",
		Inventory: []models.InventoryItem{
			{Serial: 1, ItemIndex: christmasM67},
		},
		Loadout: []models.EquippedItem{{Slot: models.SlotWeaponFirst + 3, Serial: 1}},
	}
	repo := repositories.NewMemoryPlayerRepository()
	if err := repo.Create(context.Background(), player); err != nil {
		t.Fatal(err)
	}
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	lobby := NewLobby(log, nil, services.NewPlayerService(repo, nil, 0, 0), nil)
	room := &Room{Number: 7, Users: []RoomUser{{ID: 3}, {ID: 8, SteamID: player.SteamID}}}
	client, conn := net.Pipe()
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(2 * time.Second))
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	host := &Session{conn: conn, State: &sessionData{room: room, match: true, dedi: true}}
	done := make(chan error, 1)
	go func() {
		defer conn.Close()
		done <- lobby.userEquip(host, Message{ID: rmiRequestUserEquip, Body: []byte{2}})
	}()
	raw, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	messages := readPlainMessages(t, raw)
	if len(messages) != 2 || messages[0].ID != rmiAnswerUserEquipOK ||
		!bytes.Equal(messages[0].Body, []byte{2}) || messages[1].ID != rmiNotifyUserEquipInfo {
		t.Fatalf("match equipment response = %+v", messages)
	}
	body := messages[1].Body
	if len(body) != 77 || body[0] != 2 || binary.LittleEndian.Uint32(body[13:17]) != christmasM67 {
		t.Fatalf("seat 2 equipment does not contain the Christmas M67: %x", body)
	}
}

func TestWeaponChangePreservesMatchAndNotifiesHost(t *testing.T) {
	const (
		scopeSlot = models.SlotCustomPartFirst + 1
		shotgun   = 21601601 // SHO Series-3(H), no TruGlo mount
	)
	repo := repositories.NewMemoryPlayerRepository()
	player := models.Player{SteamID: "weapon-test", Inventory: []models.InventoryItem{
		{Serial: 4, ItemIndex: 21605602, ItemType: models.SlotWeaponFirst},
		{Serial: 9, ItemIndex: shotgun, ItemType: models.SlotWeaponFirst},
		{Serial: 17, ItemIndex: 62400201, ItemType: scopeSlot},
		{Serial: 18, ItemIndex: 62400501, ItemType: scopeSlot},
		{Serial: 19, ItemIndex: 21600101, ItemType: models.SlotWeaponFirst},
	}, Loadout: models.Loadout{{Slot: models.SlotWeaponFirst, Serial: 4}},
		Attachments: models.Attachments{
			{ParentSerial: 4, ChildSerial: 17, Slot: scopeSlot},
			{ParentSerial: 19, ChildSerial: 18, Slot: scopeSlot},
			{ParentSerial: 9, ChildSerial: 17, Slot: scopeSlot}, // invalid legacy mount
		}}
	items := loadCatalog(t)
	if got := buildUserEquip(2, player, 0, items).Custom[1]; got != 62400201 {
		t.Fatalf("M4A1 Amazon scope = %d, want its own TruGlo scope", got)
	}
	if err := repo.Create(context.Background(), player); err != nil {
		t.Fatal(err)
	}
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	lobby := NewLobby(log, items, services.NewPlayerService(repo, items, 0, 0), nil)
	room := &Room{Number: 7, State: roomStatePlaying, Users: []RoomUser{{ID: 3}, {ID: 8, SteamID: player.SteamID}}}
	client, conn := net.Pipe()
	defer client.Close()
	defer conn.Close()
	client.SetDeadline(time.Now().Add(2 * time.Second))
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	session := &Session{conn: conn}
	bindMatchSession(session, player, room, 8, 2)
	setSessionChannel(session, 3)
	lobby.matches.join(room.Number, session)
	body := make([]byte, changeWeaponBytes)
	body[0] = 2 // match seat, not the room's persistent ID
	binary.LittleEndian.PutUint16(body[1:], 9)
	done := make(chan error, 1)
	go func() {
		err := lobby.changeWeapon(session, Message{ID: rmiRequestChangeWeapon, Body: body})
		if err == nil {
			err = lobby.respawn(session, Message{})
		}
		done <- err
		conn.Close()
	}()
	got, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	want := []byte{0x13, 0x57, 4, 1, 0x5b, 0x92, 2}
	want = append(want, 0x13, 0x57, 48, 1, 0x5d, 0x92, 2)
	want = appendUint32(want, shotgun)
	want = append(want, make([]byte, 40)...)
	want = append(want, 0x13, 0x57, 4, 1, 0x42, 0x92, 2)
	want = append(want, 0x13, 0x57, 4, 1, 0x44, 0x92, 2)
	if !bytes.Equal(got, want) {
		t.Fatalf("weapon change then respawn = %x, want %x", got, want)
	}
	if sessionRoom(session) != room || sessionRoomUser(session) != 8 || sessionChannel(session) != 3 {
		t.Fatal("weapon change lost the match context")
	}
	updated, _ := resolvePlayer(session)
	if got := buildUserEquip(2, updated, 0, items).Weapon[0]; got != shotgun {
		t.Fatalf("session primary weapon = %d", got)
	}
}

func TestDedicatedWeaponChangeUsesTheRequestingPlayersMatchSeat(t *testing.T) {
	repo := repositories.NewMemoryPlayerRepository()
	player := models.Player{SteamID: "weapon-test", Inventory: []models.InventoryItem{
		{Serial: 4, ItemIndex: 21605602, ItemType: models.SlotWeaponFirst},
		{Serial: 9, ItemIndex: 21100101, ItemType: models.SlotWeaponFirst},
	}, Loadout: models.Loadout{{Slot: models.SlotWeaponFirst, Serial: 4}}}
	if err := repo.Create(context.Background(), player); err != nil {
		t.Fatal(err)
	}
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	lobby := NewLobby(log, nil, services.NewPlayerService(repo, nil, 0, 0), nil)
	room := &Room{Number: 7, State: roomStatePlaying, Dedicated: true,
		Users: []RoomUser{{ID: 3}, {ID: 8, SteamID: player.SteamID}}}
	host := &Session{State: &sessionData{room: room, match: true, dedi: true}}
	actor := &Session{}
	bindMatchSession(actor, player, room, 8, 2)
	lobby.matches.join(room.Number, host)
	lobby.matches.join(room.Number, actor)
	room.RemoveUser(3) // Loki still has the remaining player in wire seat 2.

	body := make([]byte, changeWeaponBytes)
	body[0] = 1
	binary.LittleEndian.PutUint16(body[1:], 9)
	unknown := call(t, host, lobby.changeWeapon, Message{ID: rmiRequestChangeWeapon, Body: body})
	if len(unknown) != 1 || unknown[0].ID != rmiAnswerChangeWeaponFail {
		t.Fatalf("vacated match seat accepted: %+v", unknown)
	}

	client, conn := net.Pipe()
	defer client.Close()
	defer conn.Close()
	_ = client.SetDeadline(time.Now().Add(2 * time.Second))
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	actor.conn = conn
	pushed := make(chan []byte, 1)
	go func() { raw, _ := io.ReadAll(client); pushed <- raw }()
	body[0] = 2
	responses := call(t, host, lobby.changeWeapon, Message{ID: rmiRequestChangeWeapon, Body: body})
	conn.Close()
	if len(responses) != 2 || responses[0].ID != rmiAnswerChangeWeaponOK ||
		!bytes.Equal(responses[0].Body, []byte{2}) || responses[1].ID != rmiNotifyUserWeaponInfo {
		t.Fatalf("unexpected host response: %+v", responses)
	}
	notify := responses[1].Body
	if len(notify) != 45 || notify[0] != 2 || binary.LittleEndian.Uint32(notify[1:]) != 21100101 {
		t.Fatalf("wrong updated weapon pool: %x", notify)
	}
	clientMessages := readPlainMessages(t, <-pushed)
	if len(clientMessages) != 1 || clientMessages[0].ID != rmiNotifyUserWeaponInfo ||
		!bytes.Equal(clientMessages[0].Body, notify) {
		t.Fatalf("wrong player notification: %+v", clientMessages)
	}
	updated, found, err := repo.Find(context.Background(), player.SteamID)
	if err != nil || !found || buildUserEquip(2, updated, 0, nil).Weapon[0] != 21100101 {
		t.Fatalf("weapon change was not saved to the player's loadout: %+v %v", updated.Loadout, err)
	}
	if state, _ := resolvePlayer(host); state.SteamID != "" {
		t.Fatal("dedicated server inherited the player's identity")
	}
}

func TestMatchSnapshotIncludesLocalTeam(t *testing.T) {
	repo := repositories.NewMemoryPlayerRepository()
	lobby := NewLobby(nil, nil, services.NewPlayerService(repo, nil, 0, 0), nil)
	users := []RoomUser{{ID: 3, Team: 1}, {ID: 8, Team: 2}}
	room := &Room{Number: 7, LeaderID: 3, Users: users}
	for _, user := range users {
		found := false
		for _, msg := range lobby.matchSnapshot(room, users, user.ID, false) {
			if msg.ID == rmiNotifyGameInfo {
				found = true
				want := []byte{seatIndex(users, user.ID), 1, user.Team, user.Team}
				if !bytes.Equal(msg.Body, want) {
					t.Fatalf("NotifyInfo = %x, want %x", msg.Body, want)
				}
			}
		}
		if !found {
			t.Fatal("snapshot omitted NotifyInfo")
		}
	}
}

func TestUserEquipCarriesTheTeamCharacter(t *testing.T) {
	player := models.Player{
		Inventory: []models.InventoryItem{{Serial: 1, ItemIndex: 11400801}, {Serial: 2, ItemIndex: 12400101}},
		Loadout:   models.Loadout{{Slot: models.SlotCharacterATC, Serial: 1}, {Slot: models.SlotCharacterTF, Serial: 2}},
	}
	if got := buildUserEquip(1, player, 1, nil).Look[0]; got != 12400101 {
		t.Errorf("team 1 (T.F.) character = %d", got)
	}
	if got := buildUserEquip(1, player, 2, nil).Look[0]; got != 11400801 {
		t.Errorf("team 2 (A.T.C.) character = %d", got)
	}
	player.Loadout = player.Loadout[:1]
	if got := buildUserEquip(1, player, 1, nil).Look[0]; got != 11400801 {
		t.Errorf("fallback to the other faction's character = %d", got)
	}
}
