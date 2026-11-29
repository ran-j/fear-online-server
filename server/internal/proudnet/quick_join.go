package proudnet

import (
	"encoding/binary"
	"fmt"
)

// 0x8CAB RequestQuickJoin [u8 mode][u16 map][u16] -> 0x8D29, or
// 0x8D2A [u8][u16][u32] when no room fits. On success the normal room-join
// pushes follow, exactly as if the player had picked the room.
const (
	rmiRequestQuickJoin    uint16 = 0x8CAB
	rmiAnswerQuickJoinOK   uint16 = 0x8D29
	rmiAnswerQuickJoinFail uint16 = 0x8D2A
)

func (l *Lobby) quickJoin(session *Session, msg Message) error {
	var mode byte
	var mapIndex uint16
	if len(msg.Body) >= 3 {
		mode = msg.Body[0]
		mapIndex = binary.LittleEndian.Uint16(msg.Body[1:3])
	}
	room := l.pickQuickJoin(mode, uint32(mapIndex))
	if room == nil {
		l.logger.Info(fmt.Sprintf("lobby: quick join mode=%d map=%d found no open room", mode, mapIndex))
		body := append([]byte{mode}, appendUint16(nil, mapIndex)...)
		return session.SendPlain(Message{ID: rmiAnswerQuickJoinFail, Body: appendUint32(body, reasonNoRoomFound)})
	}
	if err := session.SendPlain(Message{ID: rmiAnswerQuickJoinOK}); err != nil {
		return err
	}
	join := appendUint16(nil, room.Number)
	join = WriteProudString(join, "")
	return l.joinRoom(session, Message{ID: rmiRequestRoomJoin, Body: join})
}

// pickQuickJoin prefers a room on the asked map, then the asked mode, then any
// open room. Open means public, no password, a free seat and no match running.
func (l *Lobby) pickQuickJoin(mode byte, mapIndex uint32) *Room {
	var byMode, any *Room
	for _, room := range l.rooms.List() {
		room.mu.RLock()
		open := room.Public && room.Password == "" && len(room.Users) < int(room.MaxUsers)
		roomMap, roomMode := room.MapIndex, uint8(l.mapMode(room)) // the client's mode is the MapMode
		room.mu.RUnlock()
		if !open || len(l.matches.in(room.Number)) > 0 {
			continue
		}
		switch {
		case mapIndex != 0 && roomMap == mapIndex:
			return room
		case mode != 0 && roomMode == mode && byMode == nil:
			byMode = room
		case any == nil:
			any = room
		}
	}
	if byMode != nil {
		return byMode
	}
	return any
}
