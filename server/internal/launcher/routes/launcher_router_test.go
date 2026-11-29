package launcher_test

import (
	"fmt"
	"go-service-template/internal/assets"
	"go-service-template/internal/auth"
	"go-service-template/internal/catalog"
	"go-service-template/internal/configuration"
	launcherRouter "go-service-template/internal/launcher/routes"
	"go-service-template/internal/repositories"
	"go-service-template/internal/services"
	"go-service-template/pkg/clock"
	"go-service-template/pkg/logger"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
)

func TestLauncherRouter(t *testing.T) {
	Logger := logger.New(
		"Foo",
		clock.Mock{},
		true,
	)
	config, _ := configuration.Load()
	gameCatalog, _ := catalog.Load()
	app := fiber.New()
	playerService := services.NewPlayerService(repositories.NewMemoryPlayerRepository(), gameCatalog, 50000, 50000)
	codes := auth.NewLoginCodes(time.Minute, true)
	launcherRouter.RegisterRoutes(app, Logger, config, playerService, auth.NewMock(Logger), codes)

	cases := []struct {
		name     string
		target   string
		expected int
	}{
		{"Steam auth issues code", "/dialog/oauth/authorize?steam_id=76561198000100001&steam_session_ticket=abc&state=xyz&redirect_url=http://127.0.0.1:8080/code2token.php", 302},
		{"Missing steam_id fails validation", "/dialog/oauth/authorize?state=xyz", 400},
		{"Non-numeric steam_id fails validation", "/dialog/oauth/authorize?steam_id=abc&state=xyz", 400},
		{"Launcher run outside Steam gets the start-from-Steam page", "/dialog/oauth?response_type=code&state=xyz&client_id=x&redirect_uri=http://127.0.0.1:8080/content_only_launcher&", 200},
		{"Non-numeric steam_id on the login page still fails", "/dialog/oauth?steam_id=abc&state=xyz", 400},
		{"Code2Token refuses a code it never issued", "/code2token.php?state=xyz&code=0123", 401},
		{"Callback refuses a missing code", "/content_only_launcher?state=xyz", 401},
		{"Notice is served", "/fogame/notice", 200},
		{"LivePatch config is served", "/LivePatch/Launcher/Config.xml", 200},
		{"Prerequisite catalog is served", "/LivePatch/ClientFear/PrerequisiteList.xml", 200},
		{"Steam prerequisite catalog is served", "/LivePatch/ClientFear/steam_prerequisitelist.xml", 200},
		{"Windows-cased package is served", "/LivePatch/ClientFear/Prerequisite/Game/GameServer.dll.pd", 200},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if strings.Contains(tc.name, "rerequisite") || strings.Contains(tc.name, "package") {
				// The public kit has no embedded patch packages (see GUIDE.md).
				if _, err := assets.FS.ReadFile("public/LivePatch/PrerequisiteList.xml"); err != nil {
					t.Skip("no embedded LivePatch packages")
				}
			}
			resp, err := app.Test(httptest.NewRequest("GET", tc.target, nil))
			assert.Nil(t, err, fmt.Sprintf("Expected no error, but got '%s'", err))
			assert.Equal(t, tc.expected, resp.StatusCode)
		})
	}
}

// A launcher login hands out a fresh code that works for that Steam ID's game
// login once.
func TestLauncherLoginCode(t *testing.T) {
	Logger := logger.New("Foo", clock.Mock{}, true)
	config, _ := configuration.Load()
	gameCatalog, _ := catalog.Load()
	app := fiber.New()
	playerService := services.NewPlayerService(repositories.NewMemoryPlayerRepository(), gameCatalog, 50000, 50000)
	codes := auth.NewLoginCodes(time.Minute, true)
	launcherRouter.RegisterRoutes(app, Logger, config, playerService, auth.NewMock(Logger), codes)

	const steamID = "76561198000100001"
	resp, err := app.Test(httptest.NewRequest("GET", "/dialog/oauth/authorize?steam_id="+steamID+"&steam_session_ticket=abcd&state=xyz&redirect_url=http://127.0.0.1:8080/code2token.php", nil))
	assert.Nil(t, err)
	assert.Equal(t, 302, resp.StatusCode)
	location, _ := url.Parse(resp.Header.Get("Location"))
	code := location.Query().Get("code")
	assert.Len(t, code, 64)

	for _, target := range []string{"/code2token.php?state=xyz&code=" + code, "/content_only_launcher?state=xyz&code=" + code} {
		resp, err := app.Test(httptest.NewRequest("GET", target, nil))
		assert.Nil(t, err)
		assert.Less(t, resp.StatusCode, 400, target)
	}

	assert.ErrorIs(t, codes.Redeem(code, "76561190000000000"), auth.ErrCodeMismatch)
	assert.NoError(t, codes.Redeem(code, steamID))
	assert.ErrorIs(t, codes.Redeem(code, steamID), auth.ErrUnknownCode, "a code works once")
}
