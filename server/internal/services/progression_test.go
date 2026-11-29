package services_test

import (
	"context"
	"testing"
	"time"

	"go-service-template/internal/catalog"
	"go-service-template/internal/models"
	"go-service-template/internal/repositories"
	"go-service-template/internal/services"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testSteamID = "76561198000000001"

func freshAccount(t *testing.T) (*services.PlayerService, *repositories.MemoryPlayerRepository, models.Player) {
	t.Helper()
	repo := repositories.NewMemoryPlayerRepository()
	service := newService(t, repo)
	player, err := service.LoginBySteam(context.Background(), testSteamID)
	require.NoError(t, err)
	return service, repo, player
}

func TestGrantMissingPermanentGear(t *testing.T) {
	service, repo, player := freshAccount(t)
	ctx := context.Background()
	// An older inventory may store the purchase row instead of the owned row.
	player.Inventory = append(player.Inventory, models.InventoryItem{Serial: player.NextSerial(), ItemIndex: 21602602, Value: 1})
	require.NoError(t, repo.SaveProgression(ctx, player))
	_, _, err := service.GrantItems(ctx, player.SteamID, []uint32{21404002}) // Grenade Bow (M) rental
	require.NoError(t, err)

	type result struct {
		grant services.Grant
		err   error
	}
	results := make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() {
			_, grant, err := service.GrantMissingPermanentGear(ctx, player.SteamID, catalog.ItemGroupWeapon)
			results <- result{grant, err}
		}()
	}
	grantedWeapons := 0
	for i := 0; i < 2; i++ {
		result := <-results
		require.NoError(t, result.err)
		grantedWeapons += len(result.grant.New)
		for _, item := range result.grant.New {
			assert.False(t, item.IsRental())
			assert.Equal(t, catalog.ItemGroupWeapon, service.Catalog().Items[item.ItemIndex].HighGroup)
		}
	}
	assert.Equal(t, 90, grantedWeapons)

	updated, grant, err := service.GrantMissingPermanentGear(ctx, player.SteamID, catalog.ItemGroupCharacter)
	require.NoError(t, err)
	assert.Len(t, grant.New, 14)
	assert.Equal(t, player.Point, updated.Point)
	assert.Equal(t, player.Cash, updated.Cash)
	owned := make(map[uint32]int)
	for _, item := range updated.Inventory {
		owned[item.ItemIndex]++
	}
	assert.Equal(t, 1, owned[21602602], "existing shop row is still present")
	assert.Zero(t, owned[21602601], "existing permanent item was skipped")
	assert.Equal(t, 1, owned[21404001], "rental is still present")
	assert.Equal(t, 1, owned[21604001], "rental did not block the permanent copy")
	_, repeated, err := service.GrantMissingPermanentGear(ctx, player.SteamID, catalog.ItemGroupWeapon)
	require.NoError(t, err)
	assert.Empty(t, repeated.New)
}

func fixedRoll(t *testing.T, value int) {
	t.Helper()
	saved := services.Roll
	services.Roll = func(int) int { return value }
	t.Cleanup(func() { services.Roll = saved })
}

func TestMatchPay(t *testing.T) {
	exp, point := services.MatchPay(services.MatchOutcome{Kills: 10, Assists: 5, Result: services.MatchLose})
	assert.Equal(t, uint64(services.MatchBaseExp+10*services.MatchExpPerKill+5*services.MatchExpPerAssist), exp)
	assert.Equal(t, uint64(services.MatchBasePoint+10*services.MatchPointPerKill), point)

	winExp, _ := services.MatchPay(services.MatchOutcome{Kills: 10, Assists: 5, Result: services.MatchWin})
	assert.Equal(t, exp*services.MatchWinPercent/100, winExp)

	capped, _ := services.MatchPay(services.MatchOutcome{Kills: 1000})
	limit, _ := services.MatchPay(services.MatchOutcome{Kills: services.MatchMaxKillPay})
	assert.Equal(t, limit, capped, "kills past the cap pay nothing extra")
}

