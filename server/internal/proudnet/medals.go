package proudnet

import (
	"fmt"
	"strings"

	"go-service-template/internal/models"
	"go-service-template/internal/services"
)

// Medals and challenges.
//
// The client's "challenges" are the Quest module (ZNetwork's
// Send_CHELLENGE_CLEAR is QuestC2S::RequestQuestClear 0x778A), and their
// rows come from ./CSV/Challenges.csv, which this server authors. The stock
// client never calls Send_CHELLENGE_CLEAR and never registers the
// CHELLENGE_CLEAR_SUCCESS / FAIL callbacks, so AnswerQuestClear 0x77BD /
// 0x77BE must never be sent: the stub would call a null pointer. The server
// counts progress itself from match results instead.
//
//	0x797D MedalC2S::RequestLogin (empty) -> 0x79AF, part of the login chain
//	       (medal -> quest -> clan)
//	0x79B1 SendMedalList   varint(count) {[16 bytes][u16 medal][u8]}
//	0x79B2 NotifyGetMedal  [u16 medal]   adds one medal to the client's set
//	0x75DD SendSearchUserMedalList, 0x75DE SendSearchUserQuestList: the same
//	       rows for a searched player's profile.
const (
	rmiMedalRequestLogin       uint16 = 0x797D
	rmiMedalAnswerLogin        uint16 = 0x79AF
	rmiSendMedalList           uint16 = 0x79B1
	rmiNotifyGetMedal          uint16 = 0x79B2
	rmiSendSearchUserMedalList uint16 = 0x75DD
	rmiSendSearchUserQuestList uint16 = 0x75DE
	medalRowKeyBytes                  = 16
)

func medalList(medals []uint16) []byte {
	body := EncodeVarInt(len(medals))
	for _, medal := range medals {
		body = append(body, make([]byte, medalRowKeyBytes)...)
		body = appendUint16(body, medal)
		body = append(body, 1)
	}
	return body
}

func (p *Progression) medalLogin(session *Session, _ Message) error {
	player, ok := resolvePlayer(session)
	if ok {
		if err := session.SendPlain(Message{ID: rmiSendMedalList, Body: medalList(player.Progress.Medals)}); err != nil {
			return err
		}
	}
	return session.SendPlain(Message{ID: rmiMedalAnswerLogin})
}

// pushChallengeClears tells a player's lobby connection about the challenge
// phases a match completed: the medal, the new quest step and a chat line.
func pushChallengeClears(session *Session, player models.Player, clears []services.ChallengeClear) {
	if len(clears) == 0 {
		return
	}
	for _, c := range clears {
		if c.Medal != 0 {
			_ = session.SendPlain(Message{ID: rmiNotifyGetMedal, Body: appendUint16(nil, c.Medal)})
		}
		_ = session.SendPlain(Message{ID: rmiNotifyChat, Body: noticeRow(challengeLine(c))})
	}
	_ = session.SendPlain(Message{ID: rmiSendQuestList, Body: questList(player.Progress.Quests)})
}

func challengeLine(c services.ChallengeClear) string {
	parts := []string{}
	if c.Exp > 0 {
		parts = append(parts, fmt.Sprintf("+%d EXP", c.Exp))
	}
	if c.Point > 0 {
		parts = append(parts, fmt.Sprintf("+%d Point", c.Point))
	}
	if c.Item != 0 {
		parts = append(parts, "a reward item")
	}
	if c.Medal != 0 {
		parts = append(parts, "a medal")
	}
	line := fmt.Sprintf("Challenge complete: %s", c.Name)
	if len(parts) > 0 {
		line += " (" + strings.Join(parts, ", ") + ")"
	}
	return line
}

// challengeReport is the /challenges chat answer: one line per challenge.
func challengeReport(list []services.ChallengeProgress) []string {
	lines := make([]string, 0, len(list))
	for _, item := range list {
		ch, st := item.Challenge, item.State
		if int(st.Phase) >= len(ch.Count) {
			lines = append(lines, fmt.Sprintf("%s: done (%d)", ch.Names[len(ch.Names)-1], st.Count))
			continue
		}
		lines = append(lines, fmt.Sprintf("%s: %d/%d", ch.Names[st.Phase], st.Count, ch.Count[st.Phase]))
	}
	return lines
}
