package proudnet

// The client asks permission for these actions and only needs an ack back.
// Profile tabs (0x759A-0x759E), mission / quest login (0x7725 / 0x7789) and
// mail login (0x9C41) and medal login (0x797D) have real handlers in
// progression.go, mail.go and medals.go.
var staticResponses = map[uint16]response{
	0x75F9: {answer: 0x762B},
	0x765D: {answer: 0x768F},
	0x765F: {answer: 0x7694},
	0x7919: {answer: 0x794B},
	// 0xA411 ClanC2S::RequestLogin is answered in clan_extras.go (it carries a flag).
	// 0xA412 ClanC2S::RequestOpenState is answered in clan.go (it also sends
	// the search page's current clan list).
	0xA413: {answer: 0xA609, destination: 4}, // ClanC2S::RequestCloseState: CloseSuccess [u8 destination]

	// CloseSuccess requires a destination: 4 = lobby, 5 = room.
	// ZNetwork callbacks: 0x100679A0 / 0x1007B140 / 0x10078330.
	0x9859: {answer: 0x98BD},                 // ItemC2S::RequestOpen
	0x985A: {answer: 0x98BF, destination: 4}, // ItemC2S::RequestClose
	0x99E9: {answer: 0x9A4D},                 // RecipeC2S::RequestOpen
	0x99EB: {answer: 0x9A51, destination: 4}, // RecipeC2S::RequestClose
	0x9AB1: {answer: 0x9B15},                 // PerkC2S::RequestOpen
	0x9AB3: {answer: 0x9B19, destination: 4}, // PerkC2S::RequestClose
	0xA7F9: {answer: 0xA82B},                 // CapsuleC2S::RequestOpen
	0xA7FA: {answer: 0xA82D, destination: 4}, // CapsuleC2S::RequestClose
	// RecipeC2S / PerkC2S RequestOpenNew (0x99EA / 0x9AB2) carry the NEW badge
	// flag and are handled in progression.go.

	// Acknowledge-only requests the client really sends (found by comparing
	// ZNetwork's request table with the server's handlers).
	0x909F: {answer: 0x9267}, // GameC2S::RequestHitCount (no sender found; hit counts come as 0x9028)
	0x8AB4: {answer: 0x8B31}, // LobbyC2S::RequestRefreshClanRoomList
}

var empty = []byte{0x00}

func NewGameActionHandle(server *Server) {
	for request, resp := range staticResponses {
		resp := resp
		server.Handle(request, func(session *Session, _ Message) error {
			body := resp.body
			if resp.destination != 0 {
				destination := resp.destination
				if sessionRoom(session) != nil {
					destination = 5
				}
				body = []byte{destination}
			}
			return session.SendPlain(Message{ID: resp.answer, Body: body})
		})
	}
}
