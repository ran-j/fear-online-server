package services

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go-service-template/internal/catalog"
	"go-service-template/internal/models"
	"go-service-template/internal/repositories"
)

var (
	ErrPlayerNotFound    = errors.New("player not found")
	ErrItemNotOwned      = errors.New("item not owned")
	ErrItemExpired       = errors.New("item expired")
	ErrPartNotCompatible = errors.New("part does not fit this weapon")
	ErrPerkSlotLocked    = errors.New("the character has no such psionic slot")
	ErrNotACharacter     = errors.New("item is not a character")
	ErrNotAPerk          = errors.New("item is not a psionic")
	ErrItemUnknown       = errors.New("item not in catalog")
	ErrItemNotForSale    = errors.New("item not for sale")
	ErrLevelTooLow       = errors.New("level requirement not met")
	ErrInsufficientFunds = errors.New("insufficient funds")
	ErrInventoryFull     = errors.New("inventory full")
	ErrRecipeUnknown     = errors.New("recipe not in catalog")
	ErrMaterialMissing   = errors.New("missing craft materials")
	ErrNameNotAllowed    = errors.New("name uses a banned word")
)

type PlayerService struct {
	players       repositories.PlayerRepository
	catalog       *catalog.Catalog
	startingPoint uint64
	startingCash  uint64

	// Capsule odds: a reward row whose share of its capsule's table is below
	// rareBelow (a fraction) has its weight multiplied by rareScale (above 1
	// makes rare prizes more likely). 1 / 0 keeps the original odds.
	rareScale float64
	rareBelow float64
}

// SetCapsuleOdds changes how often rare capsule prizes drop: every row with
// less than belowPercent of its table's weight has its weight multiplied by
// scale (4 = about four times as often, 0.5 = half as often).
func (s *PlayerService) SetCapsuleOdds(scale, belowPercent float64) {
	if scale <= 0 || scale > 100 || belowPercent <= 0 {
		s.rareScale, s.rareBelow = 1, 0
		return
	}
	s.rareScale, s.rareBelow = scale, belowPercent/100
}

func NewPlayerService(players repositories.PlayerRepository, gameCatalog *catalog.Catalog, startingPoint, startingCash uint64) *PlayerService {
	return &PlayerService{
		players:       players,
		catalog:       gameCatalog,
		startingPoint: startingPoint,
		startingCash:  startingCash,
		rareScale:     1,
	}
}

func (s *PlayerService) LoginBySteam(ctx context.Context, steamID string) (models.Player, error) {
	now := time.Now().UTC()

	player, found, err := s.players.Find(ctx, steamID)
	if err != nil {
		return models.Player{}, err
	}
	if found {
		if err := s.players.Touch(ctx, steamID, now); err != nil {
			return models.Player{}, err
		}
		player.LastLogin = now
		// For now we only purge expired items on login, but we could also do it on any inventory mutation idk.
		loadoutChanged := len(player.PurgeExpired(now)) > 0
		// Items bought before shop rows were kept under their base item.
		if player.Restack(s.catalog.StackIndex, s.catalog.Stackable, now) {
			loadoutChanged = true
		}
		// Durability weapons used to be stored with Value 1 (one second of
		// durability left in the client's eyes).
		if s.fillDurability(&player) {
			loadoutChanged = true
		}
		if s.adoptParts(&player) {
			loadoutChanged = true
		}
		if loadoutChanged {
			if _, err := s.players.CommitInventory(ctx, steamID, player.Inventory, models.WalletNone, 0); err != nil {
				return models.Player{}, err
			}
			if err := s.players.SaveAttachments(ctx, steamID, player.Attachments); err != nil {
				return models.Player{}, err
			}
		}
		equipped := make(map[uint8]bool)
		for _, entry := range player.Loadout {
			if item, ok := player.Item(entry.Serial); ok && item.ItemType == entry.Slot {
				equipped[entry.Slot] = true
			}
		}
		for _, item := range player.Inventory {
			if (item.ItemType == models.SlotCharacterATC || item.ItemType == models.SlotCharacterTF) && !equipped[item.ItemType] {
				player.Loadout = player.Loadout.Equip(item.ItemType, item.Serial)
				equipped[item.ItemType] = true
				loadoutChanged = true
			}
		}
		if loadoutChanged {
			if err := s.players.SaveLoadout(ctx, steamID, player.Loadout); err != nil {
				return models.Player{}, err
			}
		}
		if s.grantFirstRename(&player, now) {
			if _, err := s.players.CommitInventory(ctx, steamID, player.Inventory, models.WalletNone, 0); err != nil {
				return models.Player{}, err
			}
		}
		return player, nil
	}

	newPlayer := s.newAccount(steamID)
	newPlayer.CreatedAt = now
	newPlayer.LastLogin = now
	s.grantFirstRename(&newPlayer, now)
	for _, name := range placeholderNames(steamID) {
		if _, taken, err := s.players.FindByName(ctx, name); err != nil {
			return models.Player{}, err
		} else if taken {
			continue
		}
		newPlayer.Name = name
		err := s.players.Create(ctx, newPlayer)
		switch {
		case err == nil:
			return newPlayer, nil
		case errors.Is(err, repositories.ErrNameTaken):
			continue // someone took it in the meantime
		case errors.Is(err, repositories.ErrAlreadyExists):
			existing, _, findErr := s.players.Find(ctx, steamID)
			return existing, findErr
		default:
			return models.Player{}, err
		}
	}
	return models.Player{}, fmt.Errorf("no free default name for %s", steamID)
}

