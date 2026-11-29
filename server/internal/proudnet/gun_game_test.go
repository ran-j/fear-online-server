package proudnet

import (
	"bytes"
	"encoding/binary"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"go-service-template/internal/services"
	"go-service-template/pkg/logger"

	"github.com/stretchr/testify/mock"
)

const (
	gunGameTestMap = 9213 // Free for All Airport
	testKnife      = 23100101
)

// Every pool weapon must be a real PvP weapon of its kind, and GameServer.dll's
// prefix comparison must see any two of them (and the respawn defaults) as
// different, whatever order a match draws.
func TestGunGamePoolsAreUsable(t *testing.T) {
	items := loadCatalog(t)
	names := []string{"1_AR_M16", "2_Pistol_92F", "3_Melee_BasicKnife", "4_Frag_M67"}
	seen := map[string]bool{}
	for group, pool := range map[int][]uint32{1: gunGameGuns, 2: gunGamePistols, gunGameMeleeGroup: gunGameMelee} {
		for _, index := range pool {
			def, ok := items.Items[index]
			if !ok || def.HighGroup != itemGroupWeapon || def.MiddleGroup != group || def.OnlyPvE {
				t.Fatalf("pool weapon %d is not a PvP weapon of group %d: %+v", index, group, def)
			}
			if !seen[def.RecordName] {
				seen[def.RecordName] = true
				names = append(names, def.RecordName)
			}
		}
	}
	for i, a := range names {
		for _, b := range names[i+1:] {
			if a != b && (strings.HasPrefix(a, b) || strings.HasPrefix(b, a)) {
				t.Fatalf("%s and %s would not swap: one record name starts with the other", a, b)
			}
		}
	}
	if _, known := items.Items[gunGameStrip]; known {
		t.Fatal("the strip marker is a real item")
	}
	if len(gunGameGuns) < gunGameGunSteps {
		t.Fatal("not enough guns for a ladder")
	}
}

// Weapon records the client's database has but whose model files its archives
// do not (checked against the 2014 client: weaponsf\main\ar_aug_a3, ar_galil,
// mg_hk-mg4, smg_fmg9, sn_m82a3, weaponsf\sub\mk_23 are absent). In a
// player's hands they are invisible, so no ladder may hand one out.
var weaponRecordsWithoutModels = []string{"1_AR_Galil", "1_MG_HK_MG4", "AUG", "FMG9", "M82", "MK23", "Karambit"}

func TestGunGameLadderModels(t *testing.T) {
	items := loadCatalog(t)
	for _, pool := range [][]uint32{gunGameGuns, gunGamePistols, gunGameMelee} {
		for _, index := range pool {
			name := strings.ToLower(items.Items[index].RecordName)
			for _, missing := range weaponRecordsWithoutModels {
				if strings.Contains(name, strings.ToLower(missing)) {
					t.Fatalf("ladder weapon %d (%s) has no model in the client", index, items.Items[index].RecordName)
				}
			}
		}
	}
}

// A ladder is a pistol, then distinct guns, then a melee weapon, and differs
// from match to match.
func TestGunGameLadderDraw(t *testing.T) {
	items := loadCatalog(t)
	group := func(index uint32) int { return items.Items[index].MiddleGroup }
	orders := map[string]bool{}
	for seed := 0; seed < 20; seed++ {
		state := uint32(seed*7919 + 1)
		ladder := newGunGameLadder(func(n int) int {
			state = state*1664525 + 1013904223
			return int(state>>8) % n
		})
		if len(ladder) != gunGameSteps || group(ladder[0]) != 2 || group(ladder[len(ladder)-1]) != gunGameMeleeGroup {
			t.Fatalf("ladder %v does not run pistol to melee", ladder)
		}
		used := map[uint32]bool{}
		for _, gun := range ladder[1 : len(ladder)-1] {
			if group(gun) != 1 || used[gun] {
				t.Fatalf("ladder %v repeats a gun or has a non-primary in the middle", ladder)
			}
			used[gun] = true
		}
		key := ""
		for _, w := range ladder {
			key += string(rune(w%1000)) + ","
		}
		orders[key] = true
	}
	if len(orders) < 10 {
		t.Fatalf("20 draws gave only %d different ladders", len(orders))
	}
}

