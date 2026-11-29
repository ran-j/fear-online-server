package proudnet

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
)

// Field coverage: every server message the tests make is walked field by
// field against the client's layout, and each field remembers whether it was
// ever non-zero. A field that is always zero is either really unused or a
// value the server never fills in (results flags, gear looks, the channel
// user count were all such fields). WIRE_FIELDS=path writes the report.
type fieldSeen struct {
	kind    string
	nonzero bool
}

var (
	fieldMu     sync.Mutex
	fieldSeenBy = map[uint16]map[string]*fieldSeen{}
	fieldMsgs   = map[uint16]int{}
)

func recordFields(dir string, msg Message) {
	if dir != "s2c" {
		return
	}
	wireSpecOnce.Do(loadWireSpec)
	spec, ok := wireSpec["s2c"][msg.ID]
	if !ok || spec.fmt == nil {
		return
	}
	fieldMu.Lock()
	defer fieldMu.Unlock()
	fieldMsgs[msg.ID]++
	m := fieldSeenBy[msg.ID]
	if m == nil {
		m = map[string]*fieldSeen{}
		fieldSeenBy[msg.ID] = m
	}
	walkFields(spec.fmt, msg.Body, 0, "", m)
}

func walkFields(toks []wireTok, body []byte, off int, prefix string, m map[string]*fieldSeen) int {
	lastScalar, haveScalar := 0, false
	for i, tok := range toks {
		name := fmt.Sprintf("%s%d", prefix, i)
		mark := func(nonzero bool) {
			f := m[name]
			if f == nil {
				f = &fieldSeen{kind: tok.kind}
				m[name] = f
			}
			f.nonzero = f.nonzero || nonzero
		}
		switch tok.kind {
		case "scalar":
			v, n, err := DecodeVarInt(body, off)
			if err != nil {
				return -1
			}
			off += n
			lastScalar, haveScalar = v, true
			continue
		case "str":
			v, n, err := DecodeVarInt(body, off)
			if err != nil || v < 0 || off+n+2*v > len(body) {
				return -1
			}
			mark(v > 0)
			off += n + 2*v
		case "loop":
			if !haveScalar {
				return -1
			}
			for k := 0; k < lastScalar; k++ {
				if off = walkFields(tok.loop, body, off, name+".", m); off < 0 {
					return -1
				}
			}
		default:
			if tok.size == 0 || off+tok.size > len(body) {
				return -1
			}
			nz := false
			for _, b := range body[off : off+tok.size] {
				nz = nz || b != 0
			}
			mark(nz)
			off += tok.size
		}
		haveScalar = false
	}
	return off
}

func writeFieldReport(path string) {
	fieldMu.Lock()
	defer fieldMu.Unlock()
	var ids []int
	for id := range fieldMsgs {
		ids = append(ids, int(id))
	}
	sort.Ints(ids)
	var b strings.Builder
	for _, id := range ids {
		m := fieldSeenBy[uint16(id)]
		var zero []string
		for name, f := range m {
			if !f.nonzero {
				zero = append(zero, name+":"+f.kind)
			}
		}
		if len(zero) == 0 {
			continue
		}
		sort.Strings(zero)
		fmt.Fprintf(&b, "%04X %s (%d sent): always zero: %s\n", id, wireSpec["s2c"][uint16(id)].name, fieldMsgs[uint16(id)], strings.Join(zero, " "))
	}
	var seen []string
	for _, id := range ids {
		seen = append(seen, fmt.Sprintf("%04X", id))
	}
	fmt.Fprintf(&b, "SEEN %s\n", strings.Join(seen, " "))
	_ = os.WriteFile(path, []byte(b.String()), 0o644)
}
