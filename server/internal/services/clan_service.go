package services

import (
	"context"
	"errors"
	"sort"
	"time"
	"unicode/utf8"

	"go-service-template/internal/models"
	"go-service-template/internal/repositories"
)

var (
	ErrClanNotFound  = errors.New("clan not found")
	ErrAlreadyMember = errors.New("already a member of this clan")
	ErrAlreadyInClan = errors.New("already in a clan")
)

type ClanService struct {
	clans   repositories.ClanRepository
	players repositories.PlayerRepository
}

func NewClanService(clans repositories.ClanRepository, players repositories.PlayerRepository) *ClanService {
	return &ClanService{clans: clans, players: players}
}

func (s *ClanService) NameAvailable(ctx context.Context, name string) (bool, error) {
	_, found, err := s.clans.Find(ctx, name)
	if err != nil {
		return false, err
	}
	return !found, nil
}

func (s *ClanService) PendingApplication(ctx context.Context, steamID string) (models.Clan, bool, error) {
	return s.clans.FindByApplicant(ctx, steamID)
}

func (s *ClanService) MarkAvailable(ctx context.Context, actor models.Player, mark [3]int32) (bool, error) {
	_, taken, err := s.clans.FindByMark(ctx, mark, actor.ClanName)
	if err != nil {
		return false, err
	}
	return !taken, nil
}

func (s *ClanService) ChangeMark(ctx context.Context, actor models.Player, mark [3]int32, markExtra uint16) (models.Clan, error) {
	clan, member, err := s.actorClan(ctx, actor)
	if err != nil {
		return models.Clan{}, err
	}
	if member.Rank != models.ClanRankMaster {
		return models.Clan{}, ErrNotAllowed
	}

	if _, taken, err := s.clans.FindByMark(ctx, mark, clan.Name); err != nil {
		return models.Clan{}, err
	} else if taken {
		return models.Clan{}, ErrMarkTaken
	}

	if err := s.clans.SaveMark(ctx, clan.Name, mark, markExtra); err != nil {
		return models.Clan{}, err
	}
	clan.Mark = mark
	clan.MarkExtra = markExtra
	return clan, nil
}

func (s *ClanService) Search(ctx context.Context, name string) ([]models.Clan, error) {
	return s.clans.SearchByName(ctx, name, 50)
}

// Current is the clan search page's default list: up to 50 clans, most wins
// first.
func (s *ClanService) Current(ctx context.Context) ([]models.Clan, error) {
	clans, err := s.clans.SearchByName(ctx, "", 50)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(clans, func(i, j int) bool { return clans[i].Records.Win > clans[j].Records.Win })
	return clans, nil
}

func (s *ClanService) Find(ctx context.Context, name string) (models.Clan, bool, error) {
	return s.clans.Find(ctx, name)
}

func (s *ClanService) RequestJoin(ctx context.Context, player models.Player, clanName string) (models.Clan, error) {
	if player.ClanName != "" {
		return models.Clan{}, ErrAlreadyInClan
	}

	clan, found, err := s.clans.Find(ctx, clanName)
	if err != nil {
		return models.Clan{}, err
	}
	if !found {
		return models.Clan{}, ErrClanNotFound
	}
	for _, member := range clan.Members {
		if member.SteamID == player.SteamID {
			return models.Clan{}, ErrAlreadyMember
		}
	}
	for _, applicant := range clan.Applicants {
		if applicant.SteamID == player.SteamID {
			return clan, nil // already queued
		}
	}

	clan.Applicants = append(clan.Applicants, models.ClanApplicant{
		ApplicantID: nextApplicantID(clan),
		SteamID:     player.SteamID,
		Name:        player.Name,
		Level:       player.Level,
		AppliedAt:   time.Now().UTC(),
	})
	if err := s.clans.SaveApplicants(ctx, clan.Name, clan.Applicants); err != nil {
		return models.Clan{}, err
	}
	return clan, nil
}

func nextApplicantID(clan models.Clan) uint16 {
	highest := uint16(0)
	for _, member := range clan.Members {
		if member.MemberID > highest {
			highest = member.MemberID
		}
	}
	for _, applicant := range clan.Applicants {
		if applicant.ApplicantID > highest {
			highest = applicant.ApplicantID
		}
	}
	return highest + 1
}

