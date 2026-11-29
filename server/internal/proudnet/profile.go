package proudnet

import (
	"context"
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"strconv"
	"time"

	"go-service-template/internal/models"
)

const (
	rmiRequestLogin    uint16 = 0x7595
	rmiAnswerLogin     uint16 = 0x75C7
	rmiNotifyCharacter uint16 = 0x75CD
	rmiNotifyRecord    uint16 = 0x75CE

	rmiItemRequestLogin  uint16 = 0x76C1
	rmiItemAnswerLogin   uint16 = 0x76F3
	rmiSendPoint         uint16 = 0x762F
	rmiSendCash          uint16 = 0x7693
	rmiSendItemList      uint16 = 0x76F7
	rmiSendEquipSlotList uint16 = 0x76FF

	rmiMapQuestRequestLogin uint16 = 0x78B5
	rmiMapQuestAnswerLogin  uint16 = 0x78E7
	rmiSendMapQuestList     uint16 = 0x78E9

	mapQuestPvPMap uint16 = 204 // TDM_PentHouse
	mapQuestPvEMap uint16 = 704 // PVE_Act01Ms02_E

	steamAccountBase uint64 = 76561197960265728
)

// TODO remove this later and make something more robust for characterID
func characterID(steamID string) uint64 {
	if id, err := strconv.ParseUint(steamID, 10, 64); err == nil && id > steamAccountBase {
		return id - steamAccountBase
	}
	sum := fnv.New64a()
	sum.Write([]byte(steamID))
	return sum.Sum64()
}

func (h *Handlers) login(session *Session, _ Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("login without an authenticated account")
	}
	pushes := []followUp{
		{rmiNotifyCharacter, notifyCharacter(player)},
		{rmiNotifyRecord, notifyRecord(player)},
		{rmiNotifyUserSilence, []byte{boolByte(player.Silenced)}},
		{rmiNotifyUserGrade, []byte{h.grade(player)}},
		{rmiNotifyUserAdult, []byte{1}},
	}
	pushes = append(pushes, h.clanPushes(player)...)
	clanPresence(session, rmiClanNotifyLogIn)
	// Before the answer: the client's LOGIN_DATA callback (GameClient
	// sub_10341230), run on AnswerLogin, copies the two NEW badge bytes into
	// the menu.
	if err := session.SendPlain(Message{ID: rmiNotifyOption, Body: optionRow(player)}); err != nil {
		return err
	}
	return h.sendResponse(session, response{answer: rmiAnswerLogin, followUps: pushes})
}

func (h *Handlers) clanPushes(player models.Player) []followUp {
	clan, ok := h.playerClan(player)
	if !ok {
		return h.pendingClanPushes(player)
	}
	pushes := []followUp{
		{rmiSendClanInfo, appendClanInfo(nil, clan)},
		{rmiSendMemberList, clanMemberList(h.clanRoster(clan))},
		{rmiNotifyMemberCount, makeClanMemberCounts(clan).row()},
		{rmiNotifyUserClanInfo, notifyUserClanInfoRow(uint16(characterID(player.SteamID)), clan)},
	}
	if requests, ok := h.clanRequests(clan, player.SteamID); ok {
		pushes = append(pushes, followUp{rmiSendRequestList, requests})
	}
	return pushes
}

