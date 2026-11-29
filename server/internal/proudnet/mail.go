package proudnet

import (
	"encoding/binary"
	"fmt"
	"sync"
	"time"

	"go-service-template/internal/models"
	"go-service-template/internal/services"
	"go-service-template/pkg/logger"
)

// Mail (0x9C41..0x9C4B -> 0x9CA5..0x9CBE) and gifts (0x9E35..0x9E3B ->
// 0x9E99..0x9EA9). Records on the wire:
//
//	Mail [u64 id][str from][str to][str title][str body][date][u8 read][u8][u8]
//	Gift [u64 id][str from][str to][str message][u32 item][date][u8 read][u8 received][u8]
//	date [u16 year][u8 month][u8 day][u8 hour][u8 minute][u8 second]
//
// Lists are varint(count) then records. Every failure answer is [u32] and its
// id is the success id + 1.
const (
	rmiMailRequestLogin       uint16 = 0x9C41
	rmiMailRequestOpen        uint16 = 0x9C42
	rmiMailRequestClose       uint16 = 0x9C43
	rmiRequestSendMail        uint16 = 0x9C44 // [str to][str title][str body][u8]
	rmiRequestMailInbox       uint16 = 0x9C45 // [u16 page]
	rmiRequestMailOutbox      uint16 = 0x9C46 // [u16 page]
	rmiRequestReadMail        uint16 = 0x9C47 // [u64]
	rmiRequestDeleteInboxMail uint16 = 0x9C48 // [u64]
	rmiRequestDeleteSentMail  uint16 = 0x9C49 // [u64]
	rmiRequestClearInbox      uint16 = 0x9C4A
	rmiRequestClearOutbox     uint16 = 0x9C4B

	rmiMailAnswerLogin    uint16 = 0x9CA5
	rmiMailAnswerOpen     uint16 = 0x9CA7
	rmiMailAnswerClose    uint16 = 0x9CA9 // [u8]
	rmiSendUnreadMail     uint16 = 0x9CAB // [u8 unread letters?][u8 unread gifts?] flags: ZNetwork sub_10041620 tests == 1, so a count of 2+ read as none
	rmiSendMailNotify     uint16 = 0x9CAC // [Mail][u16 unread]
	rmiSendMailInbox      uint16 = 0x9CAD
	rmiSendMailOutbox     uint16 = 0x9CAE
	rmiAnswerSendMailOK   uint16 = 0x9CAF // [Mail][u16]
	rmiAnswerMailInboxOK  uint16 = 0x9CB1 // [u16]
	rmiAnswerMailOutboxOK uint16 = 0x9CB3 // [u16]
	rmiAnswerReadMailOK   uint16 = 0x9CB5 // [u64]
	rmiAnswerDelInboxOK   uint16 = 0x9CB7 // [u64][u16 left]
	rmiAnswerDelSentOK    uint16 = 0x9CB9 // [u64][u16 left]
	rmiAnswerClearInboxOK uint16 = 0x9CBB
	rmiAnswerClearSentOK  uint16 = 0x9CBD

	rmiRequestSendGift        uint16 = 0x9E35 // [str to][str message][u32 item][u8]
	rmiRequestGiftInbox       uint16 = 0x9E36 // [u16 page]
	rmiRequestGiftOutbox      uint16 = 0x9E37 // [u16 page]
	rmiRequestReadGift        uint16 = 0x9E38 // [u64]
	rmiRequestReceiveGift     uint16 = 0x9E39 // [u64]
	rmiRequestDeleteInboxGift uint16 = 0x9E3A // [u64]
	rmiRequestDeleteSentGift  uint16 = 0x9E3B // [u64]

	rmiSendGiftNotify       uint16 = 0x9E99 // [Gift][u16]
	rmiSendGiftInbox        uint16 = 0x9E9A
	rmiSendGiftOutbox       uint16 = 0x9E9B
	rmiAnswerSendGiftOK     uint16 = 0x9E9C // [Gift][u16]
	rmiAnswerGiftInboxOK    uint16 = 0x9E9E // [u16]
	rmiAnswerGiftOutboxOK   uint16 = 0x9EA0 // [u16]
	rmiAnswerReadGiftOK     uint16 = 0x9EA2 // [u64]
	rmiAnswerReceiveGiftOK  uint16 = 0x9EA4 // [u64]
	rmiAnswerDelInboxGiftOK uint16 = 0x9EA6 // [u64][u16]
	rmiAnswerDelSentGiftOK  uint16 = 0x9EA8 // [u64][u16]
)

type Mailbox struct {
	mail     *services.MailService
	players  *services.PlayerService
	logger   logger.Interface
	sessions *SessionRegistry
}

