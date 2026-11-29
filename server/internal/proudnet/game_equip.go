package proudnet

import (
	"encoding/binary"
	"fmt"
	"time"

	"go-service-template/internal/catalog"
	"go-service-template/internal/models"
)

// In-match equipment. The hangar loadout does not travel into the game on its
// own, and 0x909D is a *query*, not an announcement: it carries a single byte,
// the index of the player being asked about, and the server is the authority
// that answers with that player's set.
//
//	0x909D RequestUserEquip [u8]        -> 0x9263 [u8] / 0x9264 [u32 reason]
//	0x9223 NotifyUserEquipList          list of Game::UserEquip
//	0x9224 NotifyUserEquipInfo          one Game::UserEquip
//	0x921F NotifyTeamEquipList          list of Game::TeamEquip
//
// Game::UserEquip is 77 bytes, read by FUN_100CD420. Its constructor installs
// the nested types by name, so the blocks are not a guess:
//
//	[u8 gameUserIndex][Game::Weapon 5 x u32][Game::Custom 6 x u32]
//	[Game::Perk 3 x u32][5 x u32]
//
// Game::TeamEquip is the same shape without weapons and customs:
//
//	[u8 gameUserIndex][Game::Perk 3 x u32][5 x u32]
//
// The trailing 5 x u32 is the player's look (ZNetwork sub_100A63A0 stores it
// in the host's per-player table). The first (+924) is the character item:
// SetCustomLoadout_UJ in GameServer.dll turns it into the player model, and a
// zero there gives the default MP_M_TF_01 / MP_M_ATC_02 skin. The other four
// are the worn gear, which GameServer sub_1015A500 puts on the model, each
// falling back to its GEAR_*_de part when 0:
//
//	look[1] +948 helmet  (GameItem gear MiddleGroup 1, wear slot 0x1F)
//	look[2] +952 goggle  (MiddleGroup 2, slot 0x20)
//	look[3] +956 mask    (MiddleGroup 3, slot 0x21)
//	look[4] +960 face    (MiddleGroup 4, slot 0x22)
//
// The gear is what is attached to the character worn for the team.
const (
	rmiRequestUserEquip    uint16 = 0x909D
	rmiAnswerUserEquipOK   uint16 = 0x9263
	rmiAnswerUserEquipFail uint16 = 0x9264
	rmiNotifyUserEquipList uint16 = 0x9223
	rmiNotifyUserEquipInfo uint16 = 0x9224
	rmiNotifyTeamEquipList uint16 = 0x921F
)

type gameUserEquip struct {
	UserIndex uint8
	Weapon    [5]uint32
	Custom    [6]uint32
	Perk      [3]uint32
	Look      [5]uint32 // [0] character item, [1..4] helmet, goggle, mask, face
}

func (e gameUserEquip) row() []byte {
	body := []byte{e.UserIndex}
	for _, block := range [][]uint32{e.Weapon[:], e.Custom[:], e.Perk[:], e.Look[:]} {
		for _, value := range block {
			body = appendUint32(body, value)
		}
	}
	return body
}

// buildUserEquip builds a player's match equipment; team is the room team
// (1 or 2), which picks the faction's character.
func buildUserEquip(index uint8, player models.Player, team uint8, items *catalog.Catalog) gameUserEquip {
	equip := gameUserEquip{UserIndex: index}

	indexBySerial := make(map[uint16]uint32, len(player.Inventory))
	for _, item := range player.Inventory {
		indexBySerial[item.Serial] = item.ItemIndex
	}
	equip.Look[0] = characterForTeam(player, team, indexBySerial)
	if character := player.CharacterSerialForTeam(team); character != 0 {
		for _, mounted := range player.Attachments {
			if mounted.ParentSerial == character && mounted.Slot >= models.SlotWearFirst && mounted.Slot <= models.SlotWearLast {
				equip.Look[1+mounted.Slot-models.SlotWearFirst] = indexBySerial[mounted.ChildSerial]
			}
		}
	}

	var primarySerial uint16
	for _, equipped := range player.Loadout {
		if equipped.Slot >= models.SlotWeaponFirst && equipped.Slot <= models.SlotWeaponLast {
			equip.Weapon[equipped.Slot-models.SlotWeaponFirst] = indexBySerial[equipped.Serial]
		}
		if equipped.Slot == models.SlotWeaponFirst {
			primarySerial = equipped.Serial
		}
	}
	now := time.Now().UTC()
	for _, mounted := range player.Attachments {
		switch {
		case models.IsCustomSlot(mounted.Slot):
			// The native host's SetCustomLoadout_UJ resolves this six-part
			// block against Weapon[0], including its default scope (ModName).
			// Each hangar attachment belongs to a specific inventory serial.
			if equip.Weapon[0] == 0 || mounted.ParentSerial != primarySerial || mounted.Off {
				continue
			}
			part, owned := player.Item(mounted.ChildSerial)
			if !owned || part.ItemType != mounted.Slot || part.IsExpired(now) ||
				(items != nil && !items.Accepts(equip.Weapon[0], part.ItemIndex)) {
				continue
			}
			equip.Custom[mounted.Slot-models.SlotCustomPartFirst] = part.ItemIndex
		case mounted.Slot >= models.SlotPerkFirst && mounted.Slot <= models.SlotPerkLast:
			equip.Perk[mounted.Slot-models.SlotPerkFirst] = indexBySerial[mounted.ChildSerial]
		}
	}
	return equip
}