func (s *PlayerService) FindMany(ctx context.Context, steamIDs []string) (map[string]models.Player, error) {
	return s.players.FindMany(ctx, steamIDs)
}

func (s *PlayerService) Equip(ctx context.Context, steamID string, serial uint16) (models.Player, error) {
	player, found, err := s.players.Find(ctx, steamID)
	if err != nil {
		return models.Player{}, err
	}
	if !found {
		return models.Player{}, ErrPlayerNotFound
	}

	item, ok := player.Item(serial)
	if !ok {
		return models.Player{}, ErrItemNotOwned
	}
	if item.IsExpired(time.Now().UTC()) {
		return models.Player{}, ErrItemExpired
	}
	if !s.canEquip(player, item) {
		return models.Player{}, ErrLevelTooLow
	}
	player.Loadout = player.Loadout.Equip(item.ItemType, serial)

	if err := s.players.SaveLoadout(ctx, steamID, player.Loadout); err != nil {
		return models.Player{}, err
	}
	return player, nil
}

func (s *PlayerService) ChangeWeapons(ctx context.Context, steamID string, serials []uint16) (models.Player, error) {
	player, found, err := s.players.Find(ctx, steamID)
	if err != nil {
		return models.Player{}, err
	}
	if !found {
		return models.Player{}, ErrPlayerNotFound
	}

	now := time.Now().UTC()
	loadout := player.Loadout
	for _, serial := range serials {
		if serial == 0 {
			continue
		}
		item, ok := player.Item(serial)
		if !ok {
			return models.Player{}, ErrItemNotOwned
		}
		if item.IsExpired(now) {
			return models.Player{}, ErrItemExpired
		}
		if !s.canEquip(player, item) {
			return models.Player{}, ErrLevelTooLow
		}
		loadout = loadout.Equip(item.ItemType, serial)
	}

	player.Loadout = loadout
	if err := s.players.SaveLoadout(ctx, steamID, player.Loadout); err != nil {
		return models.Player{}, err
	}
	return player, nil
}

// effectiveLevel is the level the client shows: an account that has not been
// resolved against ClassInfo.csv yet stores 0 but plays as level 1.
func effectiveLevel(player models.Player) int {
	if player.Level == 0 {
		return 1
	}
	return int(player.Level)
}

// canEquip enforces GameItem.csv's EquipLevelLimit. Items missing from the
// catalog (starter gear granted before a catalog change) stay usable.
func (s *PlayerService) canEquip(player models.Player, item models.InventoryItem) bool {
	if s.catalog == nil {
		return true
	}
	def, ok := s.catalog.Items[item.ItemIndex]
	return !ok || effectiveLevel(player) >= def.EquipLevelLimit
}

