package services

import (
	"context"
	"errors"
	"time"

	"go-service-template/internal/models"
)

var ErrConsumableMissing = errors.New("no such consumable in inventory")

// FunctionClanMarkChange is the catalog FunctionIndex shared by every item that
// pays for repainting a clan emblem, free or cash. Matching on the function
// rather than on one ItemIndex keeps every variant working.
const FunctionClanMarkChange = 1901

// FunctionNicknameChange is the GameItem.csv FunctionIndex of the Nickname Change
// items (801; FunctionItem.csv lists 1401 for it, but no item uses 1401);
// each rename after character creation uses one up.
const FunctionNicknameChange = 801

// FunctionClanNameChange is the GameItem.csv FunctionIndex of Clan Name Change.
const FunctionClanNameChange = 901

// FunctionInstantRespawn is the FunctionIndex of the Instant Respawn items
// (count 3 / 10 / 20): each instant respawn in a match uses one.
const FunctionInstantRespawn = 1101

// DefuseKitRecord is the RecordName of the Defuse Kit period items: while one
// is owned the match host hands the player the 5_Equip_Cutter. (Their
// FunctionIndex 1201 is shared with the Ammunition Percent items.)
const DefuseKitRecord = "5_Equip_Cutter"

// HasActiveRecord reports whether player owns an unexpired item of the given
// RecordName (period items such as the Defuse Kit).
func (s *PlayerService) HasActiveRecord(player models.Player, record string, now time.Time) bool {
	for _, item := range player.Inventory {
		def, known := s.catalog.Items[item.ItemIndex]
		if known && def.RecordName == record && !item.IsExpired(now) {
			return true
		}
	}
	return false
}

func (s *PlayerService) ItemFunctionType(itemIndex uint32) byte {
	return s.catalog.FunctionType(itemIndex)
}

func (s *PlayerService) FindConsumable(player models.Player, functionIndex int) (models.InventoryItem, bool) {
	for _, item := range player.Inventory {
		def, known := s.catalog.Items[item.ItemIndex]
		if known && def.FunctionIndex == functionIndex && item.Value > 0 {
			return item, true
		}
	}
	return models.InventoryItem{}, false
}

func (s *PlayerService) SpendConsumable(ctx context.Context, steamID string, functionIndex int) (models.Player, models.SpentItem, error) {
	player, found, err := s.players.Find(ctx, steamID)
	if err != nil {
		return models.Player{}, models.SpentItem{}, err
	}
	if !found {
		return models.Player{}, models.SpentItem{}, ErrPlayerNotFound
	}

	item, ok := s.FindConsumable(player, functionIndex)
	if !ok {
		return models.Player{}, models.SpentItem{}, ErrConsumableMissing
	}
	spent, ok := player.SpendUnit(item.Serial)
	if !ok {
		return models.Player{}, models.SpentItem{}, ErrConsumableMissing
	}

	if _, err := s.players.CommitInventory(ctx, steamID, player.Inventory, models.WalletNone, 0); err != nil {
		return models.Player{}, models.SpentItem{}, err
	}
	return player, spent, nil
}
