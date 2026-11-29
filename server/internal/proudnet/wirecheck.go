package proudnet

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sync"
)

// Wire check. wirespec.json holds the layout of every RMI the stock client
// reads (server -> client, from ZNetwork's stub readers) and sends (client ->
// server, from its proxies), extracted from ZNetwork.dll. Each message the
// server sends or receives is parsed against it; a body that does not parse
// exactly is logged once per message and reason, so a wrong layout shows up
// in the server log from normal play instead of as a frozen menu.
//
// Layout tokens: u8 u16 u32 u32a u64 bN (N raw bytes), scalar (ProudNet
// compressed int), str (scalar length + UTF-16), ["loop", [...]] (repeated
// as many times as the scalar just before it says).

//go:embed wirespec.json
var wireSpecJSON []byte

// wireKnownDifferent are layouts the server deliberately does not follow.
var wireKnownDifferent = map[uint16]string{
	// NotifyGameStart / NotifyGameIntrude: the client reads [addr][u16][UserKey
	// u32 u8 guid16]; the server sends no u16, so the client takes the user
	// id's low half as that u16 and the key shifts by two bytes. Its echo in
	// RequestGameStart 0x9089 shifts back, which is how the match flow was
	// confirmed in game (see userIndex). Changing it needs an in-game test.
	0x9057: "game start ticket layout",
	0x9058: "game start ticket layout",
	// Dedi AnswerJoinPingSuccess: the LokiServer reads nothing; the server
	// echoes the ping body, which the reader ignores (confirmed working).
	0x9443: "dedicated join ping echo",
}

type wireTok struct {
	kind string
	size int
	loop []wireTok
}

type wireMsg struct {
	name string
	fmt  []wireTok // nil: layout not resolved, not checked
}

var (
	wireSpecOnce sync.Once
	wireSpec     map[string]map[uint16]wireMsg

	wireMu       sync.Mutex
	wireReported = map[string]bool{}
	// wireReport receives each first-seen mismatch; set by the server (log)
	// and by tests (collect).
	wireReport func(string)
	// wireSeen, when set (tests), sees every message checked.
	wireSeen func(dir string, id uint16)
	// wireBody, when set (tests), sees every message body checked.
	wireBody func(dir string, msg Message)
)

func loadWireSpec() {
	var raw map[string]map[string]struct {
		Name string          `json:"name"`
		Fmt  json.RawMessage `json:"fmt"`
	}
	if err := json.Unmarshal(wireSpecJSON, &raw); err != nil {
		panic("wirespec.json: " + err.Error())
	}
	wireSpec = map[string]map[uint16]wireMsg{}
	for dir, msgs := range raw {
		wireSpec[dir] = map[uint16]wireMsg{}
		for idHex, m := range msgs {
			var id uint16
			fmt.Sscanf(idHex, "%X", &id)
			var v interface{}
			_ = json.Unmarshal(m.Fmt, &v)
			msg := wireMsg{name: m.Name}
			if list, ok := v.([]interface{}); ok {
				msg.fmt = parseWireToks(list)
			}
			wireSpec[dir][id] = msg
		}
	}
}

func parseWireToks(list []interface{}) []wireTok {
	out := make([]wireTok, 0, len(list))
	for _, item := range list {
		switch t := item.(type) {
		case string:
			tok := wireTok{kind: t}
			switch t {
			case "u8":
				tok.size = 1
			case "u16":
				tok.size = 2
			case "u32", "u32a":
				tok.size = 4
			case "u64":
				tok.size = 8
			default:
				if len(t) > 1 && t[0] == 'b' {
					fmt.Sscanf(t[1:], "%d", &tok.size)
				}
			}
			out = append(out, tok)
		case []interface{}:
			if len(t) == 2 {
				if inner, ok := t[1].([]interface{}); ok {
					out = append(out, wireTok{kind: "loop", loop: parseWireToks(inner)})
				}
			}
		}
	}
	return out
}

