package services_test

import (
	"context"
	"strings"
	"testing"

	"go-service-template/internal/models"
	"go-service-template/internal/repositories"
	"go-service-template/internal/services"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewAccountsGetDistinctDefaultNames(t *testing.T) {
	repo := repositories.NewMemoryPlayerRepository()
	service := newService(t, repo)
	ctx := context.Background()

	// Same last five digits (12345), different accounts.
	first, err := service.LoginBySteam(ctx, "76561198000012345")
	require.NoError(t, err)
	second, err := service.LoginBySteam(ctx, "76561198000912345")
	require.NoError(t, err)
	third, err := service.LoginBySteam(ctx, "76561198001912345")
	require.NoError(t, err)

	assert.Equal(t, "Player12345", first.Name)
	assert.Equal(t, "Player912345", second.Name)
	assert.Equal(t, "Player1912345", third.Name)

	again, err := service.LoginBySteam(ctx, "76561198000912345")
	require.NoError(t, err)
	assert.Equal(t, "Player912345", again.Name, "an existing account keeps its name")
}

func TestRenameRejectsANameTakenInAnyCase(t *testing.T) {
	repo := repositories.NewMemoryPlayerRepository()
	service := newService(t, repo)
	ctx := context.Background()
	_, err := service.LoginBySteam(ctx, "76561198000000001")
	require.NoError(t, err)
	_, err = service.LoginBySteam(ctx, "76561198000000002")
	require.NoError(t, err)

	_, err = service.Rename(ctx, "76561198000000001", "Raven")
	require.NoError(t, err)
	_, err = service.Rename(ctx, "76561198000000002", "rAVEN")
	assert.ErrorIs(t, err, services.ErrNameTaken)

	found, ok, err := service.FindByName(ctx, "RAVEN")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "76561198000000001", found.SteamID)

	_, err = service.Rename(ctx, "76561198000000001", "raven")
	assert.NoError(t, err, "changing the case of your own name is fine")
}

func TestXMasCapsuleCostsTenChristmasDolls(t *testing.T) {
	repo := repositories.NewMemoryPlayerRepository()
	service := newService(t, repo)
	ctx := context.Background()
	const steamID = "76561198000000088"
	_, err := service.LoginBySteam(ctx, steamID)
	require.NoError(t, err)

	bought, err := service.Buy(ctx, steamID, 48500308) // Christmas Doll x100
	require.NoError(t, err)
	require.EqualValues(t, 100, bought.Item.Value)

	opened, err := service.OpenCapsule(ctx, steamID, 74500701) // X-Mas AK47 capsule
	require.NoError(t, err)
	require.NotNil(t, opened.Spent)
	assert.EqualValues(t, 90, opened.Spent.Remaining.Value)
	assert.Equal(t, bought.Item.Serial, opened.Spent.Serial)
}

func TestRareCapsulePrizesDropMoreOften(t *testing.T) {
	service := newService(t, repositories.NewMemoryPlayerRepository())
	const skull = 73500201 // M40A3 Skull capsule: permanent skin is 0.92% stock
	table, stock := service.CapsuleOdds(skull)
	require.NotEmpty(t, table)
	service.SetCapsuleOdds(4, 2)
	_, scaled := service.CapsuleOdds(skull)
	sum := 0.0
	for i := range table {
		sum += scaled[i]
		if stock[i] < 0.02 {
			assert.Greater(t, scaled[i], stock[i]*3, "rare row %d drops about 4x as often", table[i].Grade)
		} else {
			assert.Less(t, scaled[i], stock[i], "common row %d gives up the difference", table[i].Grade)
		}
	}
	assert.InDelta(t, 1.0, sum, 1e-9)
}

func TestClanTextNeedsAManager(t *testing.T) {
	ctx := context.Background()
	players := repositories.NewMemoryPlayerRepository()
	master := models.Player{SteamID: "1", Name: "Boss", ClanName: "crew"}
	member := models.Player{SteamID: "2", Name: "Grunt", ClanName: "crew"}
	require.NoError(t, players.Create(ctx, master))
	require.NoError(t, players.Create(ctx, member))
	repo := repositories.NewMemoryClanRepository()
	clans := services.NewClanService(repo, players)
	require.NoError(t, repo.Create(ctx, models.Clan{Name: "crew", Master: "1", Members: []models.ClanMember{
		{MemberID: 1, SteamID: "1", Name: "Boss", Rank: models.ClanRankMaster},
		{MemberID: 2, SteamID: "2", Name: "Grunt", Rank: models.ClanRankMember},
	}}))

	clan, err := clans.UpdateText(ctx, master, "notice", "Scrim at 9")
	require.NoError(t, err)
	assert.Equal(t, "Scrim at 9", clan.Notice)
	stored, _, _ := repo.Find(ctx, "crew")
	assert.Equal(t, "Scrim at 9", stored.Notice)

	_, err = clans.UpdateText(ctx, member, "intro", "hi")
	assert.ErrorIs(t, err, services.ErrNotAllowed)
	_, err = clans.UpdateText(ctx, master, "intro", strings.Repeat("x", 301))
	assert.ErrorIs(t, err, services.ErrClanTextTooLong)
}
