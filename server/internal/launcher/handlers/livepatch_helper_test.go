package launcher

import (
	"testing"

	"go-service-template/internal/assets"
)

// needLivePatch skips tests of the built-in launcher patch packages when they
// are not there. The public kit ships without them: they are modified game
// files, which each server owner builds from their own copy of the game
// (see GUIDE.md, "Client patches").
func needLivePatch(t *testing.T) {
	t.Helper()
	if _, err := assets.FS.ReadFile("public/LivePatch/PrerequisiteList.xml"); err != nil {
		t.Skip("no embedded LivePatch packages (public kit)")
	}
}
