package proudnet

import (
	"context"
	"fmt"
	"time"

	"go-service-template/internal/models"
)

const (
	rmiRequestAeriaAuth     uint16 = 0x7534
	rmiAnswerAeriaAuth      uint16 = 0x756A
	rmiAnswerAeriaAuthFail  uint16 = 0x756B // [u32]
	rmiRequestAeriaLauncher uint16 = 0x7535
	rmiAnswerAeriaLauncher  uint16 = 0x756C

	rmiCreateCredential       uint16 = 0x7532
	rmiAnswerCreateCredential uint16 = 0x7565
	rmiCheckCredential        uint16 = 0x7533
	rmiAnswerCheckCredential  uint16 = 0x7567

	// The client localizes this code as a banned-account login failure.
	reasonAccountBanned uint32 = 30001020
)

// aeriaAuth reads the auth code + SteamID, checks the code is the one the
// launcher was given for that Steam ID, loads (or creates) the account, keeps
// it on the session, and acks. The acks go both encrypted and plaintext.
func (h *Handlers) aeriaAuth(session *Session, msg Message) error {
	code, next, err := ReadProudString(msg.Body, 0)
	if err != nil {
		return fmt.Errorf("read auth code: %w", err)
	}
	steamID, _, err := ReadProudString(msg.Body, next)
	if err != nil {
		return fmt.Errorf("read steam id: %w", err)
	}
	h.logger.Info("login: RequestAeriaAutentication steam_id=" + steamID)

	if err := h.codes.Redeem(code, steamID); err != nil {
		h.logger.Warn(fmt.Sprintf("login: refused steam_id=%s: %v (code length %d)", steamID, err, len(code)))
		h.directory.Login(steamID, "", "refused: login not verified")
		_ = sendBoth(session, Message{ID: rmiAnswerAeriaAuthFail, Body: int32LE(1)})
		return fmt.Errorf("unverified login for %s", steamID)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	player, err := h.players.LoginBySteam(ctx, steamID)
	if err != nil {
		return fmt.Errorf("load player %s: %w", steamID, err)
	}
	now := time.Now()
	if ban, banned := player.ActiveBan(now); banned {
		h.directory.Login(steamID, player.Name, "refused: banned "+ban.Describe())
		h.logger.Info("login: refused banned account " + player.Name + ", " + ban.Describe())
		if err := session.SendPlain(banNoticeMessage(ban)); err != nil {
			return err
		}
		return sendBoth(session, Message{ID: rmiAnswerAeriaAuthFail, Body: appendUint32(nil, reasonAccountBanned)})
	}
	if player.BanExpired(now) {
		if err := h.players.SetBan(ctx, steamID, nil); err != nil {
			h.logger.Error(fmt.Sprintf("login: clear expired ban of %s: %v", player.Name, err))
		}
		h.logger.Info("login: ban of " + player.Name + " has ended")
	}
	bindPlayer(session, player)
	h.directory.Login(steamID, player.Name, "ok")
	h.logger.Info("login: account loaded name=" + player.Name)

	if err := sendBoth(session, Message{ID: rmiAnswerAeriaAuth}); err != nil {
		return err
	}
	if err := sendBoth(session, Message{ID: rmiAnswerAeriaLauncher}); err != nil {
		return err
	}
	return h.sendChannelList(session)
}

func (h *Handlers) aeriaLauncher(session *Session, _ Message) error {
	return sendBoth(session, Message{ID: rmiAnswerAeriaLauncher})
}

// createCredential issues a 16-byte connect guid token bound to this connection's account.
func (h *Handlers) createCredential(session *Session, _ Message) error {
	player, ok := resolvePlayer(session)
	if !ok {
		return fmt.Errorf("create credential before authentication")
	}
	if len(session.connectGUID) != 16 {
		return fmt.Errorf("create credential before client connect")
	}
	h.credentials.Issue(session.connectGUID, player)
	h.logger.Info(fmt.Sprintf("login: issued credential %x for %s", session.connectGUID, player.Name))
	return session.SendPlain(Message{ID: rmiAnswerCreateCredential, Body: session.connectGUID})
}

func (h *Handlers) checkCredential(session *Session, msg Message) error {
	if len(msg.Body) < 16 {
		return fmt.Errorf("check credential without a token")
	}
	token := msg.Body[:16]
	player, ok := h.credentials.Redeem(token)
	if !ok {
		return fmt.Errorf("check credential: unknown token %x", token)
	}
	h.kickDuplicateLogins(session, player)
	bindPlayer(session, player)
	if data, ok := sessionOf(session); ok {
		data.mu.Lock()
		data.lobby = true
		data.mu.Unlock()
	}
	h.logger.Info(fmt.Sprintf("login: credential %x redeemed for %s", token, player.Name))

	// AnswerCheckCredentialSuccess [u32] is the client's own user index
	// (ZNetwork Auth handler sub_10015430 -> m_MyUserInfo.dwMyIndex); the room
	// screen compares it with the leader id to arm the START button.
	if err := session.SendPlain(Message{ID: rmiAnswerCheckCredential, Body: appendUint32(nil, userIndex(player.SteamID))}); err != nil {
		return err
	}
	return h.sendChannelList(session)
}

// rmiSendKickDuplicateLogin (0x7577, empty) tells a client its account has
// logged in somewhere else; the client shows the message and drops out.
const rmiSendKickDuplicateLogin uint16 = 0x7577

// kickDeliveryGrace lets the client process the kick before the server closes
// its socket.
const kickDeliveryGrace = 500 * time.Millisecond

// kickDuplicateLogins drops the account's previous lobby connection when it
// logs in again, so two clients never act on one account at once. Match
// connections and the first (auth) connection of a login are left alone.
func (h *Handlers) kickDuplicateLogins(session *Session, player models.Player) {
	if session.server == nil {
		return
	}
	for _, old := range session.server.sessions.Sessions(player.SteamID) {
		data, ok := sessionOf(old)
		if old == session || !ok {
			continue
		}
		data.mu.RLock()
		lobby := data.lobby
		data.mu.RUnlock()
		if !lobby {
			continue
		}
		h.logger.Info(fmt.Sprintf("login: %s logged in again, dropping the previous connection", player.Name))
		_ = old.SendPlain(Message{ID: rmiSendKickDuplicateLogin})
		time.AfterFunc(kickDeliveryGrace, old.Close)
	}
}
