package proudnet

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"go-service-template/internal/models"
	"go-service-template/internal/services"
	"go-service-template/pkg/logger"
)

const (
	rmiRequestEquipItem uint16 = 0x985C
	rmiSendEquipSlot    uint16 = 0x7700
	rmiAnswerEquipItem  uint16 = 0x98C3

	rmiRequestBuyItem    uint16 = 0x985B
	rmiAnswerBuyItem     uint16 = 0x98C1
	rmiAnswerBuyItemFail uint16 = 0x98C2
	rmiSendItem          uint16 = 0x76F8
	rmiSendItemValue     uint16 = 0x76FE
	rmiSendDeleteItem    uint16 = 0x76FA

	rmiRequestRecipeItem    uint16 = 0x99EC
	rmiAnswerRecipeItem     uint16 = 0x9A53
	rmiAnswerRecipeItemFail uint16 = 0x9A54

	rmiRequestBuyCustomItem    uint16 = 0x9860
	rmiAnswerBuyCustomItem     uint16 = 0x98CB
	rmiAnswerBuyCustomItemFail uint16 = 0x98CC

	rmiRequestEquipCustomItem uint16 = 0x9861
	rmiAnswerEquipCustomItem  uint16 = 0x98CD
	rmiAnswerEquipCustomFail  uint16 = 0x98CE

	rmiRequestBreakCustomItem uint16 = 0x9862
	rmiAnswerBreakCustomItem  uint16 = 0x98CF
	rmiAnswerBreakCustomFail  uint16 = 0x98D0

	rmiRequestEquipGearItem uint16 = 0x9863
	rmiAnswerEquipGearItem  uint16 = 0x98D1
	rmiAnswerEquipGearFail  uint16 = 0x98D2

	rmiRequestBreakGearItem uint16 = 0x9864
	rmiAnswerBreakGearItem  uint16 = 0x98D3
	rmiAnswerBreakGearFail  uint16 = 0x98D4

	rmiRequestEquipPerkItem uint16 = 0x9AB4 // mount a perk (itemType 0x51-0x53) on a character
	rmiAnswerEquipPerkItem  uint16 = 0x9B1B
	rmiAnswerEquipPerkFail  uint16 = 0x9B1C
	rmiRequestBreakPerkItem uint16 = 0x9AB5
	rmiAnswerBreakPerkItem  uint16 = 0x9B1D
	rmiAnswerBreakPerkFail  uint16 = 0x9B1E
	rmiRequestIncPerkSlot   uint16 = 0x9AB6
	rmiAnswerIncPerkSlot    uint16 = 0x9B1F

	// Three different mount structures, with confusingly similar names:
	//   Item::Slot      (0x76FB/0x76FC) gear + perks   — 10 bytes
	//   Item::EquipSlot (0x76FF/0x7700) weapon loadout — 7 bytes
	//   Item::Equip     (0x7701/0x7702) weapon custom parts — 6 bytes
	rmiSendSlotList  uint16 = 0x76FB
	rmiSendSlot      uint16 = 0x76FC
	rmiSendEquipList uint16 = 0x7701
	rmiSendEquip     uint16 = 0x7702

	kindGear   = "gear"
	kindCustom = "custom"
	kindPerk   = "perk"

	// The trailing byte of a slot row: whether the mounted item is in use.
	slotInactive byte = 0
	slotActive   byte = 1
)

type Items struct {
	players *services.PlayerService
	logger  logger.Interface
}

func NewItems(players *services.PlayerService, logger logger.Interface) *Items {
	return &Items{players: players, logger: logger}
}

func (i *Items) Register(server *Server) {
	server.Handle(rmiRequestEquipItem, i.equip)
	server.Handle(rmiRequestBuyItem, i.buy)
	server.Handle(rmiRequestRecipeItem, i.craft)
	server.Handle(rmiRequestBuyCustomItem, i.buyCustom)
	server.Handle(rmiRequestEquipCustomItem, i.equipCustom)
	server.Handle(rmiRequestBreakCustomItem, i.breakCustom)
	server.Handle(rmiRequestEquipGearItem, i.gearEquip)
	server.Handle(rmiRequestBreakGearItem, i.gearBreak)
	server.Handle(rmiRequestEquipPerkItem, i.perkEquip)
	server.Handle(rmiRequestBreakPerkItem, i.perkBreak)
	server.Handle(rmiRequestIncPerkSlot, i.perkIncreaseSlot)
}

