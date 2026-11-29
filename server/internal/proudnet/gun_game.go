package proudnet

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"
)

// Gun Game is Free for All with a weapon ladder: everyone starts on the first
// weapon, each kill hands the killer the next one, and the match goes to the
// first player to get a kill on the last step. A melee kill also sets the
// victim back one step.
//
// Each match draws its own ladder: a pistol first, then gunGameGunSteps
// primaries in random order, and a melee weapon last (so the winning kill is
// a melee kill). A player carries only the ladder weapon, plus the default
// knife while on a gun.
//
// To the game a Gun Game room is a Free for All room: on one of the Gun Game
// map entries (gunGameMap), or with a title that asks for it ("Gun Game",
// "gungame", "[GG]"). The HUD, scoreboard and results are the Free for All
// ones. The lobby owns the rules:
//
//   - Every loadout sent into the match (snapshot 0x9223, query 0x9224) holds
//     the ladder weapon instead of the hangar set. On respawn GameServer.dll
//     (SetCustomLoadout_UJ) fills a slot holding 0 with its default (M16,
//     M92F, knife, frag) and leaves a slot empty when the item is unknown, so
//     the dedicated server's rows carry gunGameStrip in the slots to empty.
//     Players get 0 there instead: their copy is only informational.
//   - A kill re-sends the killer's set as NotifyUserWeaponInfo 0x925D. The
//     dedicated server's copy carries a gunGameLive marker in the unused fifth
//     weapon slot: the ZNetwork proxy sees it in the WEAPON_CHANGE host
//     callback and swaps the living player's weapons at once (proxy.c,
//     gun_game_weapon_change). Without the marker the set waits for the
//     respawn.
//   - The score rows players get count ladder steps as kills, so the Free for
//     All scoreboard sorts by ladder and the top bar reads "step/steps".
//
// Every ladder weapon must have its model in the client's archives: the
// Galil ARM (1_AR_Galil, weaponsf\main\ar_galil) and HK MG4 (1_MG_HK_MG4,
// weaponsf\main\mg_hk-mg4) have database records but no files, so they were
// invisible in the player's hands and are left out (TestGunGameLadderModels).
//
// GameServer.dll's live swap compares the new weapon's record name with the
// carried one over the new name's length only, so no two ladder weapons may
// have record names where one starts with the other.
var (
	gunGamePistols = []uint32{
		22100201, // Beretta M92F
		22600101, // Desert Eagle
		22600301, // Glock 17C
		22600401, // Python
	}
	gunGameGuns = []uint32{
		21601801, // Kriss Vector
		21601001, // HK MP7
		21600201, // HK G36C
		21601901, // KAC-PDW
		21602101, // FD99
		21600101, // M4A1
		21601401, // FAMAS
		21600301, // AK47
		21602701, // HK416
		21601501, // Patten PK470
		21600801, // M1014
		21600701, // Remington M870
		21604501, // KSG-15
		21601601, // SHO Series-3
		21601301, // M249 SAW
		21601701, // HV Hammerhead
		21602401, // HV Orca
		21602501, // Impact Hammer
		21602001, // Dragunov SVD
		21600601, // M40A3
		21604401, // AWP
		21600501, // Cheytac M200
		21602801, // DSR-1
		21602901, // N3
	}
	gunGameMelee = []uint32{
		23100101, // Knife
		23600301, // Kukuri
		23600401, // G3B USMC
		23600501, // Axe
		23600701, // Sickle
	}
)

