package services

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"go-service-template/internal/models"
	"go-service-template/internal/repositories"
)

var (
	ErrMailNotFound  = errors.New("mail not found")
	ErrMailRecipient = errors.New("no such recipient")
	ErrMailToSelf    = errors.New("cannot mail yourself")
	ErrMailTooLong   = errors.New("mail text too long")
	ErrGiftReceived  = errors.New("gift already received")
)

const (
	maxMailTitle = 40
	maxMailBody  = 400
)

type MailService struct {
	mail    repositories.MailRepository
	players *PlayerService
	lastID  uint64
}

func NewMailService(mail repositories.MailRepository, players *PlayerService) *MailService {
	return &MailService{mail: mail, players: players, lastID: uint64(time.Now().UnixNano())}
}

func (s *MailService) nextID() uint64 { return atomic.AddUint64(&s.lastID, 1) }

func (s *MailService) recipient(ctx context.Context, from models.Player, toName string) (models.Player, error) {
	to, found, err := s.players.FindByName(ctx, strings.TrimSpace(toName))
	if err != nil {
		return models.Player{}, err
	}
	if !found {
		return models.Player{}, ErrMailRecipient
	}
	if to.SteamID == from.SteamID {
		return models.Player{}, ErrMailToSelf
	}
	return to, nil
}

// Send delivers a letter.
func (s *MailService) Send(ctx context.Context, from models.Player, toName, title, body string) (models.Mail, models.Player, error) {
	if utf8.RuneCountInString(title) > maxMailTitle || utf8.RuneCountInString(body) > maxMailBody {
		return models.Mail{}, models.Player{}, ErrMailTooLong
	}
	to, err := s.recipient(ctx, from, toName)
	if err != nil {
		return models.Mail{}, models.Player{}, err
	}
	mail := models.Mail{
		ID: s.nextID(), FromID: from.SteamID, FromName: from.Name, ToID: to.SteamID, ToName: to.Name,
		Title: title, Body: body, SentAt: time.Now().UTC(),
	}
	return mail, to, s.mail.Insert(ctx, mail)
}

// SendGift buys a shop item for another player; they claim it with Receive.
func (s *MailService) SendGift(ctx context.Context, from models.Player, toName, message string, itemIndex uint32) (models.Mail, models.Player, models.Player, models.Wallet, error) {
	if utf8.RuneCountInString(message) > maxMailBody {
		return models.Mail{}, models.Player{}, models.Player{}, models.WalletNone, ErrMailTooLong
	}
	to, err := s.recipient(ctx, from, toName)
	if err != nil {
		return models.Mail{}, models.Player{}, models.Player{}, models.WalletNone, err
	}
	sender, wallet, err := s.players.ChargeGift(ctx, from.SteamID, itemIndex)
	if err != nil {
		return models.Mail{}, models.Player{}, models.Player{}, models.WalletNone, err
	}
	mail := models.Mail{
		ID: s.nextID(), Gift: true, FromID: from.SteamID, FromName: from.Name, ToID: to.SteamID, ToName: to.Name,
		Body: message, ItemIndex: itemIndex, SentAt: time.Now().UTC(),
	}
	return mail, to, sender, wallet, s.mail.Insert(ctx, mail)
}

func (s *MailService) Inbox(ctx context.Context, steamID string, gift bool) ([]models.Mail, error) {
	return s.mail.Inbox(ctx, steamID, gift)
}

func (s *MailService) Outbox(ctx context.Context, steamID string, gift bool) ([]models.Mail, error) {
	return s.mail.Outbox(ctx, steamID, gift)
}

// Unread counts unread letters and unclaimed gifts.
func (s *MailService) Unread(ctx context.Context, steamID string) (int, int, error) {
	letters, err := s.mail.Inbox(ctx, steamID, false)
	if err != nil {
		return 0, 0, err
	}
	gifts, err := s.mail.Inbox(ctx, steamID, true)
	if err != nil {
		return 0, 0, err
	}
	unread, unclaimed := 0, 0
	for _, m := range letters {
		if !m.Read {
			unread++
		}
	}
	for _, m := range gifts {
		if !m.Received {
			unclaimed++
		}
	}
	return unread, unclaimed, nil
}

func (s *MailService) owned(ctx context.Context, steamID string, id uint64) (models.Mail, error) {
	mail, found, err := s.mail.Find(ctx, id)
	if err != nil {
		return models.Mail{}, err
	}
	if !found || (mail.ToID != steamID && mail.FromID != steamID) {
		return models.Mail{}, ErrMailNotFound
	}
	return mail, nil
}

func (s *MailService) MarkRead(ctx context.Context, steamID string, id uint64) error {
	mail, err := s.owned(ctx, steamID, id)
	if err != nil {
		return err
	}
	if mail.ToID == steamID && !mail.Read {
		mail.Read = true
		return s.mail.Save(ctx, mail)
	}
	return nil
}

// Delete hides a mail from one side; the other side keeps its copy.
func (s *MailService) Delete(ctx context.Context, steamID string, id uint64, asSender bool) error {
	mail, err := s.owned(ctx, steamID, id)
	if err != nil {
		return err
	}
	if asSender && mail.FromID == steamID {
		mail.SenderDeleted = true
	} else if !asSender && mail.ToID == steamID {
		if mail.Gift && !mail.Received {
			return ErrGiftReceived // an unclaimed gift has to be received first
		}
		mail.ReceiverDeleted = true
	} else {
		return ErrMailNotFound
	}
	return s.mail.Save(ctx, mail)
}

// Clear deletes every letter on one side.
func (s *MailService) Clear(ctx context.Context, steamID string, asSender bool) error {
	var list []models.Mail
	var err error
	if asSender {
		list, err = s.mail.Outbox(ctx, steamID, false)
	} else {
		list, err = s.mail.Inbox(ctx, steamID, false)
	}
	if err != nil {
		return err
	}
	for _, mail := range list {
		if err := s.Delete(ctx, steamID, mail.ID, asSender); err != nil {
			return err
		}
	}
	return nil
}

// Receive claims a gift into the receiver's inventory.
func (s *MailService) Receive(ctx context.Context, steamID string, id uint64) (models.Player, Grant, error) {
	mail, err := s.owned(ctx, steamID, id)
	if err != nil {
		return models.Player{}, Grant{}, err
	}
	if !mail.Gift || mail.ToID != steamID {
		return models.Player{}, Grant{}, ErrMailNotFound
	}
	if mail.Received {
		return models.Player{}, Grant{}, ErrGiftReceived
	}
	mail.Received, mail.Read = true, true
	if err := s.mail.Save(ctx, mail); err != nil {
		return models.Player{}, Grant{}, err
	}
	return s.players.GrantItems(ctx, steamID, []uint32{mail.ItemIndex})
}