func TestGunGameSets(t *testing.T) {
	ladder := []uint32{22600401, 21600101, 21600301, 23600301}
	for _, tc := range []struct {
		tier         int
		host, player [5]uint32
	}{
		{1, [5]uint32{gunGameStrip, 22600401, 0, gunGameStrip}, [5]uint32{0, 22600401}},
		{2, [5]uint32{21600101, gunGameStrip, 0, gunGameStrip}, [5]uint32{21600101}},
		{3, [5]uint32{21600301, gunGameStrip, 0, gunGameStrip}, [5]uint32{21600301}},
		{4, [5]uint32{gunGameStrip, gunGameStrip, 23600301, gunGameStrip}, [5]uint32{0, 0, 23600301}},
		{5, [5]uint32{gunGameStrip, gunGameStrip, 23600301, gunGameStrip}, [5]uint32{0, 0, 23600301}},
	} {
		if got := gunGameSet(ladder, tc.tier, true); got != tc.host {
			t.Errorf("step %d host set = %v, want %v", tc.tier, got, tc.host)
		}
		if got := gunGameSet(ladder, tc.tier, false); got != tc.player {
			t.Errorf("step %d player set = %v, want %v", tc.tier, got, tc.player)
		}
	}
}

func TestGunGameIsChosenByRoomTitle(t *testing.T) {
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	lobby := NewLobby(log, loadCatalog(t), nil, NewRoomRegistry())
	for title, want := range map[string]bool{
		"Gun Game":        true,
		"GUNGAME all in":  true,
		"gun-game night":  true,
		"[GG] come":       true,
		"F.E.A.R. Online": false,
		"good game":       false,
	} {
		if got := lobby.wantsGunGame(&Room{MapIndex: gunGameTestMap, Title: title}); got != want {
			t.Errorf("title %q: gun game = %t, want %t", title, got, want)
		}
	}
	if lobby.wantsGunGame(&Room{MapIndex: 515, Title: "Gun Game"}) {
		t.Error("a Team Deathmatch room became a Gun Game")
	}
}

// matchTap is one match connection whose pushes the test reads back.
type matchTap struct {
	session *Session
	mu      sync.Mutex
	buf     bytes.Buffer
	conn    net.Conn
}

