package proudnet

import (
	"context"
	"encoding/binary"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"go-service-template/internal/auth"
	"go-service-template/internal/models"
	"go-service-template/internal/repositories"
	"go-service-template/internal/services"
	"go-service-template/pkg/logger"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type banTestConnection struct {
	mailTestConnection
	closed chan struct{}
}

func (c *banTestConnection) Close() error {
	close(c.closed)
	return nil
}

func TestBannedAccountGetsPrivateNoticeBeforeDisconnectAndOnLogin(t *testing.T) {
	ctx := context.Background()
	players := services.NewPlayerService(repositories.NewMemoryPlayerRepository(), loadCatalog(t), 0, 0)
	player, err := players.LoginBySteam(ctx, "76561198000200003")
	require.NoError(t, err)
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	server := NewServer(nil, nil, "", 0)
	moderation := NewModeration(players, log)
	moderation.Register(server)
	conn := &banTestConnection{closed: make(chan struct{})}
	target := &Session{conn: conn, server: server}
	bindPlayer(target, player)
	other := &banTestConnection{closed: make(chan struct{})}
	server.sessions.Bind("other", &Session{conn: other, server: server})

	ban := models.Ban{Reason: "Team harassment", Until: time.Date(2099, 3, 2, 2, 5, 0, 0, time.FixedZone("CST", -6*60*60))}
	_, err = moderation.BanPlayer(player.Name, ban)
	require.NoError(t, err)
	msgs := conn.messages(t)
	require.Len(t, msgs, 2)
	want := "[[FEAR-BAN]] You are banned until 2099-03-02 08:05 UTC. The reason given is Team harassment"
	checkNotice := func(msg Message) {
		t.Helper()
		require.Equal(t, rmiNotifyNotice, msg.ID)
		text, end, err := ReadProudString(msg.Body, 0)
		require.NoError(t, err)
		require.Equal(t, want, text)
		require.Equal(t, len(msg.Body), end)
	}
	checkNotice(msgs[0])
	require.Equal(t, rmiSendKickServer, msgs[1].ID)
	require.Empty(t, msgs[1].Body)
	select {
	case <-conn.closed:
	case <-time.After(kickDeliveryGrace + time.Second):
		t.Fatal("banned connection remained open after the kick grace period")
	}
	require.Empty(t, other.messages(t))
	select {
	case <-other.closed:
		t.Fatal("another player's connection was closed")
	default:
	}

	codes := auth.NewLoginCodes(time.Minute, true)
	code, err := codes.Issue(player.SteamID)
	require.NoError(t, err)
	h := NewLoginHandlers(players, nil, log, nil, nil)
	h.UseLoginCodes(codes)
	retry := &mailTestConnection{}
	session := &Session{conn: retry, server: server, sessionKey: make([]byte, 16)}
	body := WriteProudString(WriteProudString(nil, code), player.SteamID)
	require.NoError(t, h.aeriaAuth(session, Message{ID: rmiRequestAeriaAuth, Body: body}))
	frames, rest, err := ParseFrames(retry.writes.Bytes())
	require.NoError(t, err)
	require.Empty(t, rest)
	require.Len(t, frames, 3)
	retryNotice, ok := decodePlain(frames[0].Payload)
	require.True(t, ok)
	checkNotice(retryNotice)
	encrypted, _, err := decodeEncrypted(session.sessionKey, frames[1].Payload)
	require.NoError(t, err)
	plain, ok := decodePlain(frames[2].Payload)
	require.True(t, ok)
	require.Equal(t, encrypted.ID, plain.ID)
	require.Len(t, plain.Body, 4)
	require.GreaterOrEqual(t, len(encrypted.Body), len(plain.Body))
	require.Equal(t, plain.Body, encrypted.Body[:len(plain.Body)])
	require.Equal(t, rmiAnswerAeriaAuthFail, plain.ID)
	require.Equal(t, uint32(30001020), binary.LittleEndian.Uint32(plain.Body))
	_, authenticated := resolvePlayer(session)
	require.False(t, authenticated)
}

func TestBanNoticeFitsNativeUTF16Buffer(t *testing.T) {
	notice := banNoticeMessage(models.Ban{Reason: strings.Repeat("🚫", 200)})
	text, _, err := ReadProudString(notice.Body, 0)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(text, "[[FEAR-BAN]] You are permanently banned."))
	require.LessOrEqual(t, len(utf16.Encode([]rune(text))), 199)
	require.True(t, strings.HasSuffix(text, "🚫"))
}