func (s *PlayerService) Attach(ctx context.Context, steamID string, parentSerial, childSerial uint16) (models.Player, models.InventoryItem, error) {
	player, found, err := s.players.Find(ctx, steamID)
	if err != nil {
		return models.Player{}, models.InventoryItem{}, err
	}
	if !found {
		return models.Player{}, models.InventoryItem{}, ErrPlayerNotFound
	}

	child, ok := player.Item(childSerial)
	if !ok {
		return models.Player{}, models.InventoryItem{}, ErrItemNotOwned
	}
	parent, ok := player.Item(parentSerial)
	if !ok {
		return models.Player{}, models.InventoryItem{}, ErrItemNotOwned
	}
	if child.IsExpired(time.Now().UTC()) {
		return models.Player{}, models.InventoryItem{}, ErrItemExpired
	}
	if models.IsCustomSlot(child.ItemType) && !s.catalog.Accepts(parent.ItemIndex, child.ItemIndex) {
		return models.Player{}, models.InventoryItem{}, ErrPartNotCompatible
	}
	player.Attachments = player.Attachments.Attach(parentSerial, childSerial, child.ItemType)

	if err := s.players.SaveAttachments(ctx, steamID, player.Attachments); err != nil {
		return models.Player{}, models.InventoryItem{}, err
	}
	return player, child, nil
}

// AttachPerk puts a psionic in one of a character's psionic slots (0x51-0x53).
// The character's SlotCount (GameItem.csv) says how many slots it has; a
// psionic already in another slot of the same character moves.
func (s *PlayerService) AttachPerk(ctx context.Context, steamID string, characterSerial uint16, slot uint8, perkSerial uint16) (models.Player, models.InventoryItem, error) {
	player, err := s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, models.InventoryItem{}, err
	}
	if slot < models.SlotPerkFirst || slot > models.SlotPerkLast {
		return models.Player{}, models.InventoryItem{}, ErrPerkSlotLocked
	}
	character, ok := player.Item(characterSerial)
	if !ok {
		return models.Player{}, models.InventoryItem{}, ErrItemNotOwned
	}
	perk, ok := player.Item(perkSerial)
	if !ok {
		return models.Player{}, models.InventoryItem{}, ErrItemNotOwned
	}
	if character.ItemType != models.SlotCharacterATC && character.ItemType != models.SlotCharacterTF {
		return models.Player{}, models.InventoryItem{}, ErrNotACharacter
	}
	if perk.ItemType < models.SlotPerkFirst || perk.ItemType > models.SlotPerkLast {
		return models.Player{}, models.InventoryItem{}, ErrNotAPerk
	}
	if perk.IsExpired(time.Now().UTC()) {
		return models.Player{}, models.InventoryItem{}, ErrItemExpired
	}
	if int(slot-models.SlotPerkFirst) >= s.perkSlots(character) {
		return models.Player{}, models.InventoryItem{}, ErrPerkSlotLocked
	}
	player.Attachments = player.Attachments.Detach(characterSerial, perkSerial)
	player.Attachments = player.Attachments.Attach(characterSerial, perkSerial, slot)
	if err := s.players.SaveAttachments(ctx, steamID, player.Attachments); err != nil {
		return models.Player{}, models.InventoryItem{}, err
	}
	return player, perk, nil
}

// DetachPerk empties one psionic slot of a character.
func (s *PlayerService) DetachPerk(ctx context.Context, steamID string, characterSerial uint16, slot uint8) (models.Player, models.InventoryItem, error) {
	player, err := s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, models.InventoryItem{}, err
	}
	for _, mounted := range player.Attachments {
		if mounted.ParentSerial != characterSerial || mounted.Slot != slot {
			continue
		}
		perk, _ := player.Item(mounted.ChildSerial)
		player.Attachments = player.Attachments.Detach(characterSerial, mounted.ChildSerial)
		if err := s.players.SaveAttachments(ctx, steamID, player.Attachments); err != nil {
			return models.Player{}, models.InventoryItem{}, err
		}
		return player, perk, nil
	}
	return models.Player{}, models.InventoryItem{}, ErrItemNotOwned
}

// perkSlots is how many psionic slots a character has.
func (s *PlayerService) perkSlots(character models.InventoryItem) int {
	if s.catalog == nil {
		return int(models.SlotPerkLast-models.SlotPerkFirst) + 1
	}
	def, ok := s.catalog.Items[character.ItemIndex]
	if !ok || def.SlotCount < 1 {
		return 1
	}
	return def.SlotCount
}

