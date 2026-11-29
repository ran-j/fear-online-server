package launcher

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"go-service-template/internal/assets"
	"go-service-template/internal/configuration"

	"github.com/gofiber/fiber/v2"
)

func TestPatchOverlayOverrideAndEmbeddedFallback(t *testing.T) {
	needLivePatch(t)
	root := t.TempDir()
	manifest := utf16LEWithBOM("<FileDataList/>")
	if err := os.WriteFile(filepath.Join(root, "PrerequisiteList.xml"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	packageDir := filepath.Join(root, "ClientFear", "Prerequisite", "game", "worlds")
	if err := os.MkdirAll(packageDir, 0700); err != nil {
		t.Fatal(err)
	}
	payload := []byte("test overlay payload")
	if err := os.WriteFile(filepath.Join(packageDir, "test.wld.pd"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	fallback, err := assets.FS.ReadFile("public/LivePatch/ClientFear/Prerequisite/e3.arch01.pd")
	if err != nil {
		t.Fatal(err)
	}

	h := &Handler{config: &configuration.AppConfig{PatchOverlayDir: root}}
	app := fiber.New()
	app.Get("/LivePatch/*", h.PatchFile)
	for _, tc := range []struct {
		url, contentType string
		body             []byte
	}{
		{"/LivePatch/ClientFear/steam_prerequisitelist.xml", "text/xml; charset=utf-16", manifest},
		{"/LivePatch/ClientFear/Prerequisite/Game/Worlds/TEST.WLD.pd", "application/octet-stream", payload},
		{"/LivePatch/ClientFear/Prerequisite/e3.arch01.pd", "application/octet-stream", fallback},
	} {
		t.Run(tc.url, func(t *testing.T) {
			response, err := app.Test(httptest.NewRequest(http.MethodGet, tc.url, nil))
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != tc.contentType || !bytes.Equal(body, tc.body) {
				t.Fatalf("unexpected response: status %d, type %q, body length %d", response.StatusCode, response.Header.Get("Content-Type"), len(body))
			}
		})
	}
}