func TestFinishMatchPaysAndLevels(t *testing.T) {
	service, repo, before := freshAccount(t)
	fixedRoll(t, 1) // lands in the first drop row, which pays no item on TAM_Rooftop

	// Level 2 (PVT) starts at 398 exp; a 20-kill win clears it.
	player, grant, err := service.FinishMatch(context.Background(), testSteamID, services.MatchOutcome{
		MapIndex: 515, Result: services.MatchWin, Kills: 20, Deaths: 3, Assists: 2,
	})
	require.NoError(t, err)

	exp, point := services.MatchPay(services.MatchOutcome{Result: services.MatchWin, Kills: 20, Assists: 2})
	assert.Equal(t, exp, player.Exp)
	assert.Equal(t, uint32(1), grant.LevelFrom)
	assert.True(t, grant.LeveledUp())
	assert.GreaterOrEqual(t, player.Level, uint32(2))
	// PVT pays 2000 point and two items on reaching it.
	assert.Equal(t, before.Point+point+2000, player.Point)
	assert.NotEmpty(t, grant.New, "level-up items were granted")

	assert.Equal(t, uint32(1), player.Records.PvP.Games)
	assert.Equal(t, uint32(1), player.Records.PvP.Win)
	assert.Equal(t, uint32(20), player.Records.PvP.Kill)
	assert.Equal(t, uint32(3), player.Records.PvP.Death)
	require.Len(t, player.Records.Maps, 1, "the map got its own record")
	assert.Equal(t, models.MapRecord{Map: 515, Win: 1, Kill: 20, Death: 3}, player.Records.Maps[0])

	stored, _, _ := repo.Find(context.Background(), testSteamID)
	assert.Equal(t, player.Exp, stored.Exp, "progress was saved")
	assert.Equal(t, player.Level, stored.Level)
}

func TestOpenCapsule(t *testing.T) {
	service, _, before := freshAccount(t)
	fixedRoll(t, 1) // first row of table 7000001: grade 1, item 49502002

	res, err := service.OpenCapsule(context.Background(), testSteamID, 71500101)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Grade)
	assert.Equal(t, uint32(49502002), res.Grant.FirstItem)
	assert.Equal(t, models.WalletPoint, res.Wallet)
	assert.Equal(t, before.Point-1250, res.Player.Point)

	_, err = service.OpenCapsule(context.Background(), testSteamID, 1)
	assert.ErrorIs(t, err, services.ErrCapsuleUnknown)
}

func TestOpenCapsuleWeights(t *testing.T) {
	service, _, _ := freshAccount(t)
	fixedRoll(t, 220*100+1) // one past grade 1's weight of 220 (x100 internally) -> grade 2
	res, err := service.OpenCapsule(context.Background(), testSteamID, 71500101)
	require.NoError(t, err)
	assert.Equal(t, 2, res.Grade)
}

func TestClaimAttendanceOncePerDay(t *testing.T) {
	service, _, _ := freshAccount(t)
	ctx := context.Background()

	player, grant, err := service.ClaimAttendance(ctx, testSteamID, 20261117)
	require.NoError(t, err)
	assert.Equal(t, uint16(1), player.Progress.AttendanceCount)
	assert.NotZero(t, grant.FirstItem)

	_, _, err = service.ClaimAttendance(ctx, testSteamID, 20261117)
	assert.ErrorIs(t, err, services.ErrAttendanceClaimed)

	player, _, err = service.ClaimAttendance(ctx, testSteamID, 20261118)
	require.NoError(t, err)
	assert.Equal(t, uint16(2), player.Progress.AttendanceCount)
}

func TestClearMissionOnce(t *testing.T) {
	service, _, _ := freshAccount(t)
	ctx := context.Background()

	_, err := service.StartMission(ctx, testSteamID, 500210101)
	require.NoError(t, err)
	player, grant, err := service.ClearMission(ctx, testSteamID, 500210101)
	require.NoError(t, err)
	assert.True(t, player.Progress.MissionCleared(500210101))
	assert.Empty(t, player.Progress.StartedMissions)
	assert.Equal(t, uint32(49501802), grant.FirstItem)

	_, _, err = service.ClearMission(ctx, testSteamID, 500210101)
	assert.ErrorIs(t, err, services.ErrMissionCleared)
	_, _, err = service.ClearMission(ctx, testSteamID, 1)
	assert.ErrorIs(t, err, services.ErrMissionUnknown)
}

