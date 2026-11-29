package launcher

import (
	"context"
	"html"
	"html/template"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go-service-template/internal/assets"
	"go-service-template/internal/auth"
	"go-service-template/internal/configuration"
	"go-service-template/internal/services"
	"go-service-template/pkg/logger"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/utils"
)

var authCompleteTemplate = template.Must(template.ParseFS(assets.FS, "public/authcomplete.html"))

type Handler struct {
	logger        logger.Interface
	authenticator auth.Authenticator
	codes         *auth.LoginCodes
	config        *configuration.AppConfig
	players       *services.PlayerService
}

func New(logger logger.Interface, authenticator auth.Authenticator, codes *auth.LoginCodes, config *configuration.AppConfig, players *services.PlayerService) *Handler {
	return &Handler{logger: logger, authenticator: authenticator, codes: codes, config: config, players: players}
}

func (h *Handler) OAuth(c *fiber.Ctx) error {
	// Fiber's query strings point into a buffer it reuses after the request;
	// the Steam ID outlives it (in the login code store), so copy it.
	request := oauthLoginRequest{
		SteamID:       utils.CopyString(c.Query("steam_id")),
		SessionTicket: utils.CopyString(c.Query("steam_session_ticket")),
	}
	if request.SteamID == "" && c.Path() == "/dialog/oauth" {
		// Launcher.exe started by hand (no -steam): it shows its LoginUrl in
		// the "Login to Aeria Games" window. Explain, and offer to start the
		// game through Steam instead of an error page.
		h.logger.Warn("launcher started outside Steam: showed the start-from-Steam page")
		return c.Type("html").SendString(startFromSteamPage)
	}
	if err := request.Validate(); err != nil {
		h.logger.Warn("invalid steam login: " + err.Error())
		return c.Status(fiber.StatusBadRequest).SendString(err.Error())
	}

	result, err := h.authenticator.Authenticate(request.SteamID, request.SessionTicket)
	if err != nil {
		h.logger.Error("steam auth error: " + err.Error())
		return c.SendStatus(fiber.StatusBadGateway)
	}
	if !result.OK {
		h.logger.Warn("steam auth rejected for steam_id=" + request.SteamID)
		return c.SendStatus(fiber.StatusUnauthorized)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	account, err := h.players.LoginBySteam(ctx, result.SteamID)
	if err != nil {
		h.logger.Error("failed to persist player " + result.SteamID + ": " + err.Error())
		return c.SendStatus(fiber.StatusInternalServerError)
	}
	h.logger.Info("steam login ok steam_id=" + account.SteamID + " name=" + account.Name)

	// The code the launcher hands to the game: one per login, for this Steam
	// ID only (see auth.LoginCodes).
	code, err := h.codes.Issue(account.SteamID)
	if err != nil {
		h.logger.Error("issue login code: " + err.Error())
		return c.SendStatus(fiber.StatusInternalServerError)
	}

	state := c.Query("state")
	target := c.Query("redirect_uri")
	if target == "" {
		target = c.Query("redirect_url")
	}
	if target != "" {
		return c.Redirect(buildRedirectURL(target, state, code), fiber.StatusFound)
	}
	return h.authComplete(c, state, code)
}

func (h *Handler) Callback(c *fiber.Ctx) error {
	code := c.Query("code")
	if !h.codes.Known(code) {
		h.logger.Warn("launcher callback with an unknown login code")
		return c.SendStatus(fiber.StatusUnauthorized)
	}
	state := c.Query("state")
	if state == "" {
		state = "xyz"
	}
	// The launcher reads the code from the end of the URL.
	if !strings.HasSuffix(c.OriginalURL(), "code="+url.QueryEscape(code)) {
		return c.Redirect(codeRedirectURL(state, code), fiber.StatusFound)
	}
	return h.authComplete(c, state, code)
}

func (h *Handler) Code2Token(c *fiber.Ctx) error {
	state := c.Query("state", "xyz")
	code := c.Query("code")
	if !h.codes.Known(code) {
		h.logger.Warn("code2token with an unknown login code")
		return c.SendStatus(fiber.StatusUnauthorized)
	}
	return c.Redirect(codeRedirectURL(state, code), fiber.StatusFound)
}

// Notice serves the launcher's side pages. An admin can replace any of them by
// dropping launcher_pages/<page>.html next to the server; otherwise a plain
// built-in page is shown. The launcher embeds an old IE control, so the
// built-in markup sticks to simple HTML.
func (h *Handler) Notice(c *fiber.Ctx) error {
	page := "notice"
	switch c.Path() {
	case "/news":
		page = "news"
	case "/contact":
		page = "contact"
	}
	if custom, err := os.ReadFile(filepath.Join("launcher_pages", page+".html")); err == nil {
		return c.Type("html").Send(custom)
	}
	return c.Type("html").SendString(builtinPage(page, os.Getenv("SERVER_NOTICE")))
}

func builtinPage(page, notice string) string {
	body := ""
	switch page {
	case "news":
		body = "<h2>News</h2><p>Community server running the stock Steam client. Match rewards, level-ups, missions, capsules and daily attendance are live.</p>"
	case "contact":
		body = "<h2>Contact</h2><p>Ask the person who runs this server. In-game reports are saved for them to review.</p>"
	default:
		if notice == "" {
			notice = "Welcome back. Have a good match."
		}
		body = "<h2>Notice</h2><p>" + html.EscapeString(notice) + "</p>"
	}
	return `<html><head><meta http-equiv="Content-Type" content="text/html; charset=utf-8"><title>FEAR Online</title></head>` +
		`<body style="margin:0;padding:12px;background:#111;color:#ddd;font-family:Arial,sans-serif;font-size:13px">` +
		`<h1 style="font-size:18px;color:#c33;margin:0 0 8px 0">F.E.A.R. Online</h1>` + body + `</body></html>`
}

// startFromSteamPage is shown in the launcher's login window when Launcher.exe
// was run directly. Only one launcher may run (mutex "F.E.A.R. Online
// Launcher"), so the button asks Steam to start the game and then closes this
// window; if this launcher stays open, Steam's copy cannot start and the text
// says what to do by hand. Old IE control: plain HTML, ES3 script.
const startFromSteamPage = `<html><head><meta http-equiv="Content-Type" content="text/html; charset=utf-8"><title>Start F.E.A.R. Online from Steam</title>
<script type="text/javascript">
function startSteam() {
  var f = document.getElementById("steamrun");
  f.src = "steam://run/223650";
  setTimeout(function () { try { window.close(); } catch (e) {} }, 300);
  document.getElementById("after").style.display = "block";
}
</script></head>
<body style="margin:0;padding:16px;background:#111;color:#ddd;font-family:Arial,sans-serif;font-size:13px">
<h1 style="font-size:18px;color:#c33;margin:0 0 10px 0">Start F.E.A.R. Online from Steam</h1>
<p>This launcher was opened directly, so Steam did not sign you in. The server needs your Steam login.</p>
<p><a href="#" onclick="startSteam(); return false;" style="display:inline-block;padding:8px 16px;background:#c33;color:#fff;text-decoration:none;font-weight:bold">Start with Steam</a></p>
<div id="after" style="display:none"><p>If the game does not start in a few seconds: close this launcher, then press <b>Play</b> on F.E.A.R. Online in your Steam Library.</p></div>
<p style="color:#999">Next time, start the game with <b>Play</b> in your Steam Library (or a Steam desktop shortcut), not Launcher.exe.</p>
<p style="color:#999">Игра должна запускаться через Steam: закройте этот лаунчер и нажмите «Играть» в библиотеке Steam.</p>
<iframe id="steamrun" src="about:blank" style="display:none" width="0" height="0"></iframe>
</body></html>`

func (h *Handler) SocialSuccess(c *fiber.Ctx) error {
	return c.Type("html").SendString(`<!doctype html><html><head><meta charset="utf-8"><title>success</title></head><body><script>window.name="success";document.title="success";setTimeout(function(){try{window.close();}catch(e){}},500);</script>success</body></html>`)
}

func (h *Handler) SocialRedirect(c *fiber.Ctx) error {
	return c.Redirect("/social_success?success=1", fiber.StatusFound)
}

func (h *Handler) OK(c *fiber.Ctx) error {
	return c.SendString("OK")
}

func (h *Handler) authComplete(c *fiber.Ctx, state, code string) error {
	data := map[string]string{
		"CallbackQuery": "state=" + url.QueryEscape(state) + "&code=" + url.QueryEscape(code),
		"State":         state,
		"Code":          code,
	}
	var page strings.Builder
	if err := authCompleteTemplate.Execute(&page, data); err != nil {
		h.logger.Error("failed to render auth complete page: " + err.Error())
		return c.SendStatus(fiber.StatusInternalServerError)
	}
	c.Set(fiber.HeaderContentType, "text/html; charset=utf-8")
	return c.SendString(page.String())
}

func buildRedirectURL(rawTarget, state, code string) string {
	target, err := url.Parse(rawTarget)
	if err != nil {
		return rawTarget
	}
	query := target.Query()
	query.Del("code")
	query.Del("state")
	target.RawQuery = appendStateAndCode(query.Encode(), state, code)
	return target.String()
}

func codeRedirectURL(state, code string) string {
	return "/content_only_launcher?" + appendStateAndCode("", state, code)
}

func appendStateAndCode(existing, state, code string) string {
	parts := make([]string, 0, 3)
	if existing != "" {
		parts = append(parts, existing)
	}
	if state != "" {
		parts = append(parts, "state="+url.QueryEscape(state))
	}
	parts = append(parts, "code="+url.QueryEscape(code))
	return strings.Join(parts, "&")
}