const (
	gunGameGunSteps = 13
	// gunGameSteps is the ladder's length: pistol, guns, melee.
	gunGameSteps = 1 + gunGameGunSteps + 1

	// gunGameStrip is an item index GameServer.dll does not know: a weapon
	// slot holding it stays empty instead of getting the default weapon.
	gunGameStrip uint32 = 1

	// gunGameLive in Weapon[4] of the dedicated server's 0x925D row asks the
	// proxy to swap the weapons of a living player now. The low bits tell it
	// what kind of step this is.
	gunGameLive        uint32 = 0x47474701
	gunGameFromSidearm uint32 = 0x02 // the weapon being replaced is the pistol
	gunGameToMelee     uint32 = 0x04 // the gun goes, only melee stays

	// gunGameHostKillLimit keeps GameServer.dll's own score limit (host data
	// +780) out of the way: with set-backs a player can need more kills than
	// the ladder has steps.
	gunGameHostKillLimit = 250

	itemGroupWeapon   = 2 // GameItem HighGroup of weapons
	gunGameMeleeGroup = 3 // GameItem MiddleGroup of melee weapons
)

// newGunGameLadder draws a match's ladder.
func newGunGameLadder(intn func(int) int) []uint32 {
	ladder := make([]uint32, 0, gunGameSteps)
	ladder = append(ladder, gunGamePistols[intn(len(gunGamePistols))])
	guns := append([]uint32(nil), gunGameGuns...)
	for i := len(guns) - 1; i > 0; i-- {
		j := intn(i + 1)
		guns[i], guns[j] = guns[j], guns[i]
	}
	ladder = append(ladder, guns[:gunGameGunSteps]...)
	return append(ladder, gunGameMelee[intn(len(gunGameMelee))])
}

// gunGameSet is the weapon block (primary, sidearm, melee, grenade, support)
// carried on a ladder step. host is the dedicated server's copy, which names
// the slots to leave empty.
func gunGameSet(ladder []uint32, tier int, host bool) [5]uint32 {
	if len(ladder) == 0 {
		return [5]uint32{}
	}
	var none uint32
	if host {
		none = gunGameStrip
	}
	last := len(ladder)
	switch {
	case tier <= 1:
		return [5]uint32{none, ladder[0], 0, none, 0}
	case tier >= last:
		return [5]uint32{none, none, ladder[last-1], none, 0}
	default:
		return [5]uint32{ladder[tier-1], none, 0, none, 0}
	}
}

// wantsGunGame: a Free for All room on a Gun Game map, or whose title names
// the mode.
func (l *Lobby) wantsGunGame(room *Room) bool {
	return l.mapMode(room) == mapModeFreeForAll && (gunGameMap(room.MapIndex) || gunGameTitle(room.Title))
}

// gunGameMap: the Gun Game entries of the map table are the Free for All
// maps again, 1000 lower (8213 is 9213's map). The client lists them as their
// own "Gun Game" mode on the host screen (Common.ModeInfo.IsGunGameRow in
// mp.gfx / main.gfx); to everything else they are Free for All maps.
func gunGameMap(mapIndex uint32) bool { return mapIndex >= 8000 && mapIndex < 9000 }

func gunGameTitle(title string) bool {
	title = strings.ToLower(title)
	squeezed := strings.NewReplacer(" ", "", "-", "", "_", "").Replace(title)
	return strings.Contains(squeezed, "gungame") || strings.Contains(title, "[gg]")
}

// gunGameEquip swaps a loadout headed into a Gun Game match for the player's
// ladder weapon.
func (l *Lobby) gunGameEquip(room *Room, userID uint32, equip gameUserEquip, host bool) gameUserEquip {
	if room == nil || !room.GunGame() {
		return equip
	}
	equip.Weapon = gunGameSet(room.GunLadder(), room.GunTier(userID), host && room.Dedicated)
	equip.Custom = [6]uint32{}
	return equip
}

// gunGamePush re-sends one player's weapons to the match. A non-zero live
// (gunGameLive plus step bits) asks the dedicated server to hand them over
// now rather than on the next respawn.
func (l *Lobby) gunGamePush(room *Room, userID uint32, live uint32) {
	seat := seatIndex(room.Members(), userID)
	if seat == 0 {
		return
	}
	row := l.gunGameEquip(room, userID, gameUserEquip{UserIndex: seat}, false).row()[:1+(5+6)*4]
	host := l.gunGameEquip(room, userID, gameUserEquip{UserIndex: seat}, true)
	host.Weapon[4] = live
	hostRow := host.row()[:1+(5+6)*4]
	for _, member := range l.matches.in(room.Number) {
		body := row
		if sessionIsDedi(member) {
			body = hostRow
		}
		if err := member.SendPlain(Message{ID: rmiNotifyUserWeaponInfo, Body: body}); err != nil {
			l.logger.Error(fmt.Sprintf("game: push gun game weapons to room %d: %v", room.Number, err))
		}
	}
}

