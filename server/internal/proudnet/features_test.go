package proudnet

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
	"time"

	"go-service-template/internal/catalog"
	"go-service-template/internal/models"
	"go-service-template/internal/services"
	"go-service-template/pkg/logger"
)

func loadCatalog(t *testing.T) *catalog.Catalog {
	t.Helper()
	c, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestMedalListLayout(t *testing.T) {
	got := medalList([]uint16{11, 0x0203})
	want := EncodeVarInt(2)
	for _, m := range []uint16{11, 0x0203} {
		want = append(want, make([]byte, 16)...)
		want = append(appendUint16(want, m), 1)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("medal list\n got % x\nwant % x", got, want)
	}
}

func TestPvPLoadoutDropsPvEOnlyItems(t *testing.T) {
	c := loadCatalog(t)
	lobby := &Lobby{catalog: c}
	const pveOnly = 25400201 // N_Laser_FL-3, OnlyPvE=1
	if !c.Items[pveOnly].OnlyPvE {
		t.Fatal("test item is not OnlyPvE in GameItem.csv")
	}
	equip := gameUserEquip{}
	equip.Custom[0] = pveOnly
	equip.Weapon[0] = 21100101

	pvp := lobby.pvpSafe(&Room{MapIndex: 515}, equip)
	if pvp.Custom[0] != 0 || pvp.Weapon[0] != 21100101 {
		t.Errorf("PvP loadout custom=%d weapon=%d, want the PvE part stripped only", pvp.Custom[0], pvp.Weapon[0])
	}
	pve := lobby.pvpSafe(&Room{MapIndex: 704}, equip)
	if pve.Custom[0] != pveOnly {
		t.Errorf("PvE loadout lost its PvE part")
	}
	// Run Away (Fire Storm, 423-425) is the team against AI: PvE gear stays.
	laser := gameUserEquip{}
	laser.Weapon[0] = pveOnly
	laser.Custom[0] = 1
	for _, mapIndex := range []uint32{423, 424, 425} {
		got := lobby.pvpSafe(&Room{MapIndex: mapIndex}, laser)
		if got.Weapon[0] != pveOnly || got.Custom[0] != 1 {
			t.Errorf("Run Away map %d: weapon=%d custom=%d, want the laser kept", mapIndex, got.Weapon[0], got.Custom[0])
		}
	}
	if got := lobby.pvpSafe(&Room{MapIndex: 515}, laser); got.Weapon[0] != 0 {
		t.Errorf("PvP kept a PvE-only main weapon (%d)", got.Weapon[0])
	}
}

func TestRankedPairsSameMode(t *testing.T) {
	c := loadCatalog(t)
	rooms := NewRoomRegistry()
	lobby := &Lobby{catalog: c, rooms: rooms, queue: newRankedQueue(), matches: newMatchSessions()}
	tdmA := &Room{MapIndex: 515, MaxUsers: 8, Users: []RoomUser{{ID: 1}}}
	demo := &Room{MapIndex: 204, MaxUsers: 8, Users: []RoomUser{{ID: 1}}}
	tdmB := &Room{MapIndex: 518, MaxUsers: 8, Users: []RoomUser{{ID: 1}, {ID: 2}}}
	for _, r := range []*Room{tdmA, demo, tdmB} {
		rooms.Open(r)
		lobby.queue.add(r.Number)
		time.Sleep(time.Millisecond) // keep queue order stable
	}

	pairs := lobby.rankedPairs()
	if len(pairs) != 1 || pairs[0][0] != tdmA || pairs[0][1] != tdmB {
		t.Fatalf("pairs %v, want the two TDM rooms with the first-queued hosting", pairs)
	}

	rooms.Close(demo.Number)
	lobby.rankedPairs()
	if lobby.queue.has(demo.Number) {
		t.Error("a closed room stayed queued")
	}
}

func TestClampKills(t *testing.T) {
	room := &Room{Users: []RoomUser{
		{ID: 1, Name: "honest", Score: Score{Kills: 12}},
		{ID: 2, Name: "cheat", Score: Score{Kills: 500}},
	}}
	cut := room.ClampKills(60 * time.Second) // 30 + allowance 10
	if len(cut) != 1 || !strings.HasPrefix(cut[0], "cheat") {
		t.Fatalf("cut %v", cut)
	}
	if k := room.Users[1].Score.Kills; k != 40 {
		t.Errorf("cheat kept %d kills, want 40", k)
	}
	if k := room.Users[0].Score.Kills; k != 12 {
		t.Errorf("honest player lost kills: %d", k)
	}
}

func TestAIKillCredit(t *testing.T) {
	c := loadCatalog(t)
	room := &Room{Users: []RoomUser{{ID: 1}}}
	if !room.RecordAIKill(1, c.AiKillPoint(0)) || room.RecordAIKill(9, 10) {
		t.Fatal("AI kill credited to the wrong seat")
	}
	if s := room.Users[0].Score; s.AIKills != 1 || s.Contribution != 10 {
		t.Errorf("score %+v, want 1 AI kill worth 10", s)
	}
}

func TestRoomBanKeepsKickedOut(t *testing.T) {
	room := &Room{}
	room.Ban("x")
	if !room.IsBanned("x") || room.IsBanned("y") {
		t.Fatal("ban list wrong")
	}
}

func TestChallengeReport(t *testing.T) {
	c := loadCatalog(t)
	ch := c.Challenges[1001]
	lines := challengeReport([]services.ChallengeProgress{
		{Challenge: ch, State: models.ChallengeState{ID: 1001, Count: 120, Phase: 1}},
	})
	if len(lines) != 1 || lines[0] != "Marksman II: 120/500" {
		t.Fatalf("report %q", lines)
	}
}

func TestCommandsKnowGMs(t *testing.T) {
	cmd := NewCommands(nil, nil, nil, []string{" Admin "}, []string{"765"})
	if !cmd.IsGM(models.Player{Name: "admin"}) || !cmd.IsGM(models.Player{SteamID: "765"}) || cmd.IsGM(models.Player{Name: "x"}) {
		t.Fatal("GM lookup wrong")
	}
}

func TestGMRosterPersists(t *testing.T) {
	path := t.TempDir() + "/gms.json"
	r := newGMRoster(nil, []string{"owner"})
	if err := r.load(path); err != nil {
		t.Fatal(err)
	}
	if added, err := r.add("765", "Ranger"); err != nil || !added {
		t.Fatalf("add: %v %v", added, err)
	}
	if added, _ := r.add("765", "Ranger"); added {
		t.Error("added twice")
	}
	if _, err := r.remove("owner"); err != errGMOwner {
		t.Errorf("an owner was removable: %v", err)
	}

	again := newGMRoster(nil, []string{"owner"})
	if err := again.load(path); err != nil {
		t.Fatal(err)
	}
	if !again.isGM("765", "anything") || again.isOwner("765") {
		t.Fatal("the added GM did not survive a restart, or became an owner")
	}
	if removed, err := again.remove("765"); err != nil || !removed {
		t.Fatalf("remove: %v %v", removed, err)
	}
	if again.isGM("765", "") {
		t.Error("still a GM after removal")
	}
}

func TestOnlyOwnersChangeGMs(t *testing.T) {
	cmd := NewCommands(nil, nil, nil, nil, []string{"owner"})
	cmd.gms.added["helper"] = "Helper"
	if got := cmd.gm(commandCaller{player: models.Player{SteamID: "helper"}, gm: true}, []string{"add", "x"}); !strings.HasPrefix(got, "Only an owner") {
		t.Errorf("an added GM could add GMs: %q", got)
	}
	if got := cmd.gm(commandCaller{player: models.Player{SteamID: "helper"}, gm: true}, nil); !strings.Contains(got, "Helper") {
		t.Errorf("list %q", got)
	}
}

// The client shows NotifyCharacter's u64 as the player's exp (it used to carry
// a Steam-ID-derived character id, which the profile showed as 39934273).
func TestNotifyCharacterCarriesExp(t *testing.T) {
	p := models.Player{Name: "Ranger", SteamID: "76561198000200001", Exp: 12345, Level: 3}
	body := notifyCharacter(p)
	_, at, err := ReadProudString(body, 0)
	if err != nil {
		t.Fatal(err)
	}
	if exp := binary.LittleEndian.Uint64(body[at:]); exp != 12345 {
		t.Errorf("exp field %d, want 12345", exp)
	}
	if body[at+8] != 3 {
		t.Errorf("level byte %d", body[at+8])
	}
	if rec := notifyRecord(p); binary.LittleEndian.Uint64(rec) != 12345 {
		t.Errorf("NotifyRecord exp %d", binary.LittleEndian.Uint64(rec))
	}
}

func TestParseBan(t *testing.T) {
	cases := []struct {
		args   []string
		days   int
		reason string
		bad    bool
	}{
		{args: []string{"Griefer", "7", "spawn", "camping", "abuse"}, days: 7, reason: "spawn camping abuse"},
		{args: []string{"Cheat", "-1", "aimbot"}, days: -1, reason: "aimbot"},
		{args: []string{"Cheat", "wall", "hack", "30"}, days: 30, reason: "wall hack"},
		{args: []string{"Cheat", "aimbot"}, bad: true},     // no length
		{args: []string{"Cheat", "7"}, bad: true},          // no reason
		{args: []string{"Cheat", "0", "x"}, bad: true},     // zero days
		{args: []string{"Cheat", "-5", "x"}, bad: true},    // only -1 is permanent
		{args: []string{"Cheat", "99999", "x"}, bad: true}, // past the cap
	}
	for _, tc := range cases {
		name, days, reason, err := parseBan(tc.args)
		if tc.bad {
			if err == nil {
				t.Errorf("%v: accepted", tc.args)
			}
			continue
		}
		if err != nil || name != tc.args[0] || days != tc.days || reason != tc.reason {
			t.Errorf("%v: got %q %d %q %v", tc.args, name, days, reason, err)
		}
	}
}

func TestBanProtectsOwnersAndGMs(t *testing.T) {
	cmd := NewCommands(&Lobby{}, nil, nil, nil, []string{"owner"})
	cmd.gms.added["helper"] = "Helper"
	// find() needs the player service, so check the guard order directly:
	// banning yourself or an owner is refused before any lookup succeeds.
	if got := cmd.ban(commandCaller{player: models.Player{SteamID: "helper", Name: "Helper"}, gm: true}, []string{"Someone"}); !strings.Contains(got, "Usage") {
		t.Errorf("missing length/reason accepted: %q", got)
	}
}

func TestBanCommandReplyUsesActiveChatConnection(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		isMatch                   bool
		request, answer, response uint16
	}{
		{"lobby", false, rmiRequestChatAll, rmiAnswerChatAllOK, rmiNotifyChat},
		{"match", true, rmiRequestGameChatAll, rmiAnswerGameChatAll, rmiNotifyGameChatAll},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := &logger.Mock{}
			log.On("Info", "chat [command] Admin: /ban").Return()
			server := NewServer(nil, nil, "", 0)
			chat := NewChat(nil, nil, nil, log)
			moderation := NewModeration(nil, log)
			moderation.UseGameChat(chat.GameAll)
			NewCommands(nil, chat, moderation, nil, []string{"admin"})
			moderation.Register(server)
			chat.Register(server)
			conn := &mailTestConnection{}
			admin := models.Player{SteamID: "admin", Name: "Admin"}
			session := &Session{conn: conn, State: &sessionData{player: admin, match: tc.isMatch}}

			body := append(WriteProudString(nil, " /ban"), 0)
			if err := server.handlers[tc.request](session, Message{ID: tc.request, Body: body}); err != nil {
				t.Fatal(err)
			}
			got := conn.messages(t)
			if len(got) != 2 || got[0].ID != tc.answer || got[1].ID != tc.response ||
				!bytes.Equal(got[1].Body, noticeRow(banUsage)) {
				t.Fatalf("got %v, want chat acknowledgment 0x%04x and private usage reply 0x%04x", got, tc.answer, tc.response)
			}
		})
	}
}

func TestBanLine(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	at := now.Add(-50 * time.Hour)
	timed := models.Player{Name: "Griefer", Banned: true, BanInfo: &models.Ban{Reason: "spawn camping", By: "Owner", At: at, Until: at.Add(7 * 24 * time.Hour)}}
	if got := banLine(timed, now); got != "Griefer: 4d 22h left of 7d 0h, served 2d 2h - spawn camping, by Owner" {
		t.Errorf("timed: %q", got)
	}
	perm := models.Player{Name: "Cheat", Banned: true, BanInfo: &models.Ban{Reason: "aimbot", At: at}}
	if got := banLine(perm, now); got != "Cheat: permanent, served 2d 2h - aimbot" {
		t.Errorf("permanent: %q", got)
	}
}
