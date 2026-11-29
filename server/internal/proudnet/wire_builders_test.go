package proudnet

import (
	"testing"
	"time"

	"go-service-template/internal/models"
	"go-service-template/pkg/logger"

	"github.com/stretchr/testify/mock"
)

// TestEveryBuilderMatchesTheClient builds each server message body from
// realistic data and parses it against the client's layout (wirespec.json).
func TestEveryBuilderMatchesTheClient(t *testing.T) {
	player := models.Player{
		SteamID: "76561198000200001", Name: "Raven", ClanName: "raven", Level: 12, Exp: 123456,
		Point: 5000, Cash: 100,
		Records: models.Records{
			PvP:  models.PvPRecord{Games: 10, Win: 6, Lose: 4, Kill: 50, Death: 30, Headshot: 7},
			PvE:  models.PvERecord{Games: 3, Complete: 2, NpcKill: 80, Death: 4},
			Hit:  models.HitRecord{Head: 3, Arms: 4, Body: 5, Legs: 6, Miss: 7},
			Maps: []models.MapRecord{{Map: 515, Win: 2, Lose: 1, Kill: 20, Death: 6}},
		},
		Inventory: []models.InventoryItem{{Serial: 1, ItemIndex: 21600102, Value: 1}, {Serial: 2, ItemIndex: 48500301, Value: 3}},
	}
	player.Progress.Medals = []uint16{1, 5}
	player.Progress.Quests = []models.QuestState{{}}
	clan := models.Clan{Name: "raven", Master: player.SteamID, Notice: "hi", Intro: "intro", Level: 2,
		Members:    []models.ClanMember{{MemberID: 1, SteamID: player.SteamID, Name: "Raven", Rank: models.ClanRankMaster}},
		Applicants: []models.ClanApplicant{{ApplicantID: 3, SteamID: "2", Name: "x", AppliedAt: time.Now()}}}
	room := &Room{Number: 7, Title: "fun", MapIndex: 515, MapName: "TAM_Rooftop", MaxUsers: 16, DisplayModeIndex: 1,
		RoundLimit: 1, ObjectiveLimit: 100, LeaderID: 1, Public: true,
		Users: []RoomUser{{ID: 1, Name: "Raven", ClanName: "raven", Team: 1, Level: 12}, {ID: 2, Name: "x", Team: 2}}}
	log := &logger.Mock{}
	log.On("Info", mock.Anything).Return()
	lobby := &Lobby{logger: log, catalog: loadCatalog(t), rooms: NewRoomRegistry(), queue: newRankedQueue()}
	member := makeClanMemberWire(clan.Members[0], player, clanMemberPresence{Online: true})
	mail := models.Mail{ID: 99, FromName: "a", ToName: "b", Title: "t", Body: "b", SentAt: time.Now()}
	fn := func(uint32) byte { return 0 }

	cases := []struct {
		id   uint16
		body []byte
	}{
		{0x75CD, notifyCharacter(player)},
		{0x75CE, notifyRecord(player)},
		{0x75CF, hitRow(player.Records.Hit)},
		{0x75D1, append(notifyCharacter(player), 1)},
		{0x75D2, searchUserClan(clan, 1, 0)},
		{0x75DB, mapQuestList(player)},
		{0x75DD, medalList(player.Progress.Medals)},
		{0x75DE, questList(player.Progress.Quests)},
		{0x77BF, questList(player.Progress.Quests)},
		{0x78E9, mapQuestList(player)},
		{0x79B1, medalList(player.Progress.Medals)},
		{0x76F7, itemList(player.Inventory, fn)},
		{0x76F8, appendItem(nil, player.Inventory[0], 0)},
		{0x76FB, slotList(player)},
		{0x76FC, slotRow(models.AttachedItem{ParentSerial: 1, ChildSerial: 2, Slot: 0x51}, 1, 1)},
		{0x76FE, itemValueRow(player.Inventory[1])},
		{0x76FF, equipSlotList(player)},
		{0x7701, customEquipList(player)},
		{0x7702, customEquipRow(models.AttachedItem{ParentSerial: 1, ChildSerial: 2}, 1)},
		{0x775A, u32List([]uint32{1, 2})},
		{0x8B1A, append(EncodeVarInt(1), roomInfo(room)...)},
		{0x8B1B, roomInfo(room)},
		{0x8B2A, append(EncodeVarInt(1), appendLobbyUser(nil, player)...)},
		{0x8B2B, appendLobbyUser(nil, player)},
		{0x8D05, roomInfo(room)},
		{0x8D06, roomMapInfo(room)},
		{0x8D0A, roomUserList(room.Members())},
		{0x8D0B, appendRoomUser(nil, room.Users[0])},
		{0x8D10, teamList(room.Members())},
		{0x8D20, append(EncodeVarInt(1), appendInviteUser(nil, player)...)},
		{0x8D24, roomInvite(room)},
		{0x8D25, modeMapList(lobby.modeMapCounts())},
		{0x8D26, appendModeMap(nil, modeMapKey{1, 515}, 3)},
		{0x8D2B, lobby.openMapList()},
		{0x8D2C, openMapInfo(room)},
		{0x8D2E, lobby.matchWaitRow(5 * time.Second)},
		{0x9057, notifyGameStartRow("1.2.3.4", 27889, 1, 77)},
		{0x9219, matchMapInfo(room)},
		{0x921B, lobby.inGameItemRow()},
		{0x921C, notifyHostServerRow("1.2.3.4", 27889, true, false)},
		{0x921D, gameUserList(room.Members(), nil)},
		{0x9221, userResultList(room.Members())},
		{0x9249, notifyDeathRow([]byte{1, 2, 0, 1, 0x0B, 0xBC, 0x01, 0, 0, 1})},
		{0x94D5, notifyChatRow("Raven", "hello", chatTypeDefault, 0)},
		{0x94D5, noticeRow("notice")},
		{0x9CAC, appendUint16(appendMail(nil, mail), 1)},
		{0xA05E, friendRequestList(player, nil)},
		{0xA064, appendFriendInfo(nil, models.Friend{FriendID: 1, SteamID: "2"}, player, clan, Presence{Online: true})},
		{0xA06C, append(appendUint16(nil, 1), roomInvite(room)...)},
		{0xA074, notifyUserClanInfoRow(1, clan)},
		{0xA60B, appendClanInfo(nil, clan)},
		{0xA60D, appendRequestClanInfo(nil, clan, "2")},
		{0xA60F, clanMemberList([]clanMemberWire{member})},
		{0xA610, appendClanMember(nil, member)},
		{0xA616, clanRequestList(clan.Applicants, map[string]models.Player{"2": {Name: "x"}})},
		{0xA617, appendClanRequest(nil, clan.Applicants[0], models.Player{Name: "x"})},
		{0xA61A, clanInfoList([]models.Clan{clan})},
		{0xA641, memberPositionRow(clan.Members[0])},
		{0xA642, makeClanMemberCounts(clan).row()},
		{0xA64F, clanChatRow("Raven", "hi")},
		{0xA653, checkMarkVerdict(true)},
		{0xA657, appendClanMark(nil, clan)},
		{0x921E, appendGameUser(nil, 1, room.Users[0], userGradeManager)},
		{0x9229, teamScoreRow(2, 1)},
		{rmiNotifyUserGrade, []byte{userGradeManager}},
		{rmiNotifyOption, optionRow(models.Player{})},
		{rmiNotifyGhostKing, []byte{3}},
		{rmiNotifyEventBuffList, buffList(nil)},
		{rmiNotifyClearEventBuff, nil},
		{rmiAnswerRecipeOpenNewOK, nil},
		{rmiAnswerPerkOpenNewOK, nil},
		// Rows only sent to matches, rooms or other players, which the other
		// tests never trigger through a session.
		{0x9CAF, appendUint16(appendMail(nil, mail), 0)},
		{0x9E9C, appendUint16(appendMail(nil, models.Mail{ID: 5, Gift: true, FromName: "a", ToName: "b", Body: "b", ItemIndex: 48500302, SentAt: time.Now()}), 0)},
		{0xA645, append(appendUint16(nil, 1), roomInvite(room)...)},
		{0xA06C, append(appendUint16(nil, 1), roomInvite(room)...)},
		{0xA061, appendFriendRequest(nil, models.FriendRequest{RequestID: 4, SteamID: "2"}, player)},
		{0xA612, appendClanMemberRecord(appendUint16(nil, 1), member.PvP)},
		{0xA613, appendClanMemberRecord(appendUint16(nil, 1), member.ClanRecord)},
		{0xA611, append(appendUint16(nil, 1), member.Level)},
		{0x94E6, append(appendUint32(WriteProudString(nil, "Raven"), 48500302), 3)},
		{0x9222, appendUint32(appendUint16(appendUint16(append(EncodeVarInt(1), 1), 200), 80), 0)},
		{0xA82F, append(appendUint32(nil, 7000001), 2)},
		{0x9C45 + 0x68, nil}, // placeholder removed below
	}
	mapRow, ok := mapQuestInfo(player, 515)
	if !ok {
		t.Fatal("no map row for 515")
	}
	cases = append(cases[:len(cases)-1], struct {
		id   uint16
		body []byte
	}{0x78EA, mapRow})
	for _, c := range cases {
		if problem := checkWire("s2c", c.id, c.body); problem != "" {
			t.Errorf("%s body=%x", problem, c.body)
		}
	}
}

func TestGiftRowMatchesTheClient(t *testing.T) {
	gift := models.Mail{ID: 5, Gift: true, FromName: "a", ToName: "b", Body: "b", ItemIndex: 48500302, SentAt: time.Now()}
	if problem := checkWire("s2c", 0x9E99, appendUint16(appendMail(nil, gift), 1)); problem != "" {
		t.Error(problem)
	}
}