func TestEquippedItemsCannotBeThrownAway(t *testing.T) {
	service, _, player := freshAccount(t)
	equipped := player.Loadout[0].Serial

	_, err := service.DeleteItem(context.Background(), testSteamID, equipped)
	assert.ErrorIs(t, err, services.ErrItemInUse)
}

func TestRank(t *testing.T) {
	service, _, player := freshAccount(t)
	rank, total, err := service.Rank(context.Background(), player)
	require.NoError(t, err)
	assert.Equal(t, uint32(1), rank)
	assert.Equal(t, uint32(1), total)
}

func TestGiftDelivery(t *testing.T) {
	repo := repositories.NewMemoryPlayerRepository()
	players := newService(t, repo)
	ctx := context.Background()
	sender, err := players.LoginBySteam(ctx, "76561198000000001")
	require.NoError(t, err)
	receiver, err := players.LoginBySteam(ctx, "76561198000000002")
	require.NoError(t, err)

	mail := services.NewMailService(repositories.NewMemoryMailRepository(), players)

	letter, to, err := mail.Send(ctx, sender, receiver.Name, "hi", "good game")
	require.NoError(t, err)
	assert.Equal(t, receiver.SteamID, to.SteamID)
	unread, _, _ := mail.Unread(ctx, receiver.SteamID)
	assert.Equal(t, 1, unread)
	require.NoError(t, mail.MarkRead(ctx, receiver.SteamID, letter.ID))
	unread, _, _ = mail.Unread(ctx, receiver.SteamID)
	assert.Equal(t, 0, unread)

	_, _, err = mail.Send(ctx, sender, sender.Name, "me", "self")
	assert.ErrorIs(t, err, services.ErrMailToSelf)

	// Gifts are cash-shop items; find one the starting cash covers.
	giftItem := uint32(0)
	for index, def := range players.Catalog().Items {
		if def.CanGift && def.IsSell && def.CashPrice > 0 && def.CashPrice <= sender.Cash {
			giftItem = index
			break
		}
	}
	require.NotZero(t, giftItem, "catalog has a giftable item")
	gift, _, charged, wallet, err := mail.SendGift(ctx, sender, receiver.Name, "enjoy", giftItem)
	require.NoError(t, err)
	assert.Equal(t, models.WalletCash, wallet)
	assert.Less(t, charged.Cash, sender.Cash)

	_, grant, err := mail.Receive(ctx, receiver.SteamID, gift.ID)
	require.NoError(t, err)
	assert.Equal(t, giftItem, grant.FirstItem)
	_, _, err = mail.Receive(ctx, receiver.SteamID, gift.ID)
	assert.ErrorIs(t, err, services.ErrGiftReceived)
}

func TestChallengePhasePaysMedal(t *testing.T) {
	service, repo, before := freshAccount(t)
	fixedRoll(t, 1)

	// Marksman I is 100 player kills.
	player, grant, err := service.FinishMatch(context.Background(), testSteamID, services.MatchOutcome{
		MapIndex: 515, Result: services.MatchLose, Kills: 100,
	})
	require.NoError(t, err)
	// Rooftop is Team Deathmatch, so Deathmatch Ace I (50 kills there) clears too.
	require.Len(t, grant.Challenges, 2)
	clear := grant.Challenges[0]
	assert.Equal(t, uint32(1007), grant.Challenges[1].Index)
	assert.Equal(t, uint32(1001), clear.Index)
	assert.Equal(t, uint8(1), clear.Phase)
	assert.Equal(t, uint16(11), clear.Medal)
	assert.Contains(t, player.Progress.Medals, uint16(11))

	_, matchPoint := services.MatchPay(services.MatchOutcome{Kills: 100})
	assert.GreaterOrEqual(t, player.Point, before.Point+matchPoint+clear.Point+grant.Challenges[1].Point)

	state := player.Progress.ChallengeOf(1001)
	assert.Equal(t, uint32(100), state.Count)
	veteran := player.Progress.ChallengeOf(1003)
	assert.Equal(t, uint32(1), veteran.Count, "every finished match counts")

	stored, _, _ := repo.Find(context.Background(), testSteamID)
	assert.Equal(t, uint8(1), stored.Progress.ChallengeOf(1001).Phase, "progress was saved")

	// The same phase never pays twice.
	_, grant, err = service.FinishMatch(context.Background(), testSteamID, services.MatchOutcome{MapIndex: 515, Kills: 1})
	require.NoError(t, err)
	assert.Empty(t, grant.Challenges)
}