// perkEquip mounts a psionic on a character:
//
//	0x9AB4 RequestEquipPerkItem [u16 character serial][u8 slot 0x51-0x53][u16 psionic serial]
//	0x9B1B AnswerEquipPerkItem  the same three fields
func (i *Items) perkEquip(session *Session, msg Message) error {
	i.logger.Info(fmt.Sprintf("perk: RequestEquipPerkItem body=%x len=%d", msg.Body, len(msg.Body)))
	player, ok := resolvePlayer(session)
	if !ok || len(msg.Body) < 5 {
		return session.SendPlain(Message{ID: rmiAnswerEquipPerkFail, Body: appendUint32(nil, reasonBadState)})
	}
	character := binary.LittleEndian.Uint16(msg.Body[:2])
	slot := msg.Body[2]
	perkSerial := binary.LittleEndian.Uint16(msg.Body[3:5])

	ctx, cancel := context5s()
	defer cancel()
	updated, perk, err := i.players.AttachPerk(ctx, player.SteamID, character, slot, perkSerial)
	if err != nil {
		i.logger.Info(fmt.Sprintf("perk: equip %d on character %d slot 0x%02x rejected: %v", perkSerial, character, slot, err))
		return failWith(session, rmiAnswerEquipPerkFail, err)
	}
	updatePlayer(session, updated)
	mounted := models.AttachedItem{ParentSerial: character, ChildSerial: perkSerial, Slot: slot}
	if err := session.SendPlain(Message{ID: rmiSendSlot, Body: slotRow(mounted, perk.ItemIndex, slotActive)}); err != nil {
		return err
	}
	i.logger.Info(fmt.Sprintf("perk: %s mounted %d (item %d) on character %d slot 0x%02x", player.Name, perkSerial, perk.ItemIndex, character, slot))
	return session.SendPlain(Message{ID: rmiAnswerEquipPerkItem, Body: msg.Body[:5]})
}

// perkBreak empties a psionic slot:
//
//	0x9AB5 RequestBreakPerkItem [u16 character serial][u8 slot]
//	0x9B1D AnswerBreakPerkItem  the same two fields
func (i *Items) perkBreak(session *Session, msg Message) error {
	i.logger.Info(fmt.Sprintf("perk: RequestBreakPerkItem body=%x len=%d", msg.Body, len(msg.Body)))
	player, ok := resolvePlayer(session)
	if !ok || len(msg.Body) < 3 {
		return session.SendPlain(Message{ID: rmiAnswerBreakPerkFail, Body: appendUint32(nil, reasonBadState)})
	}
	character := binary.LittleEndian.Uint16(msg.Body[:2])
	slot := msg.Body[2]

	ctx, cancel := context5s()
	defer cancel()
	updated, perk, err := i.players.DetachPerk(ctx, player.SteamID, character, slot)
	if err != nil {
		i.logger.Info(fmt.Sprintf("perk: clear character %d slot 0x%02x rejected: %v", character, slot, err))
		return failWith(session, rmiAnswerBreakPerkFail, err)
	}
	updatePlayer(session, updated)
	mounted := models.AttachedItem{ParentSerial: character, ChildSerial: perk.Serial, Slot: slot}
	if err := session.SendPlain(Message{ID: rmiSendSlot, Body: slotRow(mounted, perk.ItemIndex, slotInactive)}); err != nil {
		return err
	}
	return session.SendPlain(Message{ID: rmiAnswerBreakPerkItem, Body: msg.Body[:3]})
}

// TODO: this should cost currency and the unlocked count should persist on the
// account; for now it is acknowledged so the UI can proceed.
func (i *Items) perkIncreaseSlot(session *Session, msg Message) error {
	i.logger.Info(fmt.Sprintf("perk: RequestIncreasePerkSlot body=%x len=%d", msg.Body, len(msg.Body)))
	// AnswerIncreasePerkSlotSuccess is [u16 character][u8 slot], the request
	// echoed (padded when short).
	body := make([]byte, 3)
	copy(body, msg.Body)
	return session.SendPlain(Message{ID: rmiAnswerIncPerkSlot, Body: body})
}

