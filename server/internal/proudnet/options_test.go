package proudnet

import (
	"bytes"
	"context"
	"fmt"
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

// call runs one handler on a fresh pipe and returns what it sent.
func call(t *testing.T, session *Session, h Handler, msg Message) []Message {
	t.Helper()
	client, conn := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(2 * time.Second))
	session.conn = conn
	go func() {
		if err := h(session, msg); err != nil {
			t.Error(err)
		}
		conn.Close()
	}()
	raw, _ := io.ReadAll(client)
	return readPlainMessages(t, raw)
}

func TestNewBadgesAndTutorialComeBackAtLogin(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	cat := loadCatalog(t)
	players := services.NewPlayerService(repositories.NewMemoryPlayerRepository(), cat, 1000, 0)
	prog := NewProgression(players, cat, log)
	player, err := players.LoginBySteam(context.Background(), "76561198000000002")
	if err != nil {
		t.Fatal(err)
	}
	session := &Session{}
	bindPlayer(session, player)

	if got := optionRow(player); !bytes.Equal(got, []byte{1, 0, 0}) {
		t.Fatalf("a new account should get the guide and no badges, got %v", got)
	}

	msgs := call(t, session, prog.openNew(1, rmiAnswerPerkOpenNewOK), Message{ID: rmiRequestPerkOpenNew, Body: []byte{1}})
	if len(msgs) != 1 || msgs[0].ID != rmiAnswerPerkOpenNewOK || len(msgs[0].Body) != 0 {
		t.Fatalf("open new answer: %+v", msgs)
	}
	call(t, session, prog.guideClear, Message{ID: rmiRequestGuideClear})
	call(t, session, prog.tutorialClear, Message{ID: rmiRequestTutorialClear})

	saved, _ := resolvePlayer(session)
	if got := optionRow(saved); !bytes.Equal(got, []byte{0, 0, 1}) {
		t.Fatalf("after the guide and a perk badge, NotifyOption should be [0 0 1], got %v", got)
	}
	if saved.Progress.TutorialStep != tutorialCleared {
		t.Fatalf("tutorial step %d", saved.Progress.TutorialStep)
	}

	msgs = call(t, session, prog.tutorialClose, Message{ID: rmiRequestTutorialClose})
	if len(msgs) != 1 || !bytes.Equal(msgs[0].Body, []byte{tutorialBackToChannel}) {
		t.Fatalf("tutorial close must carry the channel destination, got %+v", msgs)
	}
}

func TestRespawnAnswersCarryTheRequestedSeat(t *testing.T) {
	lobby := &Lobby{matches: newMatchSessions()}
	room := &Room{Number: 2, Users: []RoomUser{{ID: 1}, {ID: 2}, {ID: 3}}}
	host := &Session{State: &sessionData{room: room, roomUser: 1}}
	for _, tc := range []struct {
		h      Handler
		answer uint16
	}{
		{lobby.checkRespawn, rmiAnswerCheckRespawnOK},
		{lobby.checkRespawnInstant, rmiAnswerRespawnInstantOK},
	} {
		msgs := call(t, host, tc.h, Message{Body: []byte{3}})
		if len(msgs) != 1 || msgs[0].ID != tc.answer || !bytes.Equal(msgs[0].Body, []byte{3}) {
			t.Fatalf("0x%04X: the host asked for seat 3, got %+v", tc.answer, msgs)
		}
	}
	if msgs := call(t, host, lobby.checkRespawn, Message{}); len(msgs) != 1 || !bytes.Equal(msgs[0].Body, []byte{1}) {
		t.Fatalf("an empty request falls back to the sender's seat, got %+v", msgs)
	}
}

// SendUnreadMail's bytes are flags (the client tests == 1): three unread
// letters must still light the mail badge.
func TestUnreadMailIsAFlag(t *testing.T) {
	cat := loadCatalog(t)
	repo := repositories.NewMemoryPlayerRepository()
	players := services.NewPlayerService(repo, cat, 1000, 0)
	mail := services.NewMailService(repositories.NewMemoryMailRepository(), players)
	ctx := context.Background()
	from, _ := players.LoginBySteam(ctx, "76561198000000003")
	to, _ := players.LoginBySteam(ctx, "76561198000000004")
	from, _ = players.Rename(ctx, from.SteamID, "Sender")
	to, _ = players.Rename(ctx, to.SteamID, "Reader")
	box := NewMailbox(mail, players, nil)
	if got := box.unreadRow(to.SteamID); !bytes.Equal(got, []byte{0, 0}) {
		t.Fatalf("empty mailbox = %v", got)
	}
	for i := 0; i < 3; i++ {
		if _, _, err := mail.Send(ctx, from, "Reader", "hi", "x"); err != nil {
			t.Fatal(err)
		}
	}
	if got := box.unreadRow(to.SteamID); !bytes.Equal(got, []byte{1, 0}) {
		t.Fatalf("three unread letters = %v, want [1 0]", got)
	}
}