// gunGameTell writes a server line into one player's in-match chat.
func (l *Lobby) gunGameTell(room *Room, userID uint32, text string) {
	msg := Message{ID: rmiNotifyGameChatAll, Body: notifyChatRow(noticeSpeaker, text, chatTypeDefault, 0)}
	for _, member := range l.matches.in(room.Number) {
		if !sessionIsDedi(member) && sessionRoomUser(member) == userID {
			_ = member.SendPlain(msg)
		}
	}
}

func (l *Lobby) gunGameTellAll(room *Room, text string) {
	l.tellMatchPlayers(room, Message{ID: rmiNotifyGameChatAll, Body: notifyChatRow(noticeSpeaker, text, chatTypeDefault, 0)})
}

func (l *Lobby) gunGameWeaponName(room *Room, tier int) string {
	ladder := room.GunLadder()
	if tier < 1 || tier > len(ladder) {
		return fmt.Sprintf("weapon %d", tier)
	}
	if l.catalog != nil {
		if def, ok := l.catalog.Items[ladder[tier-1]]; ok && def.EngName != "" {
			name, _, _ := strings.Cut(def.EngName, "_")
			return name
		}
	}
	return fmt.Sprintf("weapon %d", tier)
}

// gunGameRoomNotice tells someone entering a Gun Game room what it plays.
func (l *Lobby) gunGameRoomNotice(session *Session, room *Room) {
	if l.wantsGunGame(room) {
		_ = session.SendPlain(Message{ID: rmiNotifyChat, Body: noticeRow("This room plays Gun Game: every kill gives the next weapon, the last one is a melee weapon.")})
	}
}

// gunGameStart announces the rules once the round begins.
func (l *Lobby) gunGameStart(room *Room) {
	l.gunGameTellAll(room, fmt.Sprintf(
		"Gun Game: every kill gives you the next of %d weapons. The last is a melee weapon: a kill with it wins. A melee kill sets the victim back one weapon.",
		len(room.GunLadder())))
}

// gunGameKill applies a kill to the ladder. weapon is the item the host
// reported for the kill (0 when it reported none).
func (l *Lobby) gunGameKill(room *Room, killer, victim uint32, weapon uint32) {
	if killer == victim {
		return
	}
	if _, seated := room.Member(killer); !seated {
		return
	}
	melee := false
	if l.catalog != nil {
		if def, ok := l.catalog.Items[weapon]; ok {
			melee = def.HighGroup == itemGroupWeapon && def.MiddleGroup == gunGameMeleeGroup
		}
	}
	last := len(room.GunLadder())
	defer l.gunGameScoreRows(room, killer, victim)
	if melee {
		if tier, moved := room.GunSetback(victim); moved {
			l.gunGamePush(room, victim, 0) // dead: the respawn hands it over
			l.gunGameTell(room, victim, fmt.Sprintf("Knifed! Back to weapon %d/%d: %s", tier, last, l.gunGameWeaponName(room, tier)))
		}
	}
	tier := room.GunTier(killer)
	if tier >= last {
		if !melee {
			l.gunGameTell(room, killer, "You need a kill with your melee weapon to win.")
			return
		}
		room.GunSetTier(killer, last+1)
		l.logger.Info(fmt.Sprintf("game: room %d gun game won by user %d", room.Number, killer))
		l.endRound(room, "gun game")
		return
	}
	newTier := room.GunAdvance(killer)
	// Someone killed in the same moment gets the weapon when they respawn.
	var live uint32
	if !room.IsDown(killer) && room.Dedicated {
		live = gunGameLive
		if tier == 1 {
			live |= gunGameFromSidearm
		}
		if newTier >= last {
			live |= gunGameToMelee
		}
	}
	l.logger.Info(fmt.Sprintf("game: room %d user %d gun game weapon %d/%d (live %#x)", room.Number, killer, newTier, last, live))
	l.gunGamePush(room, killer, live)
	if newTier >= last {
		l.gunGameTell(room, killer, fmt.Sprintf("Last weapon: %s. One kill with it wins!", l.gunGameWeaponName(room, newTier)))
		if player, ok := room.Member(killer); ok {
			l.gunGameTellAll(room, player.Name+" is on the last weapon!")
		}
		return
	}
	l.gunGameTell(room, killer, fmt.Sprintf("Weapon %d/%d: %s", newTier, last, l.gunGameWeaponName(room, newTier)))
}