func (i *Items) gearEquip(session *Session, msg Message) error {
	return i.attach(session, msg, kindGear, rmiAnswerEquipGearItem, rmiAnswerEquipGearFail)
}

func (i *Items) gearBreak(session *Session, msg Message) error {
	return i.detach(session, msg, kindGear, rmiAnswerBreakGearItem, rmiAnswerBreakGearFail)
}

// equipCustom is RequestEquipCustomItem: [u16 part serial] and nothing else
// (ZNetwork Send_HANGAR_CUSTOM_EQUIP). The weapon is the one the part belongs
// to. The answer is the same serial.
func (i *Items) equipCustom(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("%s attach before authentication", kindCustom)
	}
	if len(msg.Body) < 2 {
		i.logger.Info(fmt.Sprintf("%s: attach body too short: %x", kindCustom, msg.Body))
		return session.SendPlain(Message{ID: rmiAnswerEquipCustomFail, Body: appendUint32(nil, reasonBadState)})
	}
	partSerial := binary.LittleEndian.Uint16(msg.Body[:2])

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	updated, part, mounted, displaced, err := i.players.MountPart(ctx, player.SteamID, partSerial)
	if err != nil {
		i.logger.Info(fmt.Sprintf("%s: attach %d rejected: %v", kindCustom, partSerial, err))
		return failWith(session, rmiAnswerEquipCustomFail, err)
	}
	updatePlayer(session, updated)
	for _, other := range displaced {
		if err := session.SendPlain(Message{ID: rmiSendEquip, Body: customEquipRow(other, slotInactive)}); err != nil {
			return err
		}
	}
	for _, record := range mounted {
		if err := session.SendPlain(Message{ID: rmiSendEquip, Body: customEquipRow(record, slotActive)}); err != nil {
			return err
		}
		i.logger.Info(fmt.Sprintf("%s: attached serial=%d item=%d slot=0x%02x to parent=%d",
			kindCustom, partSerial, part.ItemIndex, part.ItemType, record.ParentSerial))
	}
	return session.SendPlain(Message{ID: rmiAnswerEquipCustomItem, Body: msg.Body[:2]})
}

// breakCustom is RequestBreakCustomItem: [u16 part serial] (ZNetwork
// Send_HANGAR_CUSTOM_BREAK). The part comes off but stays with its weapon.
func (i *Items) breakCustom(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("%s detach before authentication", kindCustom)
	}
	if len(msg.Body) < 2 {
		i.logger.Info(fmt.Sprintf("%s: detach body too short: %x", kindCustom, msg.Body))
		return session.SendPlain(Message{ID: rmiAnswerBreakCustomFail, Body: appendUint32(nil, reasonBadState)})
	}
	partSerial := binary.LittleEndian.Uint16(msg.Body[:2])

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	updated, part, records, err := i.players.UnmountPart(ctx, player.SteamID, partSerial)
	if err != nil {
		i.logger.Info(fmt.Sprintf("%s: detach %d rejected: %v", kindCustom, partSerial, err))
		return failWith(session, rmiAnswerBreakCustomFail, err)
	}
	updatePlayer(session, updated)
	for _, record := range records {
		if err := session.SendPlain(Message{ID: rmiSendEquip, Body: customEquipRow(record, slotInactive)}); err != nil {
			return err
		}
		i.logger.Info(fmt.Sprintf("%s: detached serial=%d slot=0x%02x from parent=%d", kindCustom, partSerial, part.ItemType, record.ParentSerial))
	}
	return session.SendPlain(Message{ID: rmiAnswerBreakCustomItem, Body: msg.Body[:2]})
}

func (i *Items) attach(session *Session, msg Message, kind string, okID, failID uint16) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("%s attach before authentication", kind)
	}
	if len(msg.Body) < 4 {
		i.logger.Info(fmt.Sprintf("%s: attach body too short: %x", kind, msg.Body))
		return session.SendPlain(Message{ID: failID, Body: appendUint32(nil, reasonBadState)})
	}
	parentSerial := binary.LittleEndian.Uint16(msg.Body[:2])
	childSerial := binary.LittleEndian.Uint16(msg.Body[2:4])

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	updated, child, err := i.players.Attach(ctx, player.SteamID, parentSerial, childSerial)
	if err != nil {
		i.logger.Info(fmt.Sprintf("%s: attach %d->%d rejected: %v", kind, childSerial, parentSerial, err))
		return failWith(session, failID, err)
	}
	updatePlayer(session, updated)

	if err := i.sendAttachment(session, parentSerial, child, slotActive); err != nil {
		return err
	}
	i.logger.Info(fmt.Sprintf("%s: attached serial=%d item=%d slot=0x%02x to parent=%d",
		kind, childSerial, child.ItemIndex, child.ItemType, parentSerial))
	return session.SendPlain(Message{ID: okID, Body: msg.Body[:4]})
}

