package proudnet

import (
	"encoding/json"
	"os"
	"sync"
	"time"
)

// auditFile records every match start / end and every payout, one JSON object
// per line, so an admin can trace where currency and items came from. The
// listen host is a player's PC, so the log is the server's record of what it
// was told and what it paid.
const auditFile = "audit.jsonl"

type auditLog struct {
	mu   sync.Mutex
	path string
}

func newAuditLog(path string) *auditLog { return &auditLog{path: path} }

func (a *auditLog) log(event string, fields map[string]interface{}) {
	if a == nil || a.path == "" {
		return
	}
	entry := map[string]interface{}{"at": time.Now().UTC().Format(time.RFC3339), "event": event}
	for k, v := range fields {
		entry[k] = v
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	f, err := os.OpenFile(a.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}