// Mail RMIs carry uint64 IDs, but GameClient's Scaleform callbacks convert
// them to signed 32-bit integers. Keep small IDs stable for each connection
// so existing database IDs can be used without renumbering stored mail.
type mailboxIDs struct {
	mu       sync.Mutex
	byStored map[uint64]uint64
	byClient []uint64
}

func (ids *mailboxIDs) clientID(storedID uint64) uint64 {
	ids.mu.Lock()
	defer ids.mu.Unlock()
	if id, ok := ids.byStored[storedID]; ok {
		return id
	}
	if ids.byStored == nil {
		ids.byStored = make(map[uint64]uint64)
	}
	ids.byClient = append(ids.byClient, storedID)
	id := uint64(len(ids.byClient))
	ids.byStored[storedID] = id
	return id
}

func (ids *mailboxIDs) requestID(msg Message) (clientID, storedID uint64, ok bool) {
	if len(msg.Body) < 8 {
		return 0, 0, false
	}
	id := binary.LittleEndian.Uint64(msg.Body)
	ids.mu.Lock()
	defer ids.mu.Unlock()
	if id == 0 || id > uint64(len(ids.byClient)) {
		return 0, 0, false
	}
	return id, ids.byClient[id-1], true
}

func NewMailbox(mail *services.MailService, players *services.PlayerService, logger logger.Interface) *Mailbox {
	return &Mailbox{mail: mail, players: players, logger: logger}
}

func (m *Mailbox) Register(server *Server) {
	m.sessions = server.Sessions()
	for id, h := range map[uint16]Handler{
		rmiMailRequestLogin:       m.login,
		rmiMailRequestOpen:        m.open,
		rmiMailRequestClose:       m.close,
		rmiRequestSendMail:        m.sendMail,
		rmiRequestMailInbox:       m.list(false, false),
		rmiRequestMailOutbox:      m.list(false, true),
		rmiRequestReadMail:        m.read(rmiAnswerReadMailOK),
		rmiRequestDeleteInboxMail: m.remove(false, false),
		rmiRequestDeleteSentMail:  m.remove(false, true),
		rmiRequestClearInbox:      m.clear(false),
		rmiRequestClearOutbox:     m.clear(true),
		rmiRequestSendGift:        m.sendGift,
		rmiRequestGiftInbox:       m.list(true, false),
		rmiRequestGiftOutbox:      m.list(true, true),
		rmiRequestReadGift:        m.read(rmiAnswerReadGiftOK),
		rmiRequestReceiveGift:     m.receive,
		rmiRequestDeleteInboxGift: m.remove(true, false),
		rmiRequestDeleteSentGift:  m.remove(true, true),
	} {
		server.Handle(id, h)
	}
}

func appendMailDate(dst []byte, t time.Time) []byte {
	t = t.Local()
	dst = appendUint16(dst, uint16(t.Year()))
	return append(dst, byte(t.Month()), byte(t.Day()), byte(t.Hour()), byte(t.Minute()), byte(t.Second()))
}

func appendMail(dst []byte, m models.Mail) []byte {
	dst = appendUint64(dst, m.ID)
	dst = WriteProudString(dst, m.FromName)
	dst = WriteProudString(dst, m.ToName)
	if m.Gift {
		dst = WriteProudString(dst, m.Body)
		dst = appendUint32(dst, m.ItemIndex)
		dst = appendMailDate(dst, m.SentAt)
		return append(dst, boolByte(m.Read), boolByte(m.Received), 0)
	}
	dst = WriteProudString(dst, m.Title)
	dst = WriteProudString(dst, m.Body)
	dst = appendMailDate(dst, m.SentAt)
	return append(dst, boolByte(m.Read), 0, 0)
}

func appendClientMail(dst []byte, session *Session, mail models.Mail) []byte {
	mail.ID = session.mailIDs.clientID(mail.ID)
	return appendMail(dst, mail)
}

func mailList(session *Session, list []models.Mail) []byte {
	body := EncodeVarInt(len(list))
	for _, m := range list {
		body = appendClientMail(body, session, m)
	}
	return body
}

func (m *Mailbox) pushDelivery(steamID string, mail models.Mail) {
	unread := m.unreadRow(steamID)
	rmi, badge := rmiSendMailNotify, unread[0]
	if mail.Gift {
		rmi, badge = rmiSendGiftNotify, unread[1]
	}
	for _, session := range m.sessions.Sessions(steamID) {
		body := appendUint16(appendClientMail(nil, session, mail), uint16(badge))
		_ = session.SendPlain(Message{ID: rmi, Body: body})
		_ = session.SendPlain(Message{ID: rmiSendUnreadMail, Body: unread})
	}
}