// characterForTeam is the character item a player wears on a team.
// GameServer.dll treats engine team 0 (room team 1) as T.F. and engine team 1
// (room team 2) as A.T.C., so it picks that faction's hero slot; with that
// slot empty it falls back to the other faction's hero so the player still
// gets the skin they equipped.
func characterForTeam(player models.Player, team uint8, indexBySerial map[uint16]uint32) uint32 {
	slots := []uint8{models.SlotCharacterTF, models.SlotCharacterATC}
	if team == 2 {
		slots[0], slots[1] = slots[1], slots[0]
	}
	for _, slot := range slots {
		for _, equipped := range player.Loadout {
			if equipped.Slot == slot {
				if index := indexBySerial[equipped.Serial]; index != 0 {
					return index
				}
			}
		}
	}
	return 0
}

func (l *Lobby) userEquip(session *Session, msg Message) error {
	room := sessionRoom(session)
	if room == nil {
		return session.SendPlain(Message{ID: rmiAnswerUserEquipFail, Body: appendUint32(nil, reasonNotInGame)})
	}
	if len(msg.Body) < 1 {
		l.logger.Info(fmt.Sprintf("lobby: malformed user equip body=%x", msg.Body))
		return session.SendPlain(Message{ID: rmiAnswerUserEquipFail, Body: appendUint32(nil, reasonBadState)})
	}

	asked := msg.Body[0]
	users := room.Members()
	if asked == 0 || int(asked) > len(users) {
		l.logger.Info(fmt.Sprintf("lobby: room %d has no player in match seat %d", room.Number, asked))
		return session.SendPlain(Message{ID: rmiAnswerUserEquipFail, Body: appendUint32(nil, reasonUserNotInPlay)})
	}
	seat := users[asked-1]

	ctx, cancel := context5s()
	defer cancel()
	accounts, err := l.players.FindMany(ctx, []string{seat.SteamID})
	if err != nil {
		l.logger.Error(fmt.Sprintf("lobby: load equipment of %s: %v", seat.Name, err))
		return failWith(session, rmiAnswerUserEquipFail, err)
	}

	equip := l.gunGameEquip(room, seat.ID, l.pvpSafe(room, buildUserEquip(asked, accounts[seat.SteamID], seat.Team, l.catalog)), sessionIsDedi(session))
	equip = l.ghostEquip(room, equip, sessionIsDedi(session))
	l.logger.Info(fmt.Sprintf("lobby: room %d sending %s's set weapons=%v perks=%v character=%d",
		room.Number, seat.Name, equip.Weapon, equip.Perk, equip.Look[0]))
	if err := session.SendPlain(Message{ID: rmiAnswerUserEquipOK, Body: []byte{asked}}); err != nil {
		return err
	}
	return session.SendPlain(Message{ID: rmiNotifyUserEquipInfo, Body: equip.row()})
}

// Changing weapons mid-match. Pressing the loadout key in game sends the whole
// new set at once, and until this was handled the server kept serving the hangar
// loadout while the player carried something else.
//
//	0x909A RequestChangeWeapon [u8][u16 x5] -> 0x925B [u8] / 0x925C [u32 reason]
//	0x925D NotifyUserWeaponInfo [u8][Game::Weapon][Game::Custom]
const (
	rmiRequestChangeWeapon    uint16 = 0x909A
	rmiAnswerChangeWeaponOK   uint16 = 0x925B
	rmiAnswerChangeWeaponFail uint16 = 0x925C
	rmiNotifyUserWeaponInfo   uint16 = 0x925D

	changeWeaponSlots = 5
	changeWeaponBytes = 1 + changeWeaponSlots*2
)