func (i *Items) detach(session *Session, msg Message, kind string, okID, failID uint16) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("%s detach before authentication", kind)
	}
	if len(msg.Body) < 4 {
		i.logger.Info(fmt.Sprintf("%s: detach body too short: %x", kind, msg.Body))
		return session.SendPlain(Message{ID: failID, Body: appendUint32(nil, reasonBadState)})
	}
	parentSerial := binary.LittleEndian.Uint16(msg.Body[:2])
	childSerial := binary.LittleEndian.Uint16(msg.Body[2:4])

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	updated, child, err := i.players.Detach(ctx, player.SteamID, parentSerial, childSerial)
	if err != nil {
		i.logger.Info(fmt.Sprintf("%s: detach %d from %d rejected: %v", kind, childSerial, parentSerial, err))
		return failWith(session, failID, err)
	}
	updatePlayer(session, updated)

	if err := i.sendAttachment(session, parentSerial, child, slotInactive); err != nil {
		return err
	}
	i.logger.Info(fmt.Sprintf("%s: detached serial=%d slot=0x%02x from parent=%d", kind, childSerial, child.ItemType, parentSerial))
	return session.SendPlain(Message{ID: okID, Body: msg.Body[:4]})
}

func (i *Items) sendAttachment(session *Session, parentSerial uint16, child models.InventoryItem, active byte) error {
	mounted := models.AttachedItem{ParentSerial: parentSerial, ChildSerial: child.Serial, Slot: child.ItemType}
	if models.IsCustomSlot(child.ItemType) {
		return session.SendPlain(Message{ID: rmiSendEquip, Body: customEquipRow(mounted, active)})
	}
	return session.SendPlain(Message{ID: rmiSendSlot, Body: slotRow(mounted, child.ItemIndex, active)})
}

func customEquipRow(mounted models.AttachedItem, active byte) []byte {
	body := appendUint16(nil, mounted.ChildSerial)
	body = appendUint16(body, mounted.ParentSerial)
	return append(body, mounted.Slot, active)
}

func slotRow(mounted models.AttachedItem, childItemIndex uint32, active byte) []byte {
	body := appendUint16(nil, mounted.ParentSerial)
	body = appendUint16(body, mounted.ChildSerial)
	body = appendUint32(body, childItemIndex)
	return append(body, mounted.Slot, active)
}

func (i *Items) buyCustom(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("buy custom before authentication")
	}
	if len(msg.Body) < 6 {
		return session.SendPlain(Message{ID: rmiAnswerBuyCustomItemFail, Body: appendUint32(nil, reasonBadState)})
	}
	weaponSerial := binary.LittleEndian.Uint16(msg.Body[:2])
	itemIndex := binary.LittleEndian.Uint32(msg.Body[2:6])

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := i.players.BuyCustomPart(ctx, player.SteamID, weaponSerial, itemIndex)
	if err != nil {
		i.logger.Info(fmt.Sprintf("custom: buy rejected part=%d: %v", itemIndex, err))
		return failWith(session, rmiAnswerBuyCustomItemFail, err)
	}
	updatePlayer(session, result.Player)
	i.logger.Info(fmt.Sprintf("custom: bought part=%d serial=%d mounted on weapon=%d slot=0x%02x point=%d cash=%d",
		itemIndex, result.Item.Serial, weaponSerial, result.Item.ItemType, result.Player.Point, result.Player.Cash))

	// The part is mounted by the purchase itself, so the slot goes out with the
	// currency/item deltas — that is what makes it show up on the weapon.
	if err := i.completeDeltas(session, result); err != nil {
		return err
	}
	// A part the new one pushed out of its slot is still the weapon's, off.
	for _, other := range result.Player.Attachments {
		if other.Off && other.ParentSerial == weaponSerial && other.Slot == result.Item.ItemType && other.ChildSerial != result.Item.Serial {
			if err := session.SendPlain(Message{ID: rmiSendEquip, Body: customEquipRow(other, slotInactive)}); err != nil {
				return err
			}
		}
	}
	if err := i.sendAttachment(session, weaponSerial, result.Item, slotActive); err != nil {
		return err
	}
	ack := appendUint16(nil, result.Item.Serial)
	ack = appendUint32(ack, itemIndex)
	return session.SendPlain(Message{ID: rmiAnswerBuyCustomItem, Body: ack})
}