func (m *Mailbox) unreadRow(steamID string) []byte {
	ctx, cancel := context5s()
	defer cancel()
	letters, gifts, _ := m.mail.Unread(ctx, steamID)
	return []byte{boolByte(letters > 0), boolByte(gifts > 0)}
}

func (m *Mailbox) login(session *Session, _ Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("mail login before authentication")
	}
	if err := session.SendPlain(Message{ID: rmiMailAnswerLogin}); err != nil {
		return err
	}
	return session.SendPlain(Message{ID: rmiSendUnreadMail, Body: m.unreadRow(player.SteamID)})
}

func (m *Mailbox) open(session *Session, _ Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("mail open before authentication")
	}
	if err := session.SendPlain(Message{ID: rmiSendUnreadMail, Body: m.unreadRow(player.SteamID)}); err != nil {
		return err
	}
	return session.SendPlain(Message{ID: rmiMailAnswerOpen})
}

// close answers MailC2S::RequestClose. The u8 is where the client goes back
// to: ZNetwork's handler (sub_100416A0) only returns the client's state to
// the lobby when it is 4, so 0 left the client in its mailbox state. 5 is the
// room, as for the other windows' closes.
func (m *Mailbox) close(session *Session, _ Message) error {
	destination := byte(4)
	if sessionRoom(session) != nil {
		destination = 5
	}
	return session.SendPlain(Message{ID: rmiMailAnswerClose, Body: []byte{destination}})
}

func (m *Mailbox) sendMail(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("mail before authentication")
	}
	to, next, err1 := ReadProudString(msg.Body, 0)
	title, next, err2 := ReadProudString(msg.Body, next)
	text, _, err3 := ReadProudString(msg.Body, next)
	if err1 != nil || err2 != nil || err3 != nil || player.Silenced {
		return fail(session, rmiAnswerSendMailOK+1)
	}
	ctx, cancel := context5s()
	defer cancel()
	mail, receiver, err := m.mail.Send(ctx, player, to, title, text)
	if err != nil {
		m.logger.Info(fmt.Sprintf("mail: %s -> %s refused: %v", player.Name, to, err))
		return failWith(session, rmiAnswerSendMailOK+1, err)
	}
	m.logger.Info(fmt.Sprintf("mail: %s -> %s %q", player.Name, receiver.Name, title))
	if err := session.SendPlain(Message{ID: rmiAnswerSendMailOK, Body: appendUint16(appendClientMail(nil, session, mail), 0)}); err != nil {
		return err
	}
	m.pushDelivery(receiver.SteamID, mail)
	return nil
}

func (m *Mailbox) sendGift(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("gift before authentication")
	}
	to, next, err1 := ReadProudString(msg.Body, 0)
	text, next, err2 := ReadProudString(msg.Body, next)
	if err1 != nil || err2 != nil || next+4 > len(msg.Body) {
		return fail(session, rmiAnswerSendGiftOK+1)
	}
	item := binary.LittleEndian.Uint32(msg.Body[next:])
	ctx, cancel := context5s()
	defer cancel()
	gift, receiver, sender, wallet, err := m.mail.SendGift(ctx, player, to, text, item)
	if err != nil {
		m.logger.Info(fmt.Sprintf("gift: %s -> %s item %d refused: %v", player.Name, to, item, err))
		return failWith(session, rmiAnswerSendGiftOK+1, err)
	}
	updatePlayer(session, sender)
	m.logger.Info(fmt.Sprintf("gift: %s -> %s item %d", player.Name, receiver.Name, item))
	balance := Message{ID: rmiSendPoint, Body: uint64LE(sender.Point)}
	if wallet == models.WalletCash {
		balance = Message{ID: rmiSendCash, Body: uint64LE(sender.Cash)}
	}
	if err := session.SendPlain(balance); err != nil {
		return err
	}
	if err := session.SendPlain(Message{ID: rmiAnswerSendGiftOK, Body: appendUint16(appendClientMail(nil, session, gift), 0)}); err != nil {
		return err
	}
	m.pushDelivery(receiver.SteamID, gift)
	return nil
}