func (s *ClanService) Create(ctx context.Context, steamID, playerName, clanName string, mark [3]int32, markExtra uint16) (models.Clan, error) {
	clan := models.Clan{
		Name:           clanName,
		Mark:           mark,
		MarkExtra:      markExtra,
		Level:          1,
		MemberCapacity: models.DefaultClanMemberCapacity,
		Master:         steamID,
		Members:        []models.ClanMember{{MemberID: 1, SteamID: steamID, Name: playerName, Rank: models.ClanRankMaster}},
		CreatedAt:      time.Now().UTC(),
	}
	if err := s.clans.Create(ctx, clan); err != nil {
		return models.Clan{}, err
	}
	if err := s.players.SetClanName(ctx, steamID, clanName); err != nil {
		return models.Clan{}, err
	}
	return clan, nil
}

// RenameMember carries a player's new name into their clan's member list and
// into any clan they have applied to. Clans keep members' names, and the
// client finds itself in its clan by name: a stale one locks the clan page.
func (s *ClanService) RenameMember(ctx context.Context, player models.Player, newName string) error {
	if player.ClanName != "" {
		clan, found, err := s.clans.Find(ctx, player.ClanName)
		if err != nil {
			return err
		}
		if found {
			changed := false
			for i := range clan.Members {
				if clan.Members[i].SteamID == player.SteamID && clan.Members[i].Name != newName {
					clan.Members[i].Name = newName
					changed = true
				}
			}
			if changed {
				if err := s.clans.SaveMembers(ctx, clan.Name, clan.Members); err != nil {
					return err
				}
			}
		}
	}
	clan, found, err := s.clans.FindByApplicant(ctx, player.SteamID)
	if err != nil || !found {
		return err
	}
	for i := range clan.Applicants {
		if clan.Applicants[i].SteamID == player.SteamID {
			clan.Applicants[i].Name = newName
		}
	}
	return s.clans.SaveApplicants(ctx, clan.Name, clan.Applicants)
}

// ErrClanTextTooLong: a clan notice or introduction over maxClanText runes.
var ErrClanTextTooLong = errors.New("clan text too long")

const maxClanText = 300

// UpdateText sets the clan's notice (field "notice") or introduction
// ("intro"). Only the master and managers may.
func (s *ClanService) UpdateText(ctx context.Context, player models.Player, field, text string) (models.Clan, error) {
	if utf8.RuneCountInString(text) > maxClanText {
		return models.Clan{}, ErrClanTextTooLong
	}
	clan, member, err := s.actorClan(ctx, player)
	if err != nil {
		return models.Clan{}, err
	}
	if !models.CanReviewClanApplications(member.Rank) {
		return models.Clan{}, ErrNotAllowed
	}
	if err := s.clans.SaveText(ctx, clan.Name, field, text); err != nil {
		return models.Clan{}, err
	}
	if field == "notice" {
		clan.Notice = text
	} else {
		clan.Intro = text
	}
	return clan, nil
}

// RecordMatch counts a PvP match a clan member played toward the clan's
// record and the member's own. Clan matches proper cannot be started from
// the stock client (its clan match senders are empty), so every PvP match a
// member plays is a clan match.
func (s *ClanService) RecordMatch(ctx context.Context, clanName, steamID string, add models.ClanRecord) error {
	if clanName == "" {
		return nil
	}
	return s.clans.AddRecord(ctx, clanName, steamID, add)
}

// Rank is the clan's ladder position by total wins (1 = most), the number
// of clans, and the change since the day began (positive = climbed).
func (s *ClanService) Rank(ctx context.Context, clan models.Clan) (uint32, uint32, int32, error) {
	ahead, total, err := s.clans.RankByWins(ctx, clan.Records.Win)
	if err != nil {
		return 0, 0, 0, err
	}
	rank := uint32(ahead + 1)
	state := clan.RankState
	change, changed := state.Observe(rank, today())
	if changed {
		_ = s.clans.SetRankState(ctx, clan.Name, state)
	}
	return rank, uint32(total), change, nil
}

// today is the date as yyyymmdd (server time).
func today() int {
	y, m, d := time.Now().Date()
	return y*10000 + int(m)*100 + d
}