func TestPvEContributionPays(t *testing.T) {
	plain, _ := services.MatchPay(services.MatchOutcome{PvE: true})
	withAI, _ := services.MatchPay(services.MatchOutcome{PvE: true, AIKills: 30, Contribution: 300})
	assert.Equal(t, plain+300, withAI)
}

func TestPvETicket(t *testing.T) {
	service, _, _ := freshAccount(t)
	ctx := context.Background()
	ok, err := service.HasPvETicket(ctx, testSteamID)
	require.NoError(t, err)
	assert.False(t, ok)
	_, _, err = service.SpendPvETicket(ctx, testSteamID)
	assert.ErrorIs(t, err, services.ErrNoTicket)

	_, _, err = service.GrantItems(ctx, testSteamID, []uint32{43510705}) // Operation Plan x3
	require.NoError(t, err)
	_, spent, err := service.SpendPvETicket(ctx, testSteamID)
	require.NoError(t, err)
	assert.False(t, spent.UsedUp)
	assert.Equal(t, uint32(2), spent.Remaining.Value)
}

// The client counts chips, tickets and crafting plans by the family's
// "_Count_NoItem" index, so shop packs must stack there.
func TestChipPacksStackUnderBaseItem(t *testing.T) {
	service, _, _ := freshAccount(t)
	ctx := context.Background()
	_, err := service.GiveCurrency(ctx, testSteamID, 0, 10000)
	require.NoError(t, err)

	one, err := service.Buy(ctx, testSteamID, 45500102) // Capsule Chip x1
	require.NoError(t, err)
	assert.Equal(t, uint32(45500101), one.Item.ItemIndex)
	five, err := service.Buy(ctx, testSteamID, 45500103) // Capsule Chip x5
	require.NoError(t, err)
	assert.Equal(t, one.Item.Serial, five.Item.Serial, "packs share one stack")
	assert.Equal(t, uint32(6), five.Item.Value)

	res, err := service.OpenCapsule(ctx, testSteamID, 73500101) // a chip capsule
	require.NoError(t, err)
	require.NotNil(t, res.Spent)
	assert.Equal(t, uint32(5), res.Spent.Remaining.Value)
}

func TestLoginRestacksOldPacks(t *testing.T) {
	repo := repositories.NewMemoryPlayerRepository()
	service := newService(t, repo)
	ctx := context.Background()
	player, err := service.LoginBySteam(ctx, testSteamID)
	require.NoError(t, err)
	player.Inventory = append(player.Inventory,
		models.InventoryItem{Serial: 40, ItemIndex: 45500103, Value: 6, State: 1, ItemType: 45},
		models.InventoryItem{Serial: 41, ItemIndex: 45500102, Value: 2, State: 1, ItemType: 45},
	)
	player.Loadout = player.Loadout.Equip(45, 41)
	_, err = repo.CommitInventory(ctx, testSteamID, player.Inventory, models.WalletNone, 0)
	require.NoError(t, err)
	require.NoError(t, repo.SaveLoadout(ctx, testSteamID, player.Loadout))

	player, err = service.LoginBySteam(ctx, testSteamID)
	require.NoError(t, err)
	chips, ok := player.ItemByIndex(45500101)
	require.True(t, ok)
	assert.Equal(t, uint16(40), chips.Serial)
	assert.Equal(t, uint32(8), chips.Value)
	_, stale := player.Item(41)
	assert.False(t, stale)
	for _, e := range player.Loadout {
		assert.NotEqual(t, uint16(41), e.Serial, "loadout follows the merged stack")
	}
	stored, _, _ := repo.Find(ctx, testSteamID)
	_, ok = stored.ItemByIndex(45500101)
	assert.True(t, ok, "restack was saved")
}