func (m *Mailbox) list(gift, outbox bool) Handler {
	answer, push := rmiAnswerMailInboxOK, rmiSendMailInbox
	switch {
	case gift && outbox:
		answer, push = rmiAnswerGiftOutboxOK, rmiSendGiftOutbox
	case gift:
		answer, push = rmiAnswerGiftInboxOK, rmiSendGiftInbox
	case outbox:
		answer, push = rmiAnswerMailOutboxOK, rmiSendMailOutbox
	}
	return func(session *Session, msg Message) error {
		player, ok := resolvePlayer(session)
		if !ok {
			return fail(session, answer+1)
		}
		page := uint16(0)
		if len(msg.Body) >= 2 {
			page = binary.LittleEndian.Uint16(msg.Body)
		}
		ctx, cancel := context5s()
		defer cancel()
		var list []models.Mail
		var err error
		if outbox {
			list, err = m.mail.Outbox(ctx, player.SteamID, gift)
		} else {
			list, err = m.mail.Inbox(ctx, player.SteamID, gift)
		}
		if err != nil {
			return failWith(session, answer+1, err)
		}
		if err := session.SendPlain(Message{ID: push, Body: mailList(session, list)}); err != nil {
			return err
		}
		return session.SendPlain(Message{ID: answer, Body: appendUint16(nil, page)})
	}
}

func (m *Mailbox) read(answer uint16) Handler {
	return func(session *Session, msg Message) error {
		player, ok := resolvePlayer(session)
		if !ok {
			return fail(session, answer+1)
		}
		id, storedID, ok := session.mailIDs.requestID(msg)
		if !ok {
			return failWith(session, answer+1, services.ErrMailNotFound)
		}
		ctx, cancel := context5s()
		defer cancel()
		if err := m.mail.MarkRead(ctx, player.SteamID, storedID); err != nil {
			return failWith(session, answer+1, err)
		}
		if err := session.SendPlain(Message{ID: rmiSendUnreadMail, Body: m.unreadRow(player.SteamID)}); err != nil {
			return err
		}
		return session.SendPlain(Message{ID: answer, Body: appendUint64(nil, id)})
	}
}

func (m *Mailbox) remove(gift, outbox bool) Handler {
	answer := rmiAnswerDelInboxOK
	switch {
	case gift && outbox:
		answer = rmiAnswerDelSentGiftOK
	case gift:
		answer = rmiAnswerDelInboxGiftOK
	case outbox:
		answer = rmiAnswerDelSentOK
	}
	return func(session *Session, msg Message) error {
		player, ok := resolvePlayer(session)
		if !ok {
			return fail(session, answer+1)
		}
		id, storedID, ok := session.mailIDs.requestID(msg)
		if !ok {
			return failWith(session, answer+1, services.ErrMailNotFound)
		}
		ctx, cancel := context5s()
		defer cancel()
		if err := m.mail.Delete(ctx, player.SteamID, storedID, outbox); err != nil {
			return failWith(session, answer+1, err)
		}
		var left []models.Mail
		if outbox {
			left, _ = m.mail.Outbox(ctx, player.SteamID, gift)
		} else {
			left, _ = m.mail.Inbox(ctx, player.SteamID, gift)
		}
		return session.SendPlain(Message{ID: answer, Body: appendUint16(appendUint64(nil, id), uint16(len(left)))})
	}
}

func (m *Mailbox) clear(outbox bool) Handler {
	answer := rmiAnswerClearInboxOK
	if outbox {
		answer = rmiAnswerClearSentOK
	}
	return func(session *Session, _ Message) error {
		player, ok := resolvePlayer(session)
		if !ok {
			return fail(session, answer+1)
		}
		ctx, cancel := context5s()
		defer cancel()
		if err := m.mail.Clear(ctx, player.SteamID, outbox); err != nil {
			return failWith(session, answer+1, err)
		}
		return session.SendPlain(Message{ID: answer})
	}
}

func (m *Mailbox) receive(session *Session, msg Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fail(session, rmiAnswerReceiveGiftOK+1)
	}
	id, storedID, ok := session.mailIDs.requestID(msg)
	if !ok {
		return failWith(session, rmiAnswerReceiveGiftOK+1, services.ErrMailNotFound)
	}
	ctx, cancel := context5s()
	defer cancel()
	updated, grant, err := m.mail.Receive(ctx, player.SteamID, storedID)
	if err != nil {
		m.logger.Info(fmt.Sprintf("gift: %s receive %d refused: %v", player.Name, storedID, err))
		return failWith(session, rmiAnswerReceiveGiftOK+1, err)
	}
	updatePlayer(session, updated)
	if err := pushGrant(session, updated, grant, m.players.ItemFunctionType); err != nil {
		return err
	}
	if err := session.SendPlain(Message{ID: rmiSendUnreadMail, Body: m.unreadRow(player.SteamID)}); err != nil {
		return err
	}
	return session.SendPlain(Message{ID: rmiAnswerReceiveGiftOK, Body: appendUint64(nil, id)})
}