// completePurchase sends the deltas, then the answer: AnswerBuyItemSuccess
// (0x98C1) is [u16 serial][u32 item index bought]. The menu's ItemBuyOk gets
// both; the index picks the "bought" popup and tells the clan mark window
// its Clan Mark Change ticket arrived. Without it the client read garbage,
// the clan mark window never saw the ticket, and the menu could lock up.
func (i *Items) completePurchase(session *Session, result services.BuyResult, answerID uint16, itemIndex uint32) error {
	if err := i.completeDeltas(session, result); err != nil {
		return err
	}
	ack := appendUint16(nil, result.Item.Serial)
	ack = appendUint32(ack, itemIndex)
	return session.SendPlain(Message{ID: answerID, Body: ack})
}

func (i *Items) completeDeltas(session *Session, result services.BuyResult) error {
	switch result.Wallet {
	case models.WalletPoint:
		if err := session.SendPlain(Message{ID: rmiSendPoint, Body: uint64LE(result.Player.Point)}); err != nil {
			return err
		}
	case models.WalletCash:
		if err := session.SendPlain(Message{ID: rmiSendCash, Body: uint64LE(result.Player.Cash)}); err != nil {
			return err
		}
	}
	if result.IsNew {
		if err := session.SendPlain(Message{ID: rmiSendItem, Body: appendItem(nil, result.Item, i.players.ItemFunctionType(result.Item.ItemIndex))}); err != nil {
			return err
		}
	} else {
		if err := session.SendPlain(Message{ID: rmiSendItemValue, Body: itemValueRow(result.Item)}); err != nil {
			return err
		}
	}
	return nil
}

// itemValueRow builds SendItemValue (0x76FE): serial, value, state. For a rental
// the value is the seconds left, so extending one refreshes the client's timer.
func itemValueRow(item models.InventoryItem) []byte {
	row := appendUint16(nil, item.Serial)
	row = appendUint32(row, item.WireValue(time.Now().UTC()))
	return append(row, item.State)
}

func (i *Items) buy(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("buy before authentication")
	}
	if len(msg.Body) < 4 {
		return session.SendPlain(Message{ID: rmiAnswerBuyItemFail, Body: appendUint32(nil, reasonBadState)})
	}
	itemIndex := binary.LittleEndian.Uint32(msg.Body[:4])

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := i.players.Buy(ctx, player.SteamID, itemIndex)
	if err != nil {
		i.logger.Info(fmt.Sprintf("store: buy rejected item=%d: %v", itemIndex, err))
		return failWith(session, rmiAnswerBuyItemFail, err)
	}
	updatePlayer(session, result.Player)
	i.logger.Info(fmt.Sprintf("store: bought item=%d serial=%d new=%t price=%d point=%d cash=%d", itemIndex, result.Item.Serial, result.IsNew, result.Price, result.Player.Point, result.Player.Cash))
	return i.completePurchase(session, result, rmiAnswerBuyItem, itemIndex)
}

func (i *Items) equip(session *Session, msg Message) error {
	if len(msg.Body) < 2 {
		return fmt.Errorf("equip request too short: %d", len(msg.Body))
	}
	serial := binary.LittleEndian.Uint16(msg.Body[:2])
	// Serial 0 is the store's "equip what I just bought" prompt, not wired yet.
	if serial == 0 {
		return session.SendPlain(Message{ID: rmiAnswerEquipItem, Body: appendUint16(nil, 0)})
	}
	return i.equipSerial(session, serial, rmiAnswerEquipItem)
}