func (s *PlayerService) Detach(ctx context.Context, steamID string, parentSerial, childSerial uint16) (models.Player, models.InventoryItem, error) {
	player, found, err := s.players.Find(ctx, steamID)
	if err != nil {
		return models.Player{}, models.InventoryItem{}, err
	}
	if !found {
		return models.Player{}, models.InventoryItem{}, ErrPlayerNotFound
	}

	child, ok := player.Item(childSerial)
	if !ok {
		return models.Player{}, models.InventoryItem{}, ErrItemNotOwned
	}
	player.Attachments = player.Attachments.Detach(parentSerial, childSerial)

	if err := s.players.SaveAttachments(ctx, steamID, player.Attachments); err != nil {
		return models.Player{}, models.InventoryItem{}, err
	}
	return player, child, nil
}

// MountPart puts a weapon part the player owns back on its weapon. The client
// names only the part (Send_HANGAR_CUSTOM_EQUIP is one serial); the weapon is
// the one the part was bought for (every one of them, when the same part was
// bought for several). mounted are the records now on, displaced the parts
// pushed out of the same slots, now off.
func (s *PlayerService) MountPart(ctx context.Context, steamID string, partSerial uint16) (player models.Player, part models.InventoryItem, mounted, displaced []models.AttachedItem, err error) {
	player, err = s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, models.InventoryItem{}, nil, nil, err
	}
	part, ok := player.Item(partSerial)
	if !ok || !models.IsCustomSlot(part.ItemType) {
		return models.Player{}, models.InventoryItem{}, nil, nil, ErrItemNotOwned
	}
	if part.IsExpired(time.Now().UTC()) {
		return models.Player{}, models.InventoryItem{}, nil, nil, ErrItemExpired
	}
	var weapons []uint16
	for _, record := range player.Attachments.Parts(partSerial) {
		weapons = append(weapons, record.ParentSerial)
	}
	if len(weapons) == 0 {
		weapon, ok := s.partWeapon(player, part)
		if !ok {
			return models.Player{}, models.InventoryItem{}, nil, nil, ErrPartNotCompatible
		}
		weapons = []uint16{weapon}
	}
	for _, weaponSerial := range weapons {
		weapon, ok := player.Item(weaponSerial)
		if !ok {
			return models.Player{}, models.InventoryItem{}, nil, nil, ErrItemNotOwned
		}
		if s.catalog != nil && !s.catalog.Accepts(weapon.ItemIndex, part.ItemIndex) {
			return models.Player{}, models.InventoryItem{}, nil, nil, ErrPartNotCompatible
		}
	}
	for _, weaponSerial := range weapons {
		for _, other := range player.Attachments {
			if other.ParentSerial == weaponSerial && other.Slot == part.ItemType && other.ChildSerial != partSerial && !other.Off {
				other.Off = true
				displaced = append(displaced, other)
			}
		}
		player.Attachments = player.Attachments.Attach(weaponSerial, partSerial, part.ItemType)
		mounted = append(mounted, models.AttachedItem{ParentSerial: weaponSerial, ChildSerial: partSerial, Slot: part.ItemType})
	}
	if err := s.players.SaveAttachments(ctx, steamID, player.Attachments); err != nil {
		return models.Player{}, models.InventoryItem{}, nil, nil, err
	}
	return player, part, mounted, displaced, nil
}

// UnmountPart takes a weapon part off its weapon (Send_HANGAR_CUSTOM_BREAK is
// the serial of the part alone). The part stays with the weapon, off. The
// records returned are the ones the part has, all off now.
func (s *PlayerService) UnmountPart(ctx context.Context, steamID string, partSerial uint16) (models.Player, models.InventoryItem, []models.AttachedItem, error) {
	player, err := s.load(ctx, steamID)
	if err != nil {
		return models.Player{}, models.InventoryItem{}, nil, err
	}
	part, ok := player.Item(partSerial)
	if !ok {
		return models.Player{}, models.InventoryItem{}, nil, ErrItemNotOwned
	}
	records := player.Attachments.Parts(partSerial)
	if len(records) == 0 {
		return models.Player{}, models.InventoryItem{}, nil, ErrItemNotOwned
	}
	changed := false
	for i := range records {
		changed = changed || !records[i].Off
		records[i].Off = true
	}
	if changed {
		player.Attachments = player.Attachments.TakeOff(partSerial)
		if err := s.players.SaveAttachments(ctx, steamID, player.Attachments); err != nil {
			return models.Player{}, models.InventoryItem{}, nil, err
		}
	}
	return player, part, records, nil
}

