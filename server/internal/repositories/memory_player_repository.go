package repositories

import (
	"context"
	"strings"
	"sync"
	"time"

	"go-service-template/internal/models"
)

type MemoryPlayerRepository struct {
	mu      sync.Mutex
	players map[string]models.Player
}

func NewMemoryPlayerRepository() *MemoryPlayerRepository {
	return &MemoryPlayerRepository{players: make(map[string]models.Player)}
}

func (r *MemoryPlayerRepository) Find(_ context.Context, steamID string) (models.Player, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	player, ok := r.players[steamID]
	return player, ok, nil
}

func (r *MemoryPlayerRepository) FindMany(_ context.Context, steamIDs []string) (map[string]models.Player, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	found := make(map[string]models.Player, len(steamIDs))
	for _, steamID := range steamIDs {
		if player, ok := r.players[steamID]; ok {
			found[steamID] = player
		}
	}
	return found, nil
}

func (r *MemoryPlayerRepository) Create(_ context.Context, player models.Player) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.players[player.SteamID]; ok {
		return ErrAlreadyExists
	}
	if r.nameTakenLocked(player.Name, player.SteamID) {
		return ErrNameTaken
	}
	r.players[player.SteamID] = player
	return nil
}

func (r *MemoryPlayerRepository) Touch(_ context.Context, steamID string, at time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if player, ok := r.players[steamID]; ok {
		player.LastLogin = at
		r.players[steamID] = player
	}
	return nil
}

func (r *MemoryPlayerRepository) SaveLoadout(_ context.Context, steamID string, loadout models.Loadout) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if player, ok := r.players[steamID]; ok {
		player.Loadout = loadout
		r.players[steamID] = player
	}
	return nil
}

func (r *MemoryPlayerRepository) SaveAttachments(_ context.Context, steamID string, attachments models.Attachments) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if player, ok := r.players[steamID]; ok {
		player.Attachments = attachments
		r.players[steamID] = player
	}
	return nil
}

func (r *MemoryPlayerRepository) FindByName(_ context.Context, name string) (models.Player, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, player := range r.players {
		if strings.EqualFold(player.Name, name) {
			return player, true, nil
		}
	}
	return models.Player{}, false, nil
}

func (r *MemoryPlayerRepository) SaveSocial(_ context.Context, steamID string, friends []models.Friend, requests []models.FriendRequest) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if player, ok := r.players[steamID]; ok {
		player.Friends = friends
		player.FriendRequests = requests
		r.players[steamID] = player
	}
	return nil
}

func (r *MemoryPlayerRepository) SetName(_ context.Context, steamID, name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.nameTakenLocked(name, steamID) {
		return ErrNameTaken
	}
	if player, ok := r.players[steamID]; ok {
		player.Name = name
		r.players[steamID] = player
	}
	return nil
}

// nameTakenLocked reports whether another account holds name (ignoring case).
func (r *MemoryPlayerRepository) nameTakenLocked(name, steamID string) bool {
	for id, player := range r.players {
		if id != steamID && name != "" && strings.EqualFold(player.Name, name) {
			return true
		}
	}
	return false
}

func (r *MemoryPlayerRepository) SetClanName(_ context.Context, steamID, clanName string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if player, ok := r.players[steamID]; ok {
		player.ClanName = clanName
		r.players[steamID] = player
	}
	return nil
}

func (r *MemoryPlayerRepository) CommitInventory(_ context.Context, steamID string, inventory []models.InventoryItem, wallet models.Wallet, price uint64) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	player, ok := r.players[steamID]
	if !ok {
		return false, nil
	}
	if price > 0 && player.Balance(wallet) < price {
		return false, nil
	}
	player.Debit(wallet, price)
	player.Inventory = inventory
	r.players[steamID] = player
	return true, nil
}

func (r *MemoryPlayerRepository) AppendPermanentItems(_ context.Context, steamID string, items []models.InventoryItem) (models.Player, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	player, ok := r.players[steamID]
	if !ok {
		return models.Player{}, false, nil
	}
	for _, owned := range player.Inventory {
		for _, item := range items {
			if owned.Serial == item.Serial || (owned.ItemIndex == item.ItemIndex && !owned.IsRental()) {
				return models.Player{}, false, nil
			}
		}
	}
	player.Inventory = append(append([]models.InventoryItem(nil), player.Inventory...), items...)
	r.players[steamID] = player
	return player, true, nil
}

func (r *MemoryPlayerRepository) SaveProgression(_ context.Context, player models.Player) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	stored, ok := r.players[player.SteamID]
	if !ok {
		return nil
	}
	stored.Exp, stored.Level = player.Exp, player.Level
	stored.Point, stored.Cash = player.Point, player.Cash
	stored.Inventory = player.Inventory
	stored.Records = player.Records
	stored.Progress = player.Progress
	r.players[player.SteamID] = stored
	return nil
}

func (r *MemoryPlayerRepository) SetSilenced(_ context.Context, steamID string, silenced bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if player, ok := r.players[steamID]; ok {
		player.Silenced = silenced
		r.players[steamID] = player
	}
	return nil
}

func (r *MemoryPlayerRepository) RankByExp(_ context.Context, exp uint64) (int64, int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ahead int64
	for _, player := range r.players {
		if player.Exp > exp {
			ahead++
		}
	}
	return ahead, int64(len(r.players)), nil
}

func (r *MemoryPlayerRepository) Banned(_ context.Context) ([]models.Player, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []models.Player
	for _, player := range r.players {
		if player.Banned {
			out = append(out, models.Player{SteamID: player.SteamID, Name: player.Name, Banned: true, BanInfo: player.BanInfo})
		}
	}
	return out, nil
}

func (r *MemoryPlayerRepository) LiftExpiredBan(_ context.Context, steamID string, now time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	player, ok := r.players[steamID]
	if !ok || !player.Banned || !player.BanExpired(now) {
		return false, nil
	}
	player.Banned, player.BanInfo = false, nil
	r.players[steamID] = player
	return true, nil
}

func (r *MemoryPlayerRepository) SetBan(_ context.Context, steamID string, ban *models.Ban) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if player, ok := r.players[steamID]; ok {
		player.Banned = ban != nil
		player.BanInfo = ban
		r.players[steamID] = player
	}
	return nil
}

func (r *MemoryPlayerRepository) SetRankState(_ context.Context, steamID string, state models.RankState) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if player, ok := r.players[steamID]; ok {
		player.RankState = state
		r.players[steamID] = player
	}
	return nil
}