func TestInstantRespawnUsesTheItemAndDefuseKitReachesTheHost(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	cat := loadCatalog(t)
	players := services.NewPlayerService(repositories.NewMemoryPlayerRepository(), cat, 1000, 0)
	lobby := NewLobby(log, cat, players, NewRoomRegistry())
	ctx := context.Background()
	a, _ := players.LoginBySteam(ctx, "76561198000000020")
	b, _ := players.LoginBySteam(ctx, "76561198000000021")
	if _, _, err := players.GrantItems(ctx, a.SteamID, []uint32{43510502, 43410602}); err != nil { // Instant Respawn_Count_10, Defuse Kit_Period_24
		t.Fatal(err)
	}
	if _, _, err := players.GrantItems(ctx, b.SteamID, []uint32{42400702}); err != nil { // Ammunition Percent: same FunctionIndex, not a kit
		t.Fatal(err)
	}
	room := &Room{Number: 9, Users: []RoomUser{{ID: 1, SteamID: a.SteamID}, {ID: 2, SteamID: b.SteamID}}}

	if got := lobby.userFunctionList(room.Members()); !bytes.Equal(got, append(EncodeVarInt(1), 1, 1)) {
		t.Fatalf("function list = %v, want only seat 1 with the kit", got)
	}

	host := &Session{State: &sessionData{room: room, roomUser: 1}}
	msgs := call(t, host, lobby.checkRespawnInstant, Message{Body: []byte{1}})
	if len(msgs) != 1 || msgs[0].ID != rmiAnswerRespawnInstantOK {
		t.Fatalf("instant respawn with the item: %+v", msgs)
	}
	after, _ := players.FindMany(ctx, []string{a.SteamID})
	for _, item := range after[a.SteamID].Inventory {
		if item.ItemIndex == 43510502 && item.Value != 9 {
			t.Fatalf("instant respawns left %d, want 9", item.Value)
		}
	}
	// Seat 2 owns none: refused, with the seat and a reason.
	msgs = call(t, host, lobby.checkRespawnInstant, Message{Body: []byte{2}})
	if len(msgs) != 1 || msgs[0].ID != rmiAnswerRespawnInstantFail || len(msgs[0].Body) != 5 || msgs[0].Body[0] != 2 {
		t.Fatalf("instant respawn without the item: %+v", msgs)
	}
}

// Worn gear goes out in look[1..4] (helmet, goggle, mask, face), from the
// character the player wears for the team; gear on the other character does not.
func TestMatchLookCarriesWornGear(t *testing.T) {
	player := models.Player{
		Inventory: []models.InventoryItem{
			{Serial: 1, ItemIndex: 11100101}, // T.F. character
			{Serial: 2, ItemIndex: 11200101}, // A.T.C. character
			{Serial: 3, ItemIndex: 31400701}, // helmet
			{Serial: 4, ItemIndex: 32400101}, // goggles
			{Serial: 5, ItemIndex: 31400702}, // helmet on the other character
		},
		Loadout: models.Loadout{{Slot: models.SlotCharacterTF, Serial: 1}, {Slot: models.SlotCharacterATC, Serial: 2}},
		Attachments: models.Attachments{
			{ParentSerial: 1, ChildSerial: 3, Slot: models.SlotWearFirst},
			{ParentSerial: 1, ChildSerial: 4, Slot: models.SlotWearFirst + 1},
			{ParentSerial: 2, ChildSerial: 5, Slot: models.SlotWearFirst},
		},
	}
	tf := buildUserEquip(1, player, 1, nil)
	if tf.Look != [5]uint32{11100101, 31400701, 32400101, 0, 0} {
		t.Fatalf("team 1 look = %v", tf.Look)
	}
	atc := buildUserEquip(1, player, 2, nil)
	if atc.Look != [5]uint32{11200101, 31400702, 0, 0, 0} {
		t.Fatalf("team 2 look = %v", atc.Look)
	}
}