// Psionics, weapons and characters are owned under their base row too: the
// client's Perk.csv and PartLinkTable.csv only list base rows.
func TestShopRowsOwnedAsBaseItem(t *testing.T) {
	service, _, _ := freshAccount(t)
	ctx := context.Background()
	_, err := service.GiveCurrency(ctx, testSteamID, 100000, 100000)
	require.NoError(t, err)

	perk, err := service.Buy(ctx, testSteamID, 81402102) // Bottled Rage, 24h
	require.NoError(t, err)
	assert.Equal(t, uint32(81402101), perk.Item.ItemIndex)
	again, err := service.Buy(ctx, testSteamID, 81402102)
	require.NoError(t, err)
	assert.Equal(t, perk.Item.Serial, again.Item.Serial, "renting again extends the same psionic")
	assert.True(t, again.Item.ExpiresAt.After(perk.Item.ExpiresAt))

	gun, err := service.Buy(ctx, testSteamID, 21605602) // M4A1 Amazon, permanent
	require.NoError(t, err)
	assert.Equal(t, uint32(21605601), gun.Item.ItemIndex)
}

func TestRestackKeepsWeaponsApartAndAddsRentalTime(t *testing.T) {
	now := time.Now().UTC()
	c := newService(t, repositories.NewMemoryPlayerRepository()).Catalog()
	p := models.Player{
		Inventory: []models.InventoryItem{
			{Serial: 1, ItemIndex: 21607302, Value: 1, ItemType: 21}, // M40A3 Bloody permanent
			{Serial: 2, ItemIndex: 21607302, Value: 1, ItemType: 21},
			{Serial: 3, ItemIndex: 81402102, Value: 1, ItemType: 81, ExpiresAt: now.Add(time.Hour)},
			{Serial: 4, ItemIndex: 81402103, Value: 1, ItemType: 81, ExpiresAt: now.Add(2 * time.Hour)},
		},
		Attachments: models.Attachments{{ParentSerial: 9, ChildSerial: 4, Slot: models.SlotPerkFirst}},
	}
	require.True(t, p.Restack(c.StackIndex, c.Stackable, now))
	require.Len(t, p.Inventory, 3, "two permanent guns stay two items; the psionic rentals merge")
	assert.Equal(t, uint32(21607301), p.Inventory[0].ItemIndex)
	assert.Equal(t, uint32(21607301), p.Inventory[1].ItemIndex)
	perk := p.Inventory[2]
	assert.Equal(t, uint32(81402101), perk.ItemIndex)
	assert.WithinDuration(t, now.Add(3*time.Hour), perk.ExpiresAt, time.Second)
	assert.Equal(t, uint16(3), p.Attachments[0].ChildSerial, "the mounted psionic follows the merge")
	assert.False(t, p.Restack(c.StackIndex, c.Stackable, now), "a second pass changes nothing")
}

func TestPerkSlots(t *testing.T) {
	service, _, start := freshAccount(t)
	ctx := context.Background()
	_, err := service.GiveCurrency(ctx, testSteamID, 100000, 100000)
	require.NoError(t, err)
	rage, err := service.Buy(ctx, testSteamID, 81402102)
	require.NoError(t, err)
	frag, err := service.Buy(ctx, testSteamID, 81402702)
	require.NoError(t, err)
	var benedict models.InventoryItem // starter A.T.C. character, 1 psionic slot
	for _, item := range start.Inventory {
		if item.ItemIndex == 11100101 {
			benedict = item
		}
	}
	require.NotZero(t, benedict.Serial)

	player, _, err := service.AttachPerk(ctx, testSteamID, benedict.Serial, models.SlotPerkFirst, rage.Item.Serial)
	require.NoError(t, err)
	assert.Contains(t, player.Attachments, models.AttachedItem{ParentSerial: benedict.Serial, ChildSerial: rage.Item.Serial, Slot: models.SlotPerkFirst})

	_, _, err = service.AttachPerk(ctx, testSteamID, benedict.Serial, models.SlotPerkFirst+1, frag.Item.Serial)
	assert.ErrorIs(t, err, services.ErrPerkSlotLocked, "Benedict has one slot")

	player, _, err = service.AttachPerk(ctx, testSteamID, benedict.Serial, models.SlotPerkFirst, frag.Item.Serial)
	require.NoError(t, err)
	assert.Len(t, player.Attachments.GearAndPerks(), 1, "the new psionic replaced the old one")

	player, perk, err := service.DetachPerk(ctx, testSteamID, benedict.Serial, models.SlotPerkFirst)
	require.NoError(t, err)
	assert.Equal(t, frag.Item.Serial, perk.Serial)
	assert.Empty(t, player.Attachments.GearAndPerks())
}

