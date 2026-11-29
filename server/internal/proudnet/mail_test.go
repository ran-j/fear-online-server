package proudnet

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"testing"
	"time"

	"go-service-template/internal/models"
	"go-service-template/internal/repositories"
	"go-service-template/internal/services"
	"go-service-template/pkg/logger"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type mailTestConnection struct {
	net.Conn
	writes bytes.Buffer
}

func (c *mailTestConnection) Write(p []byte) (int, error) { return c.writes.Write(p) }

func (c *mailTestConnection) messages(t *testing.T) []Message {
	t.Helper()
	messages := readPlainMessages(t, c.writes.Bytes())
	c.writes.Reset()
	return messages
}

func TestMailboxClientIDsRoundTrip(t *testing.T) {
	ctx := context.Background()
	players := services.NewPlayerService(repositories.NewMemoryPlayerRepository(), loadCatalog(t), 0, 0)
	from, err := players.LoginBySteam(ctx, "76561198000000003")
	require.NoError(t, err)
	to, err := players.LoginBySteam(ctx, "76561198000000004")
	require.NoError(t, err)
	to, err = players.Rename(ctx, to.SteamID, "Reader")
	require.NoError(t, err)
	repo := repositories.NewMemoryMailRepository()
	mail := services.NewMailService(repo, players)
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	server := NewServer(nil, nil, "", 0)
	box := NewMailbox(mail, players, log)
	box.Register(server)
	senderConn, receiverConn := &mailTestConnection{}, &mailTestConnection{}
	sender := &Session{conn: senderConn, server: server}
	receiver := &Session{conn: receiverConn, server: server}
	bindPlayer(sender, from)
	bindPlayer(receiver, to)

	// These stored IDs differ by one but collapse to the same Scaleform Number.
	first := models.Mail{ID: 1<<60 + 1, FromID: from.SteamID, ToID: to.SteamID, SentAt: time.Now().Add(-time.Minute)}
	second := first
	second.ID++
	second.SentAt = first.SentAt.Add(-time.Second)
	require.NoError(t, repo.Insert(ctx, first))
	require.NoError(t, repo.Insert(ctx, second))

	readList := func(session *Session, conn *mailTestConnection, request, push uint16, wantCount int) []byte {
		t.Helper()
		require.NoError(t, server.handlers[request](session, Message{ID: request, Body: []byte{0, 0}}))
		messages := conn.messages(t)
		require.Len(t, messages, 2)
		require.Equal(t, push, messages[0].ID)
		count, offset, err := DecodeVarInt(messages[0].Body, 0)
		require.NoError(t, err)
		require.Equal(t, wantCount, count)
		return messages[0].Body[offset:]
	}
	rows := readList(receiver, receiverConn, rmiRequestMailInbox, rmiSendMailInbox, 2)
	firstID := binary.LittleEndian.Uint64(rows)
	secondID := binary.LittleEndian.Uint64(rows[len(appendMail(nil, first)):])
	for _, id := range []uint64{firstID, secondID} {
		require.Equal(t, id, uint64(int32(float64(id))))
		require.NotZero(t, id)
	}
	require.NotEqual(t, firstID, secondID)

	read := Message{ID: rmiRequestReadMail, Body: appendUint64(nil, firstID)}
	require.NoError(t, server.handlers[read.ID](receiver, read))
	require.Equal(t, []Message{{ID: rmiSendUnreadMail, Body: []byte{1, 0}}, {ID: rmiAnswerReadMailOK, Body: read.Body}}, receiverConn.messages(t))
	stored, _, err := repo.Find(ctx, first.ID)
	require.NoError(t, err)
	require.True(t, stored.Read)

	remove := Message{ID: rmiRequestDeleteInboxMail, Body: appendUint64(nil, secondID)}
	require.NoError(t, server.handlers[remove.ID](receiver, remove))
	require.Equal(t, []Message{{ID: rmiAnswerDelInboxOK, Body: appendUint16(appendUint64(nil, secondID), 1)}}, receiverConn.messages(t))
	rows = readList(receiver, receiverConn, rmiRequestMailInbox, rmiSendMailInbox, 1)
	require.Equal(t, firstID, binary.LittleEndian.Uint64(rows))
	readList(sender, senderConn, rmiRequestMailOutbox, rmiSendMailOutbox, 2)

	// The live delivery and the next inbox refresh must use the same ID.
	request := WriteProudString(nil, to.Name)
	request = WriteProudString(request, "new mail")
	request = append(WriteProudString(request, "body"), 0)
	require.NoError(t, server.handlers[rmiRequestSendMail](sender, Message{ID: rmiRequestSendMail, Body: request}))
	require.Equal(t, rmiAnswerSendMailOK, senderConn.messages(t)[0].ID)
	notifications := receiverConn.messages(t)
	require.Len(t, notifications, 2)
	require.Equal(t, rmiSendMailNotify, notifications[0].ID)
	newID := binary.LittleEndian.Uint64(notifications[0].Body)
	rows = readList(receiver, receiverConn, rmiRequestMailInbox, rmiSendMailInbox, 2)
	require.Equal(t, newID, binary.LittleEndian.Uint64(rows))
}
