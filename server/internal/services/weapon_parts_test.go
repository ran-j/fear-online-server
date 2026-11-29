package services_test

import (
	"context"
	"testing"

	"go-service-template/internal/models"
	"go-service-template/internal/repositories"
	"go-service-template/internal/services"

	"github.com/stretchr/testify/assert"
)

// The client asks to take a weapon part off, or put it back, with the part's
// serial alone (ZNetwork Send_HANGAR_CUSTOM_BREAK / _EQUIP). So a part keeps
// its weapon while it is off. The pairs are real PartLinkTable.csv rows.
func TestPlayerServiceWeaponPartsStayWithTheirWeapon(t *testing.T) {
	const (
		weaponIndex  = 21600101
		partA        = 62400201
		partB        = 62400501
		weaponSerial = 10
		aSerial      = 11
		bSerial      = 12
		slot         = models.SlotCustomPartFirst + 1
	)
	newPlayer := func() models.Player {
		return models.Player{
			SteamID: "steam-1",
			Inventory: []models.InventoryItem{
				{Serial: weaponSerial, ItemIndex: weaponIndex, ItemType: models.SlotWeaponFirst},
				{Serial: aSerial, ItemIndex: partA, ItemType: slot},
				{Serial: bSerial, ItemIndex: partB, ItemType: slot},
			},
		}
	}
	ctx := context.Background()

	t.Run("a part taken off keeps its weapon and goes back on", func(t *testing.T) {
		repo := repositories.NewMemoryPlayerRepository()
		service := newService(t, repo)
		assert.NoError(t, repo.Create(ctx, newPlayer()))
		_, _, err := service.Attach(ctx, "steam-1", weaponSerial, aSerial)
		assert.NoError(t, err)

		_, part, records, err := service.UnmountPart(ctx, "steam-1", aSerial)
		assert.NoError(t, err)
		assert.Equal(t, []models.AttachedItem{{ParentSerial: weaponSerial, ChildSerial: aSerial, Slot: slot, Off: true}}, records)
		assert.Equal(t, uint16(aSerial), part.Serial)
		stored, _, _ := repo.Find(ctx, "steam-1")
		assert.Equal(t, models.Attachments{{ParentSerial: weaponSerial, ChildSerial: aSerial, Slot: slot, Off: true}}, stored.Attachments)

		_, _, mounted, displaced, err := service.MountPart(ctx, "steam-1", aSerial)
		assert.NoError(t, err)
		assert.Equal(t, []models.AttachedItem{{ParentSerial: weaponSerial, ChildSerial: aSerial, Slot: slot}}, mounted)
		assert.Empty(t, displaced)
		stored, _, _ = repo.Find(ctx, "steam-1")
		assert.Equal(t, models.Attachments{{ParentSerial: weaponSerial, ChildSerial: aSerial, Slot: slot}}, stored.Attachments)
	})

	t.Run("a second part in the slot pushes the first off, not away", func(t *testing.T) {
		repo := repositories.NewMemoryPlayerRepository()
		service := newService(t, repo)
		assert.NoError(t, repo.Create(ctx, newPlayer()))
		_, _, err := service.Attach(ctx, "steam-1", weaponSerial, aSerial)
		assert.NoError(t, err)
		_, _, err = service.Attach(ctx, "steam-1", weaponSerial, bSerial)
		assert.NoError(t, err)
		stored, _, _ := repo.Find(ctx, "steam-1")
		assert.ElementsMatch(t, models.Attachments{
			{ParentSerial: weaponSerial, ChildSerial: aSerial, Slot: slot, Off: true},
			{ParentSerial: weaponSerial, ChildSerial: bSerial, Slot: slot},
		}, stored.Attachments)

		_, _, _, displaced, err := service.MountPart(ctx, "steam-1", aSerial)
		assert.NoError(t, err)
		assert.Equal(t, []models.AttachedItem{{ParentSerial: weaponSerial, ChildSerial: bSerial, Slot: slot, Off: true}}, displaced)
		stored, _, _ = repo.Find(ctx, "steam-1")
		assert.ElementsMatch(t, models.Attachments{
			{ParentSerial: weaponSerial, ChildSerial: bSerial, Slot: slot, Off: true},
			{ParentSerial: weaponSerial, ChildSerial: aSerial, Slot: slot},
		}, stored.Attachments)
	})

	t.Run("a part with no record goes on the only weapon that takes it", func(t *testing.T) {
		repo := repositories.NewMemoryPlayerRepository()
		service := newService(t, repo)
		assert.NoError(t, repo.Create(ctx, newPlayer()))

		_, _, mounted, _, err := service.MountPart(ctx, "steam-1", aSerial)

		assert.NoError(t, err)
		assert.Equal(t, []models.AttachedItem{{ParentSerial: weaponSerial, ChildSerial: aSerial, Slot: slot}}, mounted)
	})

	t.Run("of two weapons that take it, the one with a part in that slot", func(t *testing.T) {
		repo := repositories.NewMemoryPlayerRepository()
		service := newService(t, repo)
		player := newPlayer()
		player.Inventory = append(player.Inventory, models.InventoryItem{Serial: 20, ItemIndex: weaponIndex, ItemType: models.SlotWeaponFirst})
		player.Attachments = models.Attachments{{ParentSerial: 20, ChildSerial: bSerial, Slot: slot}}
		assert.NoError(t, repo.Create(ctx, player))

		_, _, mounted, displaced, err := service.MountPart(ctx, "steam-1", aSerial)

		assert.NoError(t, err)
		assert.Equal(t, []models.AttachedItem{{ParentSerial: 20, ChildSerial: aSerial, Slot: slot}}, mounted)
		assert.Equal(t, []models.AttachedItem{{ParentSerial: 20, ChildSerial: bSerial, Slot: slot, Off: true}}, displaced)
	})

	t.Run("a part bought for two weapons comes off both and goes back on both", func(t *testing.T) {
		repo := repositories.NewMemoryPlayerRepository()
		service := newService(t, repo)
		player := newPlayer()
		player.Inventory = append(player.Inventory, models.InventoryItem{Serial: 20, ItemIndex: weaponIndex, ItemType: models.SlotWeaponFirst})
		player.Attachments = models.Attachments{
			{ParentSerial: weaponSerial, ChildSerial: aSerial, Slot: slot},
			{ParentSerial: 20, ChildSerial: aSerial, Slot: slot},
		}
		assert.NoError(t, repo.Create(ctx, player))

		_, _, records, err := service.UnmountPart(ctx, "steam-1", aSerial)
		assert.NoError(t, err)
		assert.Len(t, records, 2)
		stored, _, _ := repo.Find(ctx, "steam-1")
		assert.ElementsMatch(t, models.Attachments{
			{ParentSerial: weaponSerial, ChildSerial: aSerial, Slot: slot, Off: true},
			{ParentSerial: 20, ChildSerial: aSerial, Slot: slot, Off: true},
		}, stored.Attachments)

		_, _, mounted, _, err := service.MountPart(ctx, "steam-1", aSerial)
		assert.NoError(t, err)
		assert.Len(t, mounted, 2)
		stored, _, _ = repo.Find(ctx, "steam-1")
		assert.ElementsMatch(t, models.Attachments{
			{ParentSerial: weaponSerial, ChildSerial: aSerial, Slot: slot},
			{ParentSerial: 20, ChildSerial: aSerial, Slot: slot},
		}, stored.Attachments)
	})

	t.Run("with two such weapons the part is not guessed onto one", func(t *testing.T) {
		repo := repositories.NewMemoryPlayerRepository()
		service := newService(t, repo)
		player := newPlayer()
		player.Inventory = append(player.Inventory, models.InventoryItem{Serial: 20, ItemIndex: weaponIndex, ItemType: models.SlotWeaponFirst})
		assert.NoError(t, repo.Create(ctx, player))

		_, _, _, _, err := service.MountPart(ctx, "steam-1", aSerial)

		assert.ErrorIs(t, err, services.ErrPartNotCompatible)
	})

	t.Run("taking off a part that is on nothing is refused", func(t *testing.T) {
		repo := repositories.NewMemoryPlayerRepository()
		service := newService(t, repo)
		assert.NoError(t, repo.Create(ctx, newPlayer()))

		_, _, _, err := service.UnmountPart(ctx, "steam-1", aSerial)

		assert.ErrorIs(t, err, services.ErrItemNotOwned)
	})

	t.Run("something that is not a weapon part is not mounted", func(t *testing.T) {
		repo := repositories.NewMemoryPlayerRepository()
		service := newService(t, repo)
		assert.NoError(t, repo.Create(ctx, newPlayer()))

		_, _, _, _, err := service.MountPart(ctx, "steam-1", weaponSerial)

		assert.ErrorIs(t, err, services.ErrItemNotOwned)
	})

	t.Run("login gives a part without a record back to its weapon, off", func(t *testing.T) {
		repo := repositories.NewMemoryPlayerRepository()
		service := newService(t, repo)
		player := newPlayer()
		player.Attachments = models.Attachments{{ParentSerial: weaponSerial, ChildSerial: bSerial, Slot: slot}}
		assert.NoError(t, repo.Create(ctx, player))

		logged, err := service.LoginBySteam(ctx, "steam-1")

		assert.NoError(t, err)
		assert.ElementsMatch(t, models.Attachments{
			{ParentSerial: weaponSerial, ChildSerial: bSerial, Slot: slot},
			{ParentSerial: weaponSerial, ChildSerial: aSerial, Slot: slot, Off: true},
		}, logged.Attachments)
		stored, _, _ := repo.Find(ctx, "steam-1")
		assert.Len(t, stored.Attachments, 2, "the adopted record is saved")
	})
}

// Gear and perks keep the old rule: one item per slot, the other is dropped.
func TestAttachmentsOnlyKeepWeaponPartsThatAreReplaced(t *testing.T) {
	gear := models.Attachments{}.Attach(1, 2, models.SlotWearFirst).Attach(1, 3, models.SlotWearFirst)
	assert.Equal(t, models.Attachments{{ParentSerial: 1, ChildSerial: 3, Slot: models.SlotWearFirst}}, gear)

	parts := models.Attachments{}.Attach(1, 2, models.SlotCustomPartFirst).Attach(1, 3, models.SlotCustomPartFirst)
	assert.Equal(t, models.Attachments{
		{ParentSerial: 1, ChildSerial: 2, Slot: models.SlotCustomPartFirst, Off: true},
		{ParentSerial: 1, ChildSerial: 3, Slot: models.SlotCustomPartFirst},
	}, parts)

	again := parts.Attach(1, 2, models.SlotCustomPartFirst)
	assert.ElementsMatch(t, models.Attachments{
		{ParentSerial: 1, ChildSerial: 3, Slot: models.SlotCustomPartFirst, Off: true},
		{ParentSerial: 1, ChildSerial: 2, Slot: models.SlotCustomPartFirst},
	}, again)
}