// partWeapon is the weapon a part with no record belongs to: the only weapon
// the player owns that takes it, or, of several, the only one that already
// has a part of its own in that slot (the part that pushed this one out).
func (s *PlayerService) partWeapon(player models.Player, part models.InventoryItem) (uint16, bool) {
	if s.catalog == nil {
		return 0, false
	}
	var takes, slotted []uint16
	for _, item := range player.Inventory {
		if item.Serial == part.Serial || models.IsCustomSlot(item.ItemType) || !s.catalog.Accepts(item.ItemIndex, part.ItemIndex) {
			continue
		}
		takes = append(takes, item.Serial)
		for _, record := range player.Attachments {
			if record.ParentSerial == item.Serial && record.Slot == part.ItemType {
				slotted = append(slotted, item.Serial)
				break
			}
		}
	}
	switch {
	case len(takes) == 1:
		return takes[0], true
	case len(slotted) == 1:
		return slotted[0], true
	}
	return 0, false
}

// adoptParts gives every weapon part that has no record one, off, on the
// only weapon that takes it. Parts lost theirs when another part was bought
// for the same slot (the record was dropped, so the client no longer listed
// the part under its weapon).
func (s *PlayerService) adoptParts(player *models.Player) bool {
	changed := false
	for _, item := range player.Inventory {
		if !models.IsCustomSlot(item.ItemType) {
			continue
		}
		if len(player.Attachments.Parts(item.Serial)) != 0 {
			continue
		}
		if weapon, ok := s.partWeapon(*player, item); ok {
			player.Attachments = append(player.Attachments, models.AttachedItem{
				ParentSerial: weapon, ChildSerial: item.Serial, Slot: item.ItemType, Off: true})
			changed = true
		}
	}
	return changed
}

type BuyResult struct {
	Player models.Player
	Item   models.InventoryItem
	IsNew  bool
	Wallet models.Wallet
	Price  uint64
}

func (s *PlayerService) Buy(ctx context.Context, steamID string, itemIndex uint32) (BuyResult, error) {
	player, found, err := s.players.Find(ctx, steamID)
	if err != nil {
		return BuyResult{}, err
	}
	if !found {
		return BuyResult{}, ErrPlayerNotFound
	}

	def, ok := s.catalog.Items[itemIndex]
	if !ok {
		return BuyResult{}, ErrItemUnknown
	}
	if !def.IsSell {
		return BuyResult{}, ErrItemNotForSale
	}
	if effectiveLevel(player) < def.BuyLevelLimit {
		return BuyResult{}, ErrLevelTooLow
	}

	wallet, price := storePrice(def)
	if price > 0 && player.Balance(wallet) < price {
		return BuyResult{}, ErrInsufficientFunds
	}

	item, isNew := addToInventory(&player, def, s.catalog.StackIndex(itemIndex), time.Now().UTC())
	if isNew && item.Serial == 0 {
		return BuyResult{}, ErrInventoryFull
	}

	applied, err := s.players.CommitInventory(ctx, steamID, player.Inventory, wallet, price)
	if err != nil {
		return BuyResult{}, err
	}
	if !applied {
		return BuyResult{}, ErrInsufficientFunds // a concurrent spend won the race
	}
	player.Debit(wallet, price)

	return BuyResult{Player: player, Item: item, IsNew: isNew, Wallet: wallet, Price: price}, nil
}

func (s *PlayerService) BuyCustomPart(ctx context.Context, steamID string, weaponSerial uint16, itemIndex uint32) (BuyResult, error) {
	player, found, err := s.players.Find(ctx, steamID)
	if err != nil {
		return BuyResult{}, err
	}
	if !found {
		return BuyResult{}, ErrPlayerNotFound
	}
	weapon, ok := player.Item(weaponSerial)
	if !ok {
		return BuyResult{}, ErrItemNotOwned
	}
	if !s.catalog.Accepts(weapon.ItemIndex, itemIndex) {
		return BuyResult{}, ErrPartNotCompatible
	}

	result, err := s.Buy(ctx, steamID, itemIndex)
	if err != nil {
		return BuyResult{}, err
	}
	mounted, _, err := s.Attach(ctx, steamID, weaponSerial, result.Item.Serial)
	if err != nil {
		return BuyResult{}, err
	}
	result.Player = mounted
	return result, nil
}

