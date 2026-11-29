package proudnet

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
)

// TestMain runs every test with the wire check collecting: each message the
// tests make the server send is parsed against the client's layout, and the
// mismatches are listed at the end (WIRE_STRICT=1 fails the run on them).
func TestMain(m *testing.M) {
	var mu sync.Mutex
	var problems []string
	wireReport = func(p string) {
		mu.Lock()
		problems = append(problems, p)
		mu.Unlock()
	}
	wireBody = recordFields
	code := m.Run()
	if path := os.Getenv("WIRE_FIELDS"); path != "" {
		writeFieldReport(path)
	}
	var s2c []string
	for _, p := range problems {
		if strings.HasPrefix(p, "s2c") {
			s2c = append(s2c, p)
		}
	}
	sort.Strings(s2c)
	if len(s2c) > 0 {
		fmt.Printf("wire check: %d server message(s) do not match the client layout:\n", len(s2c))
		for _, p := range s2c {
			fmt.Println("  " + p)
		}
		if os.Getenv("WIRE_STRICT") == "1" && code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}