// gunGameScoreRows re-sends the score rows of players whose ladder step may
// have changed.
func (l *Lobby) gunGameScoreRows(room *Room, ids ...uint32) {
	for i, user := range l.shownUsers(room, room.Members()) {
		for _, id := range ids {
			if user.ID == id {
				row := appendGameUser(nil, uint8(i+1), user, l.gradeOfUser(user))
				l.tellMatchPlayers(room, Message{ID: rmiNotifyGameUserInfo, Body: row})
				break
			}
		}
	}
}

// shownUsers is the roster as its score rows go to the players. In Gun Game
// the kill count they see is the ladder step (capped at the ladder's length),
// which is what the Free for All scoreboard sorts by and the top bar shows.
// Records and pay keep using the real scores.
func (l *Lobby) shownUsers(room *Room, users []RoomUser) []RoomUser {
	if room == nil || !room.GunGame() {
		return users
	}
	last := len(room.GunLadder())
	out := append([]RoomUser(nil), users...)
	for i := range out {
		tier := room.GunTier(out[i].ID)
		if tier > last {
			tier = last
		}
		out[i].Score.Kills = uint16(tier)
	}
	return out
}

// gunGameStanding orders the players from first place down: ladder step,
// then kills, then fewer deaths.
func gunGameStanding(room *Room, users []RoomUser) []RoomUser {
	out := append([]RoomUser(nil), users...)
	sort.SliceStable(out, func(a, b int) bool {
		ta, tb := room.GunTier(out[a].ID), room.GunTier(out[b].ID)
		switch {
		case ta != tb:
			return ta > tb
		case out[a].Score.Kills != out[b].Score.Kills:
			return out[a].Score.Kills > out[b].Score.Kills
		default:
			return out[a].Score.Deaths < out[b].Score.Deaths
		}
	})
	return out
}

// gunGameExp pays by final place: 100 for last place and 100 more for each
// place above it.
func gunGameExp(room *Room, users []RoomUser) map[uint32]uint64 {
	standing := gunGameStanding(room, users)
	pay := make(map[uint32]uint64, len(standing))
	for place, user := range standing {
		pay[user.ID] = uint64(len(standing)-place) * 100
	}
	return pay
}

// gunGameLeader is the one-based seat of the player furthest up the ladder,
// kills breaking a tie; 0 when the lead is shared.
func gunGameLeader(room *Room, users []RoomUser) uint8 {
	var winner uint8
	bestTier, bestKills := 0, uint16(0)
	for index, user := range users {
		tier := room.GunTier(user.ID)
		switch {
		case tier > bestTier || (tier == bestTier && user.Score.Kills > bestKills):
			bestTier, bestKills = tier, user.Score.Kills
			winner = uint8(index + 1)
		case tier == bestTier && user.Score.Kills == bestKills:
			winner = 0
		}
	}
	return winner
}

// freeForAllLeader is the sole leader's seat under the room's rules.
func freeForAllLeader(room *Room, users []RoomUser) uint8 {
	if room.GunGame() {
		return gunGameLeader(room, users)
	}
	return freeForAllWinner(users)
}

// gunGameRandom is the lobby's source for ladder draws.
func gunGameRandom(n int) int { return rand.Intn(n) }