type CraftResult struct {
	Player     models.Player
	Output     models.InventoryItem
	Deleted    []uint16               // serials of fully-consumed materials
	Updated    []models.InventoryItem // partially-consumed materials
	PricePoint uint64
}

// Craft makes recipeID's output. picked are the material serials the craft
// window sent; they are consumed first.
func (s *PlayerService) Craft(ctx context.Context, steamID string, recipeID uint32, picked ...uint16) (CraftResult, error) {
	player, found, err := s.players.Find(ctx, steamID)
	if err != nil {
		return CraftResult{}, err
	}
	if !found {
		return CraftResult{}, ErrPlayerNotFound
	}

	recipe, ok := s.catalog.Recipes[recipeID]
	if !ok || !recipe.Exist {
		return CraftResult{}, ErrRecipeUnknown
	}
	if effectiveLevel(player) < recipe.RequireLevel {
		return CraftResult{}, ErrLevelTooLow
	}
	if recipe.PricePoint > 0 && player.Point < recipe.PricePoint {
		return CraftResult{}, ErrInsufficientFunds
	}

	need := make(map[uint32]int, len(recipe.Materials))
	for _, material := range recipe.Materials {
		need[material.ItemIndex] += material.Count
	}
	deleted, updated, ok := player.ConsumeMaterials(need, picked...)
	if !ok {
		return CraftResult{}, ErrMaterialMissing
	}

	serial := player.NextSerial()
	if serial == 0 {
		return CraftResult{}, ErrInventoryFull
	}
	def := s.catalog.Items[recipe.ItemOutput]
	output := models.InventoryItem{
		Serial:    serial,
		ItemIndex: recipe.ItemOutput,
		Value:     1,
		State:     1,
		ItemType:  def.ItemType(),
		ExpiresAt: expiryFor(def, time.Now().UTC()),
	}
	player.Inventory = append(player.Inventory, output)

	applied, err := s.players.CommitInventory(ctx, steamID, player.Inventory, models.WalletPoint, recipe.PricePoint)
	if err != nil {
		return CraftResult{}, err
	}
	if !applied {
		return CraftResult{}, ErrInsufficientFunds
	}
	player.Debit(models.WalletPoint, recipe.PricePoint)

	return CraftResult{Player: player, Output: output, Deleted: deleted, Updated: updated, PricePoint: recipe.PricePoint}, nil
}

// addToInventory adds what def grants, kept under itemIndex (the catalog's
// StackIndex for def).
func addToInventory(player *models.Player, def catalog.GameItem, itemIndex uint32, now time.Time) (models.InventoryItem, bool) {
	// A "_Count_N" pack (UseCount N) is N units of the item, not one; a
	// durability item (UseType 2) starts at its full Durability, which the
	// client shows as the item's remaining durability.
	units := uint32(1)
	if def.UseCount > 1 {
		units = uint32(def.UseCount)
	}
	if def.UseType == useTypeDurability && def.Durability > 0 {
		units = uint32(def.Durability)
	}
	if def.UseTime > 0 {
		for i := range player.Inventory {
			if player.Inventory[i].ItemIndex != itemIndex {
				continue
			}
			from := player.Inventory[i].ExpiresAt
			if from.Before(now) {
				from = now
			}
			player.Inventory[i].ExpiresAt = from.Add(time.Duration(def.UseTime) * time.Second)
			return player.Inventory[i], false
		}
	} else if def.IsMerge {
		for i := range player.Inventory {
			if player.Inventory[i].ItemIndex == itemIndex {
				player.Inventory[i].Value += units
				return player.Inventory[i], false
			}
		}
	}

	item := models.InventoryItem{
		Serial:    player.NextSerial(),
		ItemIndex: itemIndex,
		Value:     units,
		State:     1,
		ItemType:  def.ItemType(),
		ExpiresAt: expiryFor(def, now),
	}
	if item.Serial != 0 {
		player.Inventory = append(player.Inventory, item)
	}
	return item, true
}

func storePrice(def catalog.GameItem) (models.Wallet, uint64) {
	pointPrice := def.PointPrice
	if def.IsSale && def.SalePrice > 0 {
		pointPrice = def.SalePrice
	}
	switch {
	case def.CashType == 1 && def.CashPrice > 0:
		return models.WalletCash, def.CashPrice
	case def.CashType != 1 && pointPrice > 0:
		return models.WalletPoint, pointPrice
	case def.CashPrice > 0:
		return models.WalletCash, def.CashPrice
	default:
		return models.WalletNone, 0
	}
}