// RequestCreate's fourth fixed byte is the room type (Enum.Room TYPE_NORMAL 1
// / TYPE_MATCH 2), not the mode: the mode comes from the map, and the type
// goes out in Room::Info's type byte (lobby nRoomType).
func TestRoomCreateKeepsTypeAndTakesModeFromMap(t *testing.T) {
	cat := loadCatalog(t)
	lobby := &Lobby{catalog: cat}
	body := WriteProudString(nil, "room")
	body = WriteProudString(body, "")
	body = appendUint16(body, 515)
	body = append(body, 8, 2, 50, 5)   // max, type MATCH, kills, rounds
	body = appendUint16(body, 40)      // creator's ping
	body = append(body, 1, 0, 0, 1, 0) // balance, join, dead chat, perks, 3rd person
	room, err := lobby.parseCreate(body, models.Player{SteamID: "s", Name: "n"})
	if err != nil {
		t.Fatal(err)
	}
	if room.RoomType != 2 || room.DisplayModeIndex != cat.Maps[515].DisplayModeIndex {
		t.Fatalf("type %d mode %d, want type 2 mode %d", room.RoomType, room.DisplayModeIndex, cat.Maps[515].DisplayModeIndex)
	}
	info := roomInfo(room)
	// [u16 num][str title][str pw][str map][u32 leader][u16 map][u8 mode][u8 round][u8 kill][u8 count][u8 max][u8 type]...
	at := 2 + len(WriteProudString(nil, "room")) + len(WriteProudString(nil, "")) + len(WriteProudString(nil, room.MapName)) + 4 + 2 + 3 + 2
	if info[at] != 2 {
		t.Fatalf("Room::Info type byte = %d, want 2", info[at])
	}
}

func TestClanPageOpenSendsCurrentClans(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	cat := loadCatalog(t)
	playerRepo := repositories.NewMemoryPlayerRepository()
	players := services.NewPlayerService(playerRepo, cat, 100000, 0)
	clanRepo := repositories.NewMemoryClanRepository()
	clans := services.NewClanService(clanRepo, playerRepo)
	ctx := context.Background()
	for i, name := range []string{"Alpha", "Bravo"} {
		p, _ := players.LoginBySteam(ctx, fmt.Sprintf("7656119800000005%d", i))
		if _, err := clans.Create(ctx, p.SteamID, p.Name, name, [3]int32{1, 1, 1}, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := clans.RecordMatch(ctx, "Bravo", "76561198000000051", models.ClanRecord{Win: 3}); err != nil {
		t.Fatal(err)
	}
	c := NewClan(clans, players, log)
	msgs := call(t, &Session{}, c.open, Message{ID: rmiRequestClanOpen})
	if len(msgs) != 2 || msgs[0].ID != rmiNotifyCurrentClanList || msgs[1].ID != rmiAnswerClanOpenOK {
		t.Fatalf("open answers: %+v", msgs)
	}
	current, _ := clans.Current(ctx)
	if len(current) != 2 || current[0].Name != "Bravo" {
		t.Fatalf("current clans = %+v, want Bravo (more wins) first", current)
	}
	if !bytes.Equal(msgs[0].Body, clanInfoList(current)) {
		t.Fatal("the list is not the Clan::Info rows of the current clans")
	}
}

// Run Away (Fire Storm) plays the level's five rounds, whatever the create
// dialog or a later room setting asks for; so do the scenario maps.
func TestScenarioRoomsUseTheLevelsRounds(t *testing.T) {
	cat := loadCatalog(t)
	lobby := &Lobby{catalog: cat}
	for mapIndex, want := range map[uint16]uint8{423: 5, 425: 5, 704: 4, 729: 7} {
		body := WriteProudString(nil, "room")
		body = WriteProudString(body, "")
		body = appendUint16(body, mapIndex)
		body = append(body, 4, 1, 0, 4)    // max, type, kills, rounds (the dialog's 4)
		body = appendUint16(body, 40)      // creator's ping
		body = append(body, 0, 1, 0, 1, 0) // balance, join, dead chat, perks, 3rd person
		room, err := lobby.parseCreate(body, models.Player{SteamID: "s", Name: "n"})
		if err != nil {
			t.Fatal(err)
		}
		if room.RoundLimit != want {
			t.Errorf("map %d: %d rounds, want %d", mapIndex, room.RoundLimit, want)
		}
		if !scenarioRounds(cat.Maps[uint32(mapIndex)]) {
			t.Errorf("map %d: a room setting could change its rounds", mapIndex)
		}
	}
	if scenarioRounds(cat.Maps[515]) {
		t.Errorf("a team deathmatch map lost its round setting")
	}
}