func newMatchTap(room *Room, userID uint32, dedi bool) *matchTap {
	client, conn := net.Pipe()
	tap := &matchTap{conn: conn}
	tap.session = &Session{conn: conn, State: &sessionData{room: room, match: true, dedi: dedi, roomUser: userID}}
	go func() {
		chunk := make([]byte, 4096)
		for {
			n, err := client.Read(chunk)
			tap.mu.Lock()
			tap.buf.Write(chunk[:n])
			tap.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return tap
}

// drain returns what was pushed since the last call.
func (m *matchTap) drain(t *testing.T) []Message {
	t.Helper()
	time.Sleep(20 * time.Millisecond)
	m.mu.Lock()
	raw := append([]byte(nil), m.buf.Bytes()...)
	m.buf.Reset()
	m.mu.Unlock()
	if len(raw) == 0 {
		return nil
	}
	return readPlainMessages(t, raw)
}

func weaponRows(msgs []Message) [][]byte {
	var rows [][]byte
	for _, msg := range msgs {
		if msg.ID == rmiNotifyUserWeaponInfo {
			rows = append(rows, msg.Body)
		}
	}
	return rows
}

func rowSet(row []byte) (set [5]uint32) {
	for slot := range set {
		set[slot] = binary.LittleEndian.Uint32(row[1+slot*4:])
	}
	return set
}

// shownKills reads the kill counts of the score rows a player was sent,
// keyed by seat (the last row of a seat wins).
func shownKills(msgs []Message) map[uint8]uint16 {
	out := map[uint8]uint16{}
	for _, msg := range msgs {
		if msg.ID == rmiNotifyGameUserInfo {
			counters := msg.Body[len(msg.Body)-10:]
			out[msg.Body[0]] = binary.LittleEndian.Uint16(counters)
		}
	}
	return out
}

func TestGunGameLadder(t *testing.T) {
	items := loadCatalog(t)
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	log.On("Error", mock.Anything).Return()
	lobby := NewLobby(log, items, nil, NewRoomRegistry())
	lobby.sessions = NewSessionRegistry()
	lobby.after = func(time.Duration, func()) {}
	room := &Room{Number: 1, MapIndex: gunGameTestMap, Title: "Gun Game", RoundLimit: 1, Dedicated: true,
		Users: []RoomUser{{ID: 21, Team: 1, Name: "ann"}, {ID: 22, Team: 1, Name: "bob"}, {ID: 23, Team: 1, Name: "cat"}}}
	room.ResetMatch()
	if !lobby.wantsGunGame(room) {
		t.Fatal("room is not a Gun Game")
	}
	ladder := []uint32{22600401, 21600101, 21600301, 21604401, 23600301} // Python, M4A1, AK47, AWP, Kukuri
	room.StartGunGame(ladder)
	room.NextRound()
	last := len(ladder)

	host := newMatchTap(room, 0, true)
	ann := newMatchTap(room, 21, false)
	bob := newMatchTap(room, 22, false)
	for _, tap := range []*matchTap{host, ann, bob} {
		lobby.matches.join(room.Number, tap.session)
		defer tap.conn.Close()
		_ = tap.conn.SetDeadline(time.Now().Add(5 * time.Second))
	}
	kill := func(killer, victim byte, weapon uint32) {
		t.Helper()
		body := make([]byte, deathReportBytes)
		body[0], body[1] = killer, victim
		binary.LittleEndian.PutUint32(body[3:], weapon)
		if err := lobby.death(host.session, Message{ID: rmiRequestDeath, Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	respawn := func(seat byte) { room.SetDown(seatUserID(room.Members(), seat), false) }
	hostRow := func() [5]uint32 {
		t.Helper()
		rows := weaponRows(host.drain(t))
		if len(rows) != 1 {
			t.Fatalf("host got %d weapon rows, want 1: %x", len(rows), rows)
		}
		return rowSet(rows[0])
	}

	// Everyone starts on the pistol alone, whatever their hangar loadout.
	hangar := gameUserEquip{UserIndex: 1, Weapon: [5]uint32{1, 2, 3, 4, 5}, Custom: [6]uint32{9}}
	if equip := lobby.gunGameEquip(room, 21, hangar, true); equip.Weapon != [5]uint32{gunGameStrip, ladder[0], 0, gunGameStrip} || equip.Custom != [6]uint32{} {
		t.Fatalf("starting host set = %+v", equip)
	}
	if equip := lobby.gunGameEquip(room, 21, hangar, false); equip.Weapon != [5]uint32{0, ladder[0]} {
		t.Fatalf("starting player set = %+v", equip)
	}

	// The first kill trades the pistol for the first gun, at once.
	kill(1, 2, ladder[0])
	if room.GunTier(21) != 2 || room.GunTier(22) != 1 {
		t.Fatalf("steps after one kill: %d %d", room.GunTier(21), room.GunTier(22))
	}
	if got, want := hostRow(), [5]uint32{ladder[1], gunGameStrip, 0, gunGameStrip, gunGameLive | gunGameFromSidearm}; got != want {
		t.Fatalf("host row = %#x, want %#x", got, want)
	}
	annMsgs := ann.drain(t)
	if rows := weaponRows(annMsgs); len(rows) != 1 || rowSet(rows[0]) != [5]uint32{ladder[1]} {
		t.Fatalf("players must get a plain row: %x", rows)
	}
	// The scoreboard counts ladder steps: ann 2, bob 1.
	if shown := shownKills(annMsgs); shown[1] != 2 || shown[2] != 1 {
		t.Fatalf("shown ladder steps = %v", shown)
	}
	if users := room.Members(); users[0].Score.Kills != 1 || users[1].Score.Kills != 0 {
		t.Fatalf("real kills changed: %+v", users)
	}
	bob.drain(t)
	respawn(2)

	// Killed in the same moment: the weapon waits for the respawn.
	kill(2, 1, ladder[0])
	host.drain(t)
	kill(1, 2, ladder[1]) // ann is still down
	if got := hostRow(); got != [5]uint32{ladder[2], gunGameStrip, 0, gunGameStrip, 0} {
		t.Fatalf("a dead killer was swapped live: %#x", got)
	}
	respawn(1)
	respawn(2)

	// A melee kill sets the victim back and still moves the killer up.
	if room.GunTier(21) != 3 || room.GunTier(22) != 2 {
		t.Fatalf("steps before the knife: %d %d", room.GunTier(21), room.GunTier(22))
	}
	kill(2, 1, testKnife)
	if room.GunTier(21) != 2 || room.GunTier(22) != 3 {
		t.Fatalf("steps after the knife: %d %d", room.GunTier(21), room.GunTier(22))
	}
	msgs := host.drain(t)
	rows := weaponRows(msgs)
	if len(rows) != 2 || rows[0][0] != 1 || rowSet(rows[0]) != [5]uint32{ladder[1], gunGameStrip, 0, gunGameStrip, 0} ||
		rows[1][0] != 2 || rowSet(rows[1]) != [5]uint32{ladder[2], gunGameStrip, 0, gunGameStrip, gunGameLive} {
		t.Fatalf("knife kill rows: %x", rows)
	}
	if shown := shownKills(bob.drain(t)); shown[1] != 2 || shown[2] != 3 {
		t.Fatalf("shown ladder steps after the knife = %v", shown)
	}
	ann.drain(t)
	respawn(1)

	// A player asking for their own weapons gets the ladder weapon back.
	change := make([]byte, changeWeaponBytes)
	change[0] = 1
	ann.session.State.(*sessionData).wireSeat = 1
	if err := lobby.changeWeapon(ann.session, Message{ID: rmiRequestChangeWeapon, Body: change}); err != nil {
		t.Fatal(err)
	}
	if got := hostRow(); got != [5]uint32{ladder[1], gunGameStrip, 0, gunGameStrip, 0} {
		t.Fatalf("own weapon request changed the ladder weapon: %#x", got)
	}

	// The last gun kill leaves only the melee weapon.
	room.GunSetTier(22, last-1)
	kill(2, 3, ladder[last-2])
	if room.GunTier(22) != last || !room.InMatch() {
		t.Fatalf("melee step not reached: step %d", room.GunTier(22))
	}
	if got, want := hostRow(), [5]uint32{gunGameStrip, gunGameStrip, ladder[last-1], gunGameStrip, gunGameLive | gunGameToMelee}; got != want {
		t.Fatalf("melee step host row = %#x, want %#x", got, want)
	}
	respawn(3)
	kill(2, 3, ladder[1])
	if !room.InMatch() {
		t.Fatal("a gun kill on the melee step ended the match")
	}
	respawn(3)
	kill(2, 3, ladder[last-1])
	if room.InMatch() {
		t.Fatal("the closing melee kill did not end the match")
	}
	if winner := freeForAllLeader(room, room.Members()); winner != 2 {
		t.Fatalf("winner seat = %d, want 2", winner)
	}
	var sawEnd bool
	for _, msg := range host.drain(t) {
		sawEnd = sawEnd || msg.ID == rmiNotifyGameEnd
	}
	if !sawEnd {
		t.Fatal("the host was not told the game ended")
	}
}

// When time runs out the player furthest up the ladder wins, kills breaking
// a tie; a shared lead goes to sudden death like Free for All. Experience
// follows the final places.
func TestGunGameStandingAndPay(t *testing.T) {
	room := &Room{Users: []RoomUser{{ID: 1}, {ID: 2}, {ID: 3}, {ID: 4}}}
	room.ResetMatch()
	room.StartGunGame([]uint32{22600401, 21600101, 21600301, 21604401, 21601301, 21600601, 23600301})
	set := func(kills ...uint16) {
		for i, k := range kills {
			room.Users[i].Score.Kills = k
		}
	}
	set(9, 4, 4, 0)
	room.GunSetTier(2, 5)
	room.GunSetTier(3, 5)
	if got := freeForAllLeader(room, room.Members()); got != 0 {
		t.Fatalf("shared lead gave seat %d", got)
	}
	set(9, 4, 6, 0)
	if got := freeForAllLeader(room, room.Members()); got != 3 {
		t.Fatalf("kills did not break the tie: seat %d", got)
	}
	room.GunSetTier(1, 6)
	if got := freeForAllLeader(room, room.Members()); got != 1 {
		t.Fatalf("highest step did not lead: seat %d", got)
	}
	// Places: 1 (step 6), 3 (step 5, 6 kills), 2 (step 5, 4 kills), 4 (step 1).
	pay := gunGameExp(room, room.Members())
	if want := map[uint32]uint64{1: 400, 3: 300, 2: 200, 4: 100}; len(pay) != 4 || pay[1] != want[1] || pay[2] != want[2] || pay[3] != want[3] || pay[4] != want[4] {
		t.Fatalf("pay by place = %v, want %v", pay, want)
	}
	if exp, _ := services.MatchPay(services.MatchOutcome{Kills: 30, Result: services.MatchWin, FixedExp: 400}); exp != 400 {
		t.Fatalf("fixed pay came out as %d", exp)
	}
	// The scoreboard caps a finished player at the ladder's length.
	room.GunSetTier(1, 8)
	lobby := &Lobby{}
	if shown := lobby.shownUsers(room, room.Members()); shown[0].Score.Kills != 7 || shown[3].Score.Kills != 1 {
		t.Fatalf("shown steps = %d, %d", shown[0].Score.Kills, shown[3].Score.Kills)
	}
}

// The Gun Game map entries are the Free for All maps again, 1000 lower: any
// room on one plays Gun Game whatever its title.
func TestGunGameMapEntries(t *testing.T) {
	items := loadCatalog(t)
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	lobby := NewLobby(log, items, nil, NewRoomRegistry())
	entries := 0
	for index, info := range items.Maps {
		if !gunGameMap(index) {
			continue
		}
		entries++
		base, ok := items.Maps[index+1000]
		if !ok || base.MapMode != mapModeFreeForAll || info.MapMode != mapModeFreeForAll || info.MapName != base.MapName {
			t.Fatalf("map %d is not the Gun Game twin of a Free for All map: %+v", index, info)
		}
		if !lobby.wantsGunGame(&Room{MapIndex: index, Title: "F.E.A.R. Online"}) {
			t.Fatalf("a room on map %d is not a Gun Game", index)
		}
	}
	if entries == 0 {
		t.Fatal("the map table has no Gun Game entries")
	}
	if lobby.wantsGunGame(&Room{MapIndex: gunGameTestMap, Title: "F.E.A.R. Online"}) {
		t.Fatal("a plain Free for All room became a Gun Game")
	}
}