func (i *Items) equipSerial(session *Session, serial, answerID uint16) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("equip before authentication")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	updated, err := i.players.Equip(ctx, player.SteamID, serial)
	if err != nil {
		return fmt.Errorf("equip serial %d: %w", serial, err)
	}
	updatePlayer(session, updated)

	item, _ := updated.Item(serial)
	slot := appendUint16(nil, item.Serial)
	slot = appendUint32(slot, item.ItemIndex)
	slot = append(slot, item.ItemType)
	if err := session.SendPlain(Message{ID: rmiSendEquipSlot, Body: slot}); err != nil {
		return err
	}
	i.logger.Info(fmt.Sprintf("equip: serial=%d item=%d slot=0x%02x", serial, item.ItemIndex, item.ItemType))
	return session.SendPlain(Message{ID: answerID, Body: appendUint16(nil, serial)})
}

func (i *Items) craft(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("craft before authentication")
	}
	if len(msg.Body) < 4 {
		return i.failCraft(session, player, 0, services.ErrRecipeUnknown)
	}
	recipeID := binary.LittleEndian.Uint32(msg.Body[:4])

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// RequestRecipeItem is [u32 recipe][u16 x6], the material stacks the
	// player picked (0 for an empty slot).
	var picked []uint16
	for off := 4; off+2 <= len(msg.Body) && len(picked) < 6; off += 2 {
		picked = append(picked, binary.LittleEndian.Uint16(msg.Body[off:]))
	}
	result, err := i.players.Craft(ctx, player.SteamID, recipeID, picked...)
	if err != nil {
		i.logger.Info(fmt.Sprintf("craft: rejected recipe=%d: %v", recipeID, err))
		return i.failCraft(session, player, recipeID, err)
	}
	updatePlayer(session, result.Player)

	for _, serial := range result.Deleted {
		if err := session.SendPlain(Message{ID: rmiSendDeleteItem, Body: appendUint16(nil, serial)}); err != nil {
			return err
		}
	}
	for _, item := range result.Updated {
		if err := session.SendPlain(Message{ID: rmiSendItemValue, Body: itemValueRow(item)}); err != nil {
			return err
		}
	}
	if result.PricePoint > 0 {
		if err := session.SendPlain(Message{ID: rmiSendPoint, Body: uint64LE(result.Player.Point)}); err != nil {
			return err
		}
	}
	if err := session.SendPlain(Message{ID: rmiSendItem, Body: appendItem(nil, result.Output, i.players.ItemFunctionType(result.Output.ItemIndex))}); err != nil {
		return err
	}

	i.logger.Info(fmt.Sprintf("craft: recipe=%d output=%d serial=%d consumed=%d point=%d",
		recipeID, result.Output.ItemIndex, result.Output.Serial, len(result.Deleted)+len(result.Updated), result.Player.Point))

	ack := appendUint32(nil, recipeID)
	ack = appendUint32(ack, result.Output.ItemIndex)
	return session.SendPlain(Message{ID: rmiAnswerRecipeItem, Body: ack})
}

// failCraft answers a refused craft with its Loki.strdb reason. A missing
// material names its slot ("Not Enough 2nd Material." = 55322: 55312 + 10 per
// slot), a short purse is 55327 "Not Enough Game Point.", the rest map
// through reasonFor.
func (i *Items) failCraft(session *Session, player models.Player, recipeID uint32, err error) error {
	reason := reasonFor(err)
	switch {
	case errors.Is(err, services.ErrInsufficientFunds):
		reason = reasonNotEnoughPoints
	case errors.Is(err, services.ErrMaterialMissing):
		if recipe, ok := i.players.Catalog().Recipes[recipeID]; ok {
			for slot, m := range recipe.Materials {
				if ownedUnits(player, m.ItemIndex) < m.Count {
					reason = reasonMaterialFirst + uint32(10*slot)
					break
				}
			}
		}
	}
	return session.SendPlain(Message{ID: rmiAnswerRecipeItemFail, Body: appendUint32(nil, reason)})
}

// ownedUnits is how many units of itemIndex the player holds.
func ownedUnits(player models.Player, itemIndex uint32) int {
	n := 0
	for _, item := range player.Inventory {
		if item.ItemIndex == itemIndex {
			if item.Value == 0 {
				n++
			} else {
				n += int(item.Value)
			}
		}
	}
	return n
}