func (h *Handlers) pendingClanPushes(player models.Player) []followUp {
	if h.clans == nil {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	clan, found, err := h.clans.PendingApplication(ctx, player.SteamID)
	if err != nil {
		h.logger.Error(fmt.Sprintf("clan: load pending application of %s: %v", player.Name, err))
		return nil
	}
	if !found {
		return nil
	}
	return []followUp{{rmiSendRequestClanInfo, appendRequestClanInfo(nil, clan, player.SteamID)}}
}

func (h *Handlers) clanRequests(clan models.Clan, steamID string) ([]byte, bool) {
	reviewer := false
	for _, member := range clan.Members {
		if member.SteamID == steamID && models.CanReviewClanApplications(member.Rank) {
			reviewer = true
			break
		}
	}
	if !reviewer || len(clan.Applicants) == 0 {
		return nil, false
	}

	steamIDs := make([]string, 0, len(clan.Applicants))
	for _, applicant := range clan.Applicants {
		steamIDs = append(steamIDs, applicant.SteamID)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	accounts, err := h.players.FindMany(ctx, steamIDs)
	if err != nil {
		h.logger.Error(fmt.Sprintf("clan: load applicants of %q: %v", clan.Name, err))
		accounts = nil
	}
	return clanRequestList(clan.Applicants, accounts), true
}

// clanRoster lists the members with where each one is right now.
func (h *Handlers) clanRoster(clan models.Clan) []clanMemberWire {
	steamIDs := make([]string, 0, len(clan.Members))
	for _, member := range clan.Members {
		steamIDs = append(steamIDs, member.SteamID)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	accounts, err := h.players.FindMany(ctx, steamIDs)
	if err != nil {
		h.logger.Error(fmt.Sprintf("clan: load roster of %q: %v", clan.Name, err))
		accounts = nil
	}

	rows := make([]clanMemberWire, 0, len(clan.Members))
	for _, member := range clan.Members {
		presence := memberPresence(h.sessions, member.SteamID)
		rows = append(rows, makeClanMemberWire(member, accounts[member.SteamID], presence))
	}
	return rows
}

func (h *Handlers) playerClan(player models.Player) (models.Clan, bool) {
	if player.ClanName == "" || h.clans == nil {
		return models.Clan{}, false
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	clan, found, err := h.clans.Find(ctx, player.ClanName)
	if err != nil {
		h.logger.Error(fmt.Sprintf("clan: load %q during login: %v", player.ClanName, err))
		return models.Clan{}, false
	}
	if !found {
		h.logger.Info(fmt.Sprintf("clan: player %s references missing clan %q", player.Name, player.ClanName))
		return models.Clan{}, false
	}
	return clan, true
}

func (h *Handlers) itemLogin(session *Session, _ Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("item login without an authenticated account")
	}
	err := h.sendResponse(session, response{
		answer: rmiItemAnswerLogin,
		followUps: []followUp{
			{rmiSendPoint, uint64LE(player.Point)},
			{rmiSendCash, uint64LE(player.Cash)},
			{0x76F5, empty}, // SendItemInfoList
			{0x76F6, empty}, // SendDefaultItemList
			{rmiSendItemList, itemList(player.Inventory, h.players.ItemFunctionType)},
			{0x76F9, empty}, // SendDeleteList
			{rmiSendSlotList, slotList(player)},
			{0x76FD, empty}, // SendItemValueList
			{rmiSendEquipSlotList, equipSlotList(player)},
			{rmiSendEquipList, customEquipList(player)},
		},
	})
	if err != nil {
		return err
	}
	h.logger.Info(fmt.Sprintf("login: sent hangar point=%d cash=%d items=%d", player.Point, player.Cash, len(player.Inventory)))
	return nil
}

func (h *Handlers) mapQuestLogin(session *Session, _ Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("map quest login without an authenticated account")
	}
	return h.sendResponse(session, response{
		answer:    rmiMapQuestAnswerLogin,
		followUps: []followUp{{rmiSendMapQuestList, mapQuestList(player)}},
	})
}

// mapQuestList is SendMapQuestList (and SendSearchUserMapList): one row per
// map played, from which the profile builds its per-map and per-mode
// win/draw/lose tables. Results from before per-map records were kept (the
// PvP and PvE totals minus what the map records hold) are added to the two
// legacy rows, TDM_PentHouse for PvP and Act01Ms02 for PvE.
func mapQuestList(p models.Player) []byte {
	var order []uint16
	rows := map[uint16]*mapQuestRow{}
	row := func(mapIndex uint16) *mapQuestRow {
		if r, ok := rows[mapIndex]; ok {
			return r
		}
		order = append(order, mapIndex)
		rows[mapIndex] = &mapQuestRow{}
		return rows[mapIndex]
	}

	var pvp models.PvPRecord
	var pve models.PvERecord
	for _, m := range p.Records.Maps {
		r := row(uint16(m.Map))
		r.Kill += m.Kill
		r.Death += m.Death
		if m.PvE {
			// outcome0 is cleared runs, outcome1 the other runs.
			r.Outcome0 += m.Win
			r.Outcome1 += m.Lose
			pve.Complete += m.Win
			pve.Games += m.Win + m.Lose
			pve.NpcKill += m.Kill
			pve.Death += m.Death
			continue
		}
		// outcome0/1/2 are win/draw/lose; the window derives games from the sum.
		r.Outcome0 += m.Win
		r.Outcome1 += m.Draw
		r.Outcome2 += m.Lose
		r.Headshot += m.Headshot
		pvp.Headshot += m.Headshot
		pvp.Win += m.Win
		pvp.Draw += m.Draw
		pvp.Lose += m.Lose
		pvp.Kill += m.Kill
		pvp.Death += m.Death
	}

	total := p.Records.PvP
	if win, draw, lose := sub32(total.Win, pvp.Win), sub32(total.Draw, pvp.Draw), sub32(total.Lose, pvp.Lose); win+draw+lose > 0 || len(p.Records.Maps) == 0 {
		r := row(mapQuestPvPMap)
		r.Outcome0 += win
		r.Outcome1 += draw
		r.Outcome2 += lose
		r.Kill += sub32(total.Kill, pvp.Kill)
		r.Death += sub32(total.Death, pvp.Death)
	}
	if r, ok := rows[mapQuestPvPMap]; ok {
		r.Headshot += sub32(total.Headshot, pvp.Headshot)
	}

	pveTotal := p.Records.PvE
	if games := sub32(pveTotal.Games, pve.Games); games > 0 || len(p.Records.Maps) == 0 {
		r := row(mapQuestPvEMap)
		complete := sub32(pveTotal.Complete, pve.Complete)
		r.Outcome0 += complete
		r.Outcome1 += sub32(games, complete)
		r.Kill += sub32(pveTotal.NpcKill, pve.NpcKill)
		r.Death += sub32(pveTotal.Death, pve.Death)
	}

	body := EncodeVarInt(len(order))
	for _, mapIndex := range order {
		body = appendMapQuestRow(body, mapIndex, *rows[mapIndex])
	}
	return body
}

// rmiNotifyMapQuestInfo (0x78EA) is one SendMapQuestList row: sent after a
// match so the profile's map and mode tables update without a relog.
const rmiNotifyMapQuestInfo uint16 = 0x78EA

// mapQuestInfo is the player's mapQuestList row for mapIndex.
func mapQuestInfo(p models.Player, mapIndex uint16) ([]byte, bool) {
	body := mapQuestList(p)
	n, off, err := DecodeVarInt(body, 0)
	if err != nil {
		return nil, false
	}
	const rowLen = 2 + 11*4
	for i := 0; i < n; i++ {
		row := body[off+i*rowLen : off+(i+1)*rowLen]
		if binary.LittleEndian.Uint16(row) == mapIndex {
			return append([]byte(nil), row...), true
		}
	}
	return nil, false
}

func sub32(total, part uint32) uint32 {
	if total > part {
		return total - part
	}
	return 0
}

type mapQuestRow struct {
	Outcome0 uint32
	Outcome1 uint32
	Outcome2 uint32
	Kill     uint32
	Headshot uint32
	Death    uint32
}

func appendMapQuestRow(dst []byte, mapIndex uint16, row mapQuestRow) []byte {
	dst = appendUint16(dst, mapIndex)
	for _, value := range []uint32{
		row.Outcome0, row.Outcome1, row.Outcome2,
		row.Kill, row.Headshot, 0, row.Death,
		0, 0, 0, 0,
	} {
		dst = appendUint32(dst, value)
	}
	return dst
}

// characterRank is the player's position by total exp (1 = most). Set by
// NewProgression; 0 (unknown) until then.
var characterRank = func(models.Player) (uint32, int32) { return 0, 0 }

// notifyCharacter builds NotifyCharacter (0x75CD): identity, progression and
// the aggregate PvP/PvE/Hit records.
//
//	str name | u64 exp | u8 level | Rank{u32 position, i32 change} | PvP | PvE | Hit | u32
//
// The u64 is the total exp: GameClient copies it to the field SetMyInfo_Sh
// shows as "[exp / max]" (ZNetwork sub_1001D570 writes it at +0x48, the u8 at
// +0x40). Rank's second value only picks the up / down / same arrow from its
// sign.
func notifyCharacter(p models.Player) []byte {
	body := WriteProudString(nil, p.Name)
	body = appendUint64(body, p.Exp)
	body = append(body, levelByte(p))
	rank, change := characterRank(p)
	body = appendUint32(body, rank)
	body = appendUint32(body, uint32(change)) // sign picks the arrow
	body = appendPvP(body, p.Records.PvP)
	body = appendPvE(body, p.Records.PvE)
	body = appendHit(body, p.Records.Hit)
	return appendUint32(body, 0) // record tail
}

// notifyRecord builds NotifyRecord (0x75CE): the aggregates the BASIC tab
// reads. Its u64 is the total exp, as in NotifyCharacter.
func notifyRecord(p models.Player) []byte {
	body := appendUint64(nil, p.Exp)
	body = append(body, levelByte(p))
	body = appendPvP(body, p.Records.PvP)
	body = appendPvE(body, p.Records.PvE)
	return appendUint32(body, 0) // record tail
}

func appendItem(dst []byte, item models.InventoryItem, functionCode byte) []byte {
	dst = appendUint16(dst, item.Serial)
	dst = appendUint32(dst, item.ItemIndex)
	dst = appendUint32(dst, item.WireValue(time.Now().UTC()))
	return append(dst, item.State, item.InstanceAux, item.ItemType, functionCode)
}

// itemList builds SendItemList (0x76F7): every owned item instance.
func itemList(items []models.InventoryItem, functionOf func(uint32) byte) []byte {
	body := EncodeVarInt(len(items))
	for _, item := range items {
		body = appendItem(body, item, functionOf(item.ItemIndex))
	}
	return body
}

func slotList(p models.Player) []byte {
	indexBySerial := make(map[uint16]uint32, len(p.Inventory))
	for _, item := range p.Inventory {
		indexBySerial[item.Serial] = item.ItemIndex
	}
	mounts := make([]models.AttachedItem, 0, len(p.Attachments))
	for _, mounted := range p.Attachments {
		if !models.IsCustomSlot(mounted.Slot) {
			mounts = append(mounts, mounted)
		}
	}
	body := EncodeVarInt(len(mounts))
	for _, mounted := range mounts {
		body = append(body, slotRow(mounted, indexBySerial[mounted.ChildSerial], slotActive)...)
	}
	return body
}

func customEquipList(p models.Player) []byte {
	mounts := make([]models.AttachedItem, 0, len(p.Attachments))
	for _, mounted := range p.Attachments {
		if models.IsCustomSlot(mounted.Slot) {
			mounts = append(mounts, mounted)
		}
	}
	body := EncodeVarInt(len(mounts))
	for _, mounted := range mounts {
		active := slotActive
		if mounted.Off {
			active = slotInactive // owned, with its weapon, not on it
		}
		body = append(body, customEquipRow(mounted, active)...)
	}
	return body
}

func equipSlotList(p models.Player) []byte {
	indexBySerial := make(map[uint16]uint32, len(p.Inventory))
	for _, item := range p.Inventory {
		indexBySerial[item.Serial] = item.ItemIndex
	}
	body := EncodeVarInt(len(p.Loadout))
	for _, equipped := range p.Loadout {
		body = appendUint16(body, equipped.Serial)
		body = appendUint32(body, indexBySerial[equipped.Serial])
		body = append(body, equipped.Slot)
	}
	return body
}

func appendPvP(dst []byte, r models.PvPRecord) []byte {
	games := r.Games
	if games == 0 && r.Win+r.Lose > 0 {
		games = r.Win + r.Lose
	}
	for _, value := range []uint32{games, r.Win, r.Lose, r.Kill, r.Death, r.Headshot} {
		dst = appendUint32(dst, value)
	}
	return dst
}

func appendPvE(dst []byte, r models.PvERecord) []byte {
	for _, value := range []uint32{r.Complete, r.Games, r.NpcKill, r.Death} {
		dst = appendUint32(dst, value)
	}
	return dst
}

func appendHit(dst []byte, r models.HitRecord) []byte {
	for _, value := range []uint32{r.Head, r.Arms, r.Body, r.Legs, r.Miss} {
		dst = appendUint32(dst, value)
	}
	return dst
}

func levelByte(p models.Player) byte {
	if p.Level == 0 {
		return 1
	}
	if p.Level > 0xFF {
		return 0xFF
	}
	return byte(p.Level)
}

// NotifyUserGrade 0x75D6 [u8] sets the account grade the client keeps
// (ZNetwork sub_1001DAF0, user +56; anything but 2..5 is stored as 1). The
// menus read it as Enum.UserGrade: 1 normal, 2 observer (spectator view in a
// match), 3 host, 4 manager (the lobby shows a "GM" badge in place of the
// class/level icon), 5 developer. GMs get manager, everyone else normal.
const (
	rmiNotifyUserGrade uint16 = 0x75D6
	userGradeNormal    uint8  = 1
	userGradeManager   uint8  = 4
)

func (h *Handlers) grade(player models.Player) uint8 {
	if h.gradeOf != nil {
		return h.gradeOf(player)
	}
	return userGradeNormal
}

// NotifyOption 0x75D0 [u8][u8][u8] (ZNetwork sub_1001D790 -> user
// +9627..9629):
//
//	[0] Menu.GetNotPlayGuide: 1 runs the lobby guide on the first lobby
//	    entry; starting it calls Menu.SetNotPlayGuide(false), which sends
//	    RequestGuideClear, so the guide shows once per account.
//	[1] [2] the forge and perk NEW badges (Menu.SetNewValue 0 / 1).
const rmiNotifyOption uint16 = 0x75D0

// NotifyUserAdult 0x75D8 [u8] (ZNetwork sub_1001DB80 -> user +457, which
// GameClient hands the menu as SetMyInfo_Sh's bAdult). The game options list
// (Common.Option.EnvironmentOptionPanel.RefreshEnvironmentList) starts at its
// second entry for an account that is not adult, but a click still changes
// the option at the row's position (EnvironmentList.ChangeValue): every row
// then changes the option above it, so the Gore row never changed gore and
// the last option could not be changed at all. Nobody was ever sent the
// flag. Every account is adult here.
const rmiNotifyUserAdult uint16 = 0x75D8

func optionRow(player models.Player) []byte {
	return []byte{boolByte(!player.Progress.GuideCleared), player.Progress.NewCraft, player.Progress.NewPerk}
}
