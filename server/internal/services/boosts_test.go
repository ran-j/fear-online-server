package services_test

import (
	"context"
	"testing"
	"time"

	"go-service-template/internal/models"
	"go-service-template/internal/repositories"
	"go-service-template/internal/services"
)

// Catalog items used: 42400102 "EXP Up 30_Period_24" (FunctionIndex 202,
// ExpUp 30%), 32400101 "GEAR_Goggle_01" (FunctionIndex 204, ExpUp 3%),
// 42400602-ish point boosters are covered by the same code path.
const (
	expUp30Booster = 42400102
	expGoggles     = 32400101
)

func TestMatchBoost(t *testing.T) {
	service := newService(t, repositories.NewMemoryPlayerRepository())
	now := time.Now()
	character := uint16(1)
	player := models.Player{
		Inventory: []models.InventoryItem{
			{Serial: character, ItemIndex: 11100101},
			{Serial: 2, ItemIndex: expUp30Booster, ExpiresAt: now.Add(time.Hour)},
			{Serial: 3, ItemIndex: expGoggles, ExpiresAt: now.Add(time.Hour)},
		},
		Loadout:     models.Loadout{{Slot: models.SlotCharacterTF, Serial: character}},
		Attachments: models.Attachments{{ParentSerial: character, ChildSerial: 3, Slot: models.SlotWearFirst + 1}},
	}

	if b := service.MatchBoost(player, player.CharacterSerialForTeam(1), now); b.Exp != 33 || b.Point != 0 {
		t.Fatalf("booster + worn goggles = %+v, want exp 33", b)
	}
	// The goggles only count on the character worn in the match.
	if b := service.MatchBoost(player, 0, now); b.Exp != 30 {
		t.Fatalf("without the character = %+v, want exp 30", b)
	}
	// An expired booster does nothing.
	player.Inventory[1].ExpiresAt = now.Add(-time.Minute)
	if b := service.MatchBoost(player, character, now); b.Exp != 3 {
		t.Fatalf("expired booster = %+v, want exp 3", b)
	}
}

func TestFinishMatchPaysBoosters(t *testing.T) {
	repo := repositories.NewMemoryPlayerRepository()
	service := newService(t, repo)
	ctx := context.Background()
	plain, _ := service.LoginBySteam(ctx, "76561198000000010")
	boosted, _ := service.LoginBySteam(ctx, "76561198000000011")
	if _, _, err := service.GrantItems(ctx, boosted.SteamID, []uint32{expUp30Booster}); err != nil {
		t.Fatal(err)
	}
	outcome := services.MatchOutcome{MapIndex: 515, Kills: 5, Result: services.MatchWin, Team: 1}
	_, a, err := service.FinishMatch(ctx, plain.SteamID, outcome)
	if err != nil {
		t.Fatal(err)
	}
	_, b, err := service.FinishMatch(ctx, boosted.SteamID, outcome)
	if err != nil {
		t.Fatal(err)
	}
	if b.Boost.Exp != 30 || b.Exp != a.Exp+a.Exp*30/100 || b.Point != a.Point {
		t.Fatalf("plain %d exp / %d point, boosted %d exp / %d point (%+v)", a.Exp, a.Point, b.Exp, b.Point, b.Boost)
	}
}

func TestUsingPointAndResetItems(t *testing.T) {
	repo := repositories.NewMemoryPlayerRepository()
	service := newService(t, repo)
	ctx := context.Background()
	p, _ := service.LoginBySteam(ctx, "76561198000000030")
	start := p.Point
	if _, _, err := service.FinishMatch(ctx, p.SteamID, services.MatchOutcome{MapIndex: 515, Kills: 3, Deaths: 2, Result: services.MatchWin}); err != nil {
		t.Fatal(err)
	}
	// Point_Item_10000, K/D Reset_Count_1, Record Reset_Count_1
	p, g, err := service.GrantItems(ctx, p.SteamID, []uint32{42501101, 44510402, 44510102})
	if err != nil {
		t.Fatal(err)
	}
	before := p.Point
	for _, item := range g.New {
		if p, _, err = service.UseItem(ctx, p.SteamID, item.Serial); err != nil {
			t.Fatal(err)
		}
	}
	if p.Point != before+10000 || before <= start {
		t.Fatalf("points %d -> %d", before, p.Point)
	}
	if r := p.Records.PvP; r.Kill != 0 || r.Death != 0 || r.Win != 0 || r.Games != 0 {
		t.Fatalf("record after resets = %+v", r)
	}
}
