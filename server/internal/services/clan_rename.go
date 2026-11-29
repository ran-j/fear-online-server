package services

import (
	"context"
	"errors"
	"strings"

	"go-service-template/internal/models"
)

var ErrClanNameTaken = errors.New("clan name already taken")

// Rename gives the actor's clan a new name. Only the master may do it. A clan
// is stored under its name, so the record is re-created under the new key and
// every member's account is pointed at it.
func (s *ClanService) Rename(ctx context.Context, actor models.Player, name string) (models.Clan, error) {
	name = strings.TrimSpace(name)
	clan, member, err := s.actorClan(ctx, actor)
	if err != nil {
		return models.Clan{}, err
	}
	if member.Rank != models.ClanRankMaster {
		return models.Clan{}, ErrNotAllowed
	}
	if name == "" || strings.EqualFold(name, clan.Name) {
		return models.Clan{}, ErrClanNameTaken
	}
	available, err := s.NameAvailable(ctx, name)
	if err != nil {
		return models.Clan{}, err
	}
	if !available {
		return models.Clan{}, ErrClanNameTaken
	}

	old := clan.Name
	clan.Name = name
	if err := s.clans.Create(ctx, clan); err != nil {
		return models.Clan{}, err
	}
	for _, enrolled := range clan.Members {
		if err := s.players.SetClanName(ctx, enrolled.SteamID, name); err != nil {
			return models.Clan{}, err
		}
	}
	if err := s.clans.Delete(ctx, old); err != nil {
		return models.Clan{}, err
	}
	return clan, nil
}

// SearchByMaster finds the clan led by the player with exactly this name.
func (s *ClanService) SearchByMaster(ctx context.Context, masterName string) ([]models.Clan, error) {
	master, found, err := s.players.FindByName(ctx, strings.TrimSpace(masterName))
	if err != nil || !found || master.ClanName == "" {
		return nil, err
	}
	clan, found, err := s.clans.Find(ctx, master.ClanName)
	if err != nil || !found || clan.Master != master.SteamID {
		return nil, err
	}
	return []models.Clan{clan}, nil
}