// wireParse walks toks over body from off; it returns the new offset or an
// error describing where the body stopped matching.
func wireParse(toks []wireTok, body []byte, off int) (int, error) {
	lastScalar, haveScalar := 0, false
	for i, tok := range toks {
		switch tok.kind {
		case "scalar":
			v, n, err := DecodeVarInt(body, off)
			if err != nil {
				return off, fmt.Errorf("field %d (scalar) at byte %d: %v", i, off, err)
			}
			off += n
			lastScalar, haveScalar = v, true
			continue
		case "str":
			v, n, err := DecodeVarInt(body, off)
			if err != nil || v < 0 || off+n+2*v > len(body) {
				return off, fmt.Errorf("field %d (str) at byte %d does not fit", i, off)
			}
			off += n + 2*v
		case "loop":
			if !haveScalar {
				return off, nil // count not in the stream ahead of it: stop checking
			}
			if lastScalar < 0 || lastScalar > 100000 {
				return off, fmt.Errorf("field %d (list) count %d", i, lastScalar)
			}
			for k := 0; k < lastScalar; k++ {
				var err error
				if off, err = wireParse(tok.loop, body, off); err != nil {
					return off, fmt.Errorf("list item %d: %v", k, err)
				}
			}
		default:
			if tok.size == 0 {
				return off, nil // unknown token: stop checking
			}
			if off+tok.size > len(body) {
				return off, fmt.Errorf("field %d (%s) at byte %d: body ends at %d", i, tok.kind, off, len(body))
			}
			off += tok.size
		}
		haveScalar = false
	}
	return off, nil
}

// checkWire reports why body does not match the client's layout for id in
// direction dir ("s2c" or "c2s"), or "" if it matches or is not checked.
func checkWire(dir string, id uint16, body []byte) string {
	if dir == "s2c" && wireKnownDifferent[id] != "" {
		return ""
	}
	wireSpecOnce.Do(loadWireSpec)
	msg, ok := wireSpec[dir][id]
	if !ok || msg.fmt == nil {
		return ""
	}
	end, err := wireParse(msg.fmt, body, 0)
	if err != nil {
		return fmt.Sprintf("%s 0x%04X %s: %v (len %d)", dir, id, msg.name, err, len(body))
	}
	// A request longer than its extracted layout is not a problem (the proxy
	// extractor misses some trailing fields; handlers read what they need), so
	// trailing bytes only count for what the server sends.
	if end != len(body) && dir == "s2c" && !wireStopsEarly(msg.fmt) {
		return fmt.Sprintf("%s 0x%04X %s: %d trailing byte(s) after %d (len %d)", dir, id, msg.name, len(body)-end, end, len(body))
	}
	return ""
}

// wireStopsEarly reports whether checking stops before the end of the layout
// (a list without a count ahead of it, or an unknown token), in which case
// trailing bytes prove nothing.
func wireStopsEarly(toks []wireTok) bool {
	prevScalar := false
	for _, tok := range toks {
		switch {
		case tok.kind == "loop" && !prevScalar:
			return true
		case tok.kind == "loop":
			if wireStopsEarly(tok.loop) {
				return true
			}
		case tok.kind != "scalar" && tok.kind != "str" && tok.size == 0:
			return true
		}
		prevScalar = tok.kind == "scalar"
	}
	return false
}

// observeWire checks one message and reports a mismatch the first time it is
// seen.
func observeWire(dir string, msg Message) {
	if hook := wireSeen; hook != nil {
		hook(dir, msg.ID)
	}
	if hook := wireBody; hook != nil {
		hook(dir, msg)
	}
	report := wireReport
	if report == nil {
		return
	}
	problem := checkWire(dir, msg.ID, msg.Body)
	if problem == "" {
		return
	}
	key := fmt.Sprintf("%s %04X", dir, msg.ID)
	wireMu.Lock()
	seen := wireReported[key]
	wireReported[key] = true
	wireMu.Unlock()
	if !seen {
		report(fmt.Sprintf("%s body=%x", problem, truncateHex(msg.Body)))
	}
}

func truncateHex(b []byte) []byte {
	if len(b) > 64 {
		return b[:64]
	}
	return b
}