func (l *Lobby) changeWeapon(session *Session, msg Message) error {
	if len(msg.Body) < changeWeaponBytes {
		l.logger.Info(fmt.Sprintf("lobby: malformed weapon change body=%x", msg.Body))
		return session.SendPlain(Message{ID: rmiAnswerChangeWeaponFail, Body: appendUint32(nil, reasonBadState)})
	}
	room := sessionRoom(session)
	if room == nil || !room.InMatch() || !l.matches.has(room.Number, session) {
		return session.SendPlain(Message{ID: rmiAnswerChangeWeaponFail, Body: appendUint32(nil, reasonNotInGame)})
	}
	seat := sessionWireSeat(session)
	target := session
	if sessionIsDedi(session) {
		// LokiServer forwards a weapon selection made on the game connection.
		// Its ProudNet session has a room but no player account of its own.
		seat = msg.Body[0]
		if room.Dedicated {
			target = l.weaponPlayerAtSeat(room, seat)
		} else {
			target = nil
		}
	}
	if target == nil || seat == 0 {
		return session.SendPlain(Message{ID: rmiAnswerChangeWeaponFail, Body: appendUint32(nil, reasonUserNotInPlay)})
	}
	if room.GunGame() {
		// The ladder decides the weapons: accept the request, change nothing,
		// and put the ladder weapon back in everyone's copy.
		if err := session.SendPlain(Message{ID: rmiAnswerChangeWeaponOK, Body: []byte{msg.Body[0]}}); err != nil {
			return err
		}
		l.gunGamePush(room, sessionRoomUser(target), 0)
		return nil
	}
	player, ok := resolvePlayer(target)
	if !ok || player.SteamID == "" {
		return session.SendPlain(Message{ID: rmiAnswerChangeWeaponFail, Body: appendUint32(nil, reasonUserNotInPlay)})
	}

	serials := make([]uint16, changeWeaponSlots)
	for slot := range serials {
		serials[slot] = binary.LittleEndian.Uint16(msg.Body[1+slot*2:])
	}

	ctx, cancel := context5s()
	defer cancel()
	updated, err := l.players.ChangeWeapons(ctx, player.SteamID, serials)
	if err != nil {
		l.logger.Info(fmt.Sprintf("lobby: %s cannot carry %v: %v", player.Name, serials, err))
		return failWith(session, rmiAnswerChangeWeaponFail, err)
	}
	updatePlayer(target, updated)

	l.logger.Info(fmt.Sprintf("lobby: %s changed weapons to %v (body=%x)", player.Name, serials, msg.Body))
	if err := session.SendPlain(Message{ID: rmiAnswerChangeWeaponOK, Body: []byte{msg.Body[0]}}); err != nil {
		return err
	}
	equip := l.pvpSafe(room, buildUserEquip(seat, updated, 0, l.catalog))
	l.tellMatch(room, Message{ID: rmiNotifyUserWeaponInfo, Body: equip.row()[:1+(5+6)*4]})
	return nil
}

func (l *Lobby) weaponPlayerAtSeat(room *Room, seat uint8) *Session {
	if seat == 0 {
		return nil
	}
	var target *Session
	for _, member := range l.matches.in(room.Number) {
		if sessionRoom(member) != room || sessionIsDedi(member) || sessionWireSeat(member) != seat {
			continue
		}
		if _, present := room.Member(sessionRoomUser(member)); !present {
			continue
		}
		if target != nil {
			return nil // two snapshots claim this seat
		}
		target = member
	}
	return target
}

// pvpSafe drops items marked OnlyPvE in GameItem.csv from a loadout headed
// for a PvP match, so PvE-only gear never reaches a PvP game. Run Away
// (Fire Storm) keeps it: the map table lists it as a normal mode, but it is
// the whole team against AI, and the Laser FL-3 went missing there (owner,
// 2026-11-28: "the laser gun simply doesn't appear in the weapon list").
func (l *Lobby) pvpSafe(room *Room, equip gameUserEquip) gameUserEquip {
	if l.catalog == nil || room == nil || l.isPvE(room) || l.mapMode(room) == mapModeRunaway {
		return equip
	}
	for _, block := range [][]uint32{equip.Weapon[:], equip.Custom[:], equip.Perk[:]} {
		for i, index := range block {
			if def, ok := l.catalog.Items[index]; ok && def.OnlyPvE {
				block[i] = 0
			}
		}
	}
	if equip.Weapon[0] == 0 {
		equip.Custom = [6]uint32{}
	}
	return equip
}