func (s *PlayerService) FindByName(ctx context.Context, name string) (models.Player, bool, error) {
	return s.players.FindByName(ctx, name)
}

func (s *PlayerService) Rename(ctx context.Context, steamID, name string) (models.Player, error) {
	if s.catalog != nil && !s.catalog.Words.NicknameAllowed(name) {
		return models.Player{}, ErrNameNotAllowed
	}
	if err := s.players.SetName(ctx, steamID, name); err != nil {
		if errors.Is(err, repositories.ErrNameTaken) {
			return models.Player{}, ErrNameTaken
		}
		return models.Player{}, err
	}
	player, found, err := s.players.Find(ctx, steamID)
	if err != nil {
		return models.Player{}, err
	}
	if !found {
		return models.Player{}, ErrPlayerNotFound
	}
	return player, nil
}

func expiryFor(def catalog.GameItem, now time.Time) time.Time {
	if def.UseTime <= 0 {
		return time.Time{}
	}
	return now.Add(time.Duration(def.UseTime) * time.Second)
}

func (s *PlayerService) newAccount(steamID string) models.Player {
	player := models.Player{
		SteamID: steamID,
		Name:    placeholderName(steamID),
		Level:   1,
		Point:   s.startingPoint,
		Cash:    s.startingCash,
	}

	now := time.Now().UTC()
	serial := uint16(1)
	for _, itemIndex := range catalog.StarterItems {
		item, ok := s.catalog.Items[itemIndex]
		if !ok {
			continue
		}
		itemType := item.ItemType()
		player.Inventory = append(player.Inventory, models.InventoryItem{
			Serial:    serial,
			ItemIndex: itemIndex,
			Value:     1,
			State:     1,
			ItemType:  itemType,
			ExpiresAt: expiryFor(item, now),
		})
		player.Loadout = append(player.Loadout, models.EquippedItem{Slot: itemType, Serial: serial})
		serial++
	}
	return player
}

// nicknameChangeItem is the "Nickname Change_Count_1" shop row. The item is
// not sold in the client's shop (IsSell/IsShopShow are 0 in GameItem.csv).
const nicknameChangeItem = 44510202

// grantFirstRename gives a player who still has a default "PlayerNNNNN" name
// one Nickname Change, so they can pick a real name. It reports whether the
// inventory changed.
func (s *PlayerService) grantFirstRename(player *models.Player, now time.Time) bool {
	if s.catalog == nil || !isPlaceholderName(player.Name, player.SteamID) {
		return false
	}
	if _, owns := s.FindConsumable(*player, FunctionNicknameChange); owns {
		return false
	}
	var g Grant
	s.grantItem(player, nicknameChangeItem, now, &g)
	return len(g.New)+len(g.Changed) > 0
}

func isPlaceholderName(name, steamID string) bool {
	for _, candidate := range placeholderNames(steamID) {
		if candidate == name {
			return true
		}
	}
	return false
}

// ErrNameTaken: another account already has the name (ignoring case).
var ErrNameTaken = errors.New("name already taken")

func placeholderName(steamID string) string {
	return placeholderNames(steamID)[0]
}

// placeholderNames are a new account's default names in order of preference:
// "Player" and the Steam ID's last 5 digits, then 6, 7, ... up to the whole
// ID, which no other account can share. The first one nobody holds is used.
func placeholderNames(steamID string) []string {
	if len(steamID) <= 5 {
		return []string{"Player" + steamID}
	}
	names := make([]string, 0, len(steamID)-4)
	for digits := 5; digits <= len(steamID); digits++ {
		names = append(names, "Player"+steamID[len(steamID)-digits:])
	}
	return names
}

// useTypeDurability is GameItem UseType 2: the item has a Durability (in
// seconds of play) the client shows from the item's Value.
const useTypeDurability = 2

// fillDurability sets every durability item still at Value 1 to its full
// durability and reports whether anything changed.
func (s *PlayerService) fillDurability(player *models.Player) bool {
	changed := false
	for i, item := range player.Inventory {
		def, ok := s.catalog.Items[item.ItemIndex]
		if ok && def.UseType == useTypeDurability && def.Durability > 1 && item.Value <= 1 {
			player.Inventory[i].Value = uint32(def.Durability)
			changed = true
		}
	}
	return changed
}