func TestPartFitUsesBaseRows(t *testing.T) {
	c := newService(t, repositories.NewMemoryPlayerRepository()).Catalog()
	for weapon, parts := range c.PartsFor {
		for part := range parts {
			for index, def := range c.Items {
				if def.RepresentIndex == part && index != part && def.IsSell {
					assert.True(t, c.Accepts(weapon, index), "shop row %d of part %d fits weapon %d", index, part, weapon)
					return
				}
			}
		}
	}
	t.Fatal("no part has a shop row")
}

func TestCapsuleNamesItsRewardRow(t *testing.T) {
	service, _, _ := freshAccount(t)
	fixedRoll(t, 1)
	res, err := service.OpenCapsule(context.Background(), testSteamID, 71500101)
	require.NoError(t, err)
	assert.Equal(t, service.Catalog().Capsules[71500101].RewardIndex, res.RewardIndex)
}

func TestExpiredBansAreLifted(t *testing.T) {
	service, repo, _ := freshAccount(t)
	ctx := context.Background()
	start := time.Now()
	require.NoError(t, repo.SetBan(ctx, testSteamID, &models.Ban{Reason: "griefing", At: start, Until: start.Add(48 * time.Hour)}))

	lifted, err := service.LiftExpiredBans(ctx, start.Add(24*time.Hour))
	require.NoError(t, err)
	assert.Empty(t, lifted, "a running ban stays")

	lifted, err = service.LiftExpiredBans(ctx, start.Add(49*time.Hour))
	require.NoError(t, err)
	require.Len(t, lifted, 1)
	player, _, _ := repo.Find(ctx, testSteamID)
	assert.False(t, player.Banned)
	assert.Nil(t, player.BanInfo)

	require.NoError(t, repo.SetBan(ctx, testSteamID, &models.Ban{Reason: "cheating", At: start}))
	lifted, _ = service.LiftExpiredBans(ctx, start.Add(1000*24*time.Hour))
	assert.Empty(t, lifted, "a permanent ban never runs out")
}

func TestAddHitsAccumulates(t *testing.T) {
	service, _, _ := freshAccount(t)
	_, err := service.AddHits(context.Background(), testSteamID, models.HitRecord{Head: 3, Body: 10, Miss: 40})
	require.NoError(t, err)
	player, err := service.AddHits(context.Background(), testSteamID, models.HitRecord{Head: 1, Legs: 2})
	require.NoError(t, err)
	assert.Equal(t, models.HitRecord{Head: 4, Body: 10, Legs: 2, Miss: 40}, player.Records.Hit, "no total reported: the saved one stays")
	player, err = service.AddHits(context.Background(), testSteamID, models.HitRecord{Head: 2, Miss: 41})
	require.NoError(t, err)
	assert.Equal(t, models.HitRecord{Head: 6, Body: 10, Legs: 2, Miss: 41}, player.Records.Hit, "the fifth counter is a running total, not added")
}

func TestDurabilityItemsStartFull(t *testing.T) {
	service, _, _ := freshAccount(t)
	player, _, err := service.GrantItems(context.Background(), testSteamID, []uint32{21200102}) // 1_AR_M4, Durability 172800
	require.NoError(t, err)
	found := false
	for _, item := range player.Inventory {
		if item.ItemIndex == 21200101 || item.ItemIndex == 21200102 {
			found = true
			assert.Equal(t, uint32(172800), item.Value, "durability shown by the client")
		}
	}
	assert.True(t, found)
}
