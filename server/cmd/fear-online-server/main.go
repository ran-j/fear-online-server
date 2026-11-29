package main

import (
	"context"
	"fmt"
	"go-service-template/internal/auth"
	"go-service-template/internal/catalog"
	"go-service-template/internal/configuration"
	"go-service-template/internal/database"
	healthCheckRouter "go-service-template/internal/healthcheck/routes"
	launcherRouter "go-service-template/internal/launcher/routes"
	"go-service-template/internal/middlewares"
	"go-service-template/internal/proudnet"
	"go-service-template/internal/repositories"
	"go-service-template/internal/services"
	"go-service-template/pkg/clock"
	Logger "go-service-template/pkg/logger"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/recover"
)

func main() {
	config, err := configuration.Load()
	if err != nil {
		log.Fatal(err)
	}
	isDevelopment := config.IsDevelopmentEnvironment()

	logger := Logger.New(
		config.ServiceName,
		clock.Clock{},
		isDevelopment,
	)

	db, err := database.Connect(config.MongoURI, config.MongoDatabase)
	if err != nil {
		// The URI carries the database password, so it is not printed.
		log.Fatalf("mongodb unreachable: %v", err)
	}

	gameCatalog, err := catalog.Load()
	if err != nil {
		log.Fatalf("failed to load game catalog: %v", err)
	}
	if !config.ImportFEAR2Maps {
		gameCatalog.ExcludeFEAR2Maps()
	}
	logger.Info("catalog loaded: items, maps, rewards, classes, recipes")

	writeTimeout := 30 * time.Second
	if config.PatchOverlayDir != "" {
		manifest := filepath.Join(config.PatchOverlayDir, "PrerequisiteList.xml")
		info, err := os.Stat(manifest)
		if err != nil || !info.Mode().IsRegular() {
			log.Fatalf("patch overlay requires a regular PrerequisiteList.xml: %v", err)
		}
		writeTimeout = 15 * time.Minute
		logger.Info("launcher patch overlay enabled")
	}
	if config.ImportFEAR2Maps {
		if config.PatchOverlayDir == "" {
			log.Fatal("IMPORT_FEAR2_MAPS requires PATCH_OVERLAY_DIR")
		}
		for _, file := range []string{"e3.arch01.pd", "game/database/loki.gamedb.pd"} {
			info, err := os.Stat(filepath.Join(config.PatchOverlayDir, "ClientFear", "Prerequisite", file))
			if err != nil || !info.Mode().IsRegular() {
				log.Fatalf("F.E.A.R. 2 maps require launcher package %s: %v", file, err)
			}
		}
	}
	app := fiber.New(fiber.Config{
		ReadTimeout:  15 * time.Second,
		WriteTimeout: writeTimeout,
		IdleTimeout:  60 * time.Second,
	})

	app.Use(recover.New(recover.Config{EnableStackTrace: isDevelopment}))
	app.Use(middlewares.RequestLogger(logger))

	playerRepo := repositories.NewMongoPlayerRepository(db.Collection("players"))
	{
		// Player names are unique ignoring case. The index cannot be built
		// while accounts already share a name; the server still runs, and the
		// rename checks keep new clashes out until those are renamed.
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if err := playerRepo.EnsureNameIndex(ctx); err != nil {
			dupes, _ := playerRepo.DuplicateNames(ctx)
			logger.Error(fmt.Sprintf("players: unique name index not built (%v); names shared by several accounts: %v", err, dupes))
		}
		cancel()
	}
	playerService := services.NewPlayerService(
		playerRepo,
		gameCatalog,
		config.StartingPoint,
		config.StartingCash,
	)
	// Capsules: prizes rarer than CAPSULE_RARE_BELOW percent of their table
	// are drawn CAPSULE_RARE_SCALE times as often (4 = about 4x as often,
	// 1 = stock odds).
	rareScale, _ := strconv.ParseFloat(configuration.GetEnvStringOr("CAPSULE_RARE_SCALE", "4"), 64)
	rareBelow, _ := strconv.ParseFloat(configuration.GetEnvStringOr("CAPSULE_RARE_BELOW", "2"), 64)
	playerService.SetCapsuleOdds(rareScale, rareBelow)
	friendService := services.NewFriendService(playerRepo)
	clanService := services.NewClanService(repositories.NewMongoClanRepository(db.Collection("clans")), playerRepo)

	healthCheckRouter.RegisterRoutes(app, logger, config)
	// Who may log in. The launcher proves a Steam ID with a Steam session
	// ticket (checked with Steam when STEAM_API_KEY is set) and gets a one-time
	// code; the game must bring that code back (LOGIN_SECURITY=off skips this,
	// for local testing only).
	var authenticator auth.Authenticator
	if key := configuration.GetEnvString("STEAM_API_KEY"); key != "" {
		authenticator = auth.NewSteam(logger, key, auth.FearOnlineAppID)
		logger.Info("login: Steam session tickets are checked with Steam")
	} else {
		authenticator = auth.NewMock(logger)
		logger.Warn("login: STEAM_API_KEY is not set, so Steam IDs are NOT verified and anyone can log in as anyone. Do not open this server to the public like this.")
	}
	loginCodes := auth.NewLoginCodes(30*time.Minute, configuration.GetEnvStringOr("LOGIN_SECURITY", "strict") != "off")
	if !loginCodes.Enforced() {
		logger.Warn("login: LOGIN_SECURITY=off, the game login is not tied to a launcher login")
	}
	launcherRouter.RegisterRoutes(app, logger, config, playerService, authenticator, loginCodes)

	keyPair, err := proudnet.GenerateKeyPair()
	if err != nil {
		log.Fatalf("failed to generate proudnet key pair: %v", err)
	}
	loginPort, err := strconv.Atoi(config.LoginServerPort)
	if err != nil {
		log.Fatalf("invalid LOGIN_SERVER_PORT %q: %v", config.LoginServerPort, err)
	}
	gameServer := proudnet.NewServer(logger, keyPair, config.LoginServerIP, uint16(loginPort))
	//TODO : add more channels and make them configurable
	channels := []proudnet.Channel{{
		ServerID: 1001,
		ID:       1,
		Kind:     1,
		Name:     "Z_General", // Loki.strdb id, not display text
		Host:     config.LoginServerIP,
		Port:     uint16(loginPort),
		MaxUsers: 100,
	}}
	credentials := proudnet.NewCredentials()
	// Player directory: players.csv and logins.csv on this PC, for whoever runs
	// the server.
	directory, err := proudnet.NewPlayerDirectory(configuration.GetEnvStringOr("PLAYER_LOG_DIR", "player-records"), logger)
	if err != nil {
		logger.Error("player directory: " + err.Error())
	}
	loginHandlers := proudnet.NewLoginHandlers(playerService, clanService, logger, channels, credentials)
	loginHandlers.UsePlayerDirectory(directory)
	loginHandlers.UseLoginCodes(loginCodes)
	loginHandlers.Register(gameServer)
	roomRegistry := proudnet.NewRoomRegistry()
	gameServer.UseRooms(roomRegistry)
	gameServer.UseClanPresence(proudnet.NewClanPresence(clanService, logger))
	lobby := proudnet.NewLobby(logger, gameCatalog, playerService, roomRegistry)
	lobby.SetWelcomeNotice(configuration.GetEnvString("SERVER_NOTICE"))
	lobby.Register(gameServer)
	proudnet.NewItems(playerService, logger).Register(gameServer)
	progression := proudnet.NewProgression(playerService, gameCatalog, logger)
	progression.UsePlayerDirectory(directory)
	progression.UseClans(clanService)
	progression.Register(gameServer)
	mailService := services.NewMailService(repositories.NewMongoMailRepository(db.Collection("mail")), playerService)
	proudnet.NewMailbox(mailService, playerService, logger).Register(gameServer)
	clanHandlers := proudnet.NewClan(clanService, playerService, logger)
	clanHandlers.UseWordFilter(gameCatalog.Words)
	clanHandlers.Register(gameServer)
	friends := proudnet.NewFriends(friendService, clanService, logger)
	friends.Register(gameServer)
	progression.UseFriends(friends)
	chat := proudnet.NewChat(playerService, clanService, gameCatalog.Words, logger)
	chat.Register(gameServer)
	moderation := proudnet.NewModeration(playerService, logger)
	moderation.UseReportsFile(configuration.GetEnvString("REPORTS_FILE"))
	moderation.Register(gameServer)
	chat.UseMatches(lobby)
	moderation.UseGameChat(chat.GameAll)
	commands := proudnet.NewCommands(lobby, chat, moderation,
		strings.Split(configuration.GetEnvString("GM_NAMES"), ","),
		strings.Split(configuration.GetEnvString("GM_STEAM_IDS"), ","))
	commands.UseFriends(friends)
	commands.StartBanExpiry(10 * time.Minute)
	loginHandlers.UseGrades(commands.Grade)
	lobby.UseGrades(commands.Grade)
	// EVENTS_FILE: timed EXP / point bonus events (see .env.example); the
	// file is re-read when it changes and online players are told.
	events, err := proudnet.NewEvents(configuration.GetEnvStringOr("EVENTS_FILE", "events.json"), logger)
	if err != nil {
		logger.Error("events: " + err.Error())
	}
	lobby.UseEvents(events)
	progression.UseEvents(events)
	events.Watch(gameServer.Sessions(), time.Minute)
	if err := commands.UseGMFile(configuration.GetEnvStringOr("GM_FILE", "gms.json")); err != nil {
		logger.Error("gm list: " + err.Error())
	}
	lobby.SetAuditLog(configuration.GetEnvStringOr("AUDIT_LOG", "audit.jsonl"))
	lobby.UsePvETickets(configuration.GetEnvString("PVE_TICKETS") == "1")
	// Dedicated match servers (LokiServer.exe) that connect are given new
	// matches first; without any, the room leader's PC hosts as before.
	dediPort := uint16(27888)
	if n, err := strconv.Atoi(configuration.GetEnvString("DEDI_DEFAULT_PORT")); err == nil && n > 0 && n < 65536 {
		dediPort = uint16(n)
	}
	dedis := proudnet.NewDediPool(logger, dediPort)
	dedis.Register(gameServer)
	lobby.UseDedicated(dedis)
	lobby.UseClans(clanService)
	lobby.UseHitRecords(progression)
	// EVENT_PICKUP_ITEM: what an in-match event doll pickup grants (GameItem
	// index; default one Christmas Doll, 0 = nothing).
	eventPickup := proudnet.DefaultEventPickupItem
	if v := strings.TrimSpace(configuration.GetEnvString("EVENT_PICKUP_ITEM")); v != "" {
		if n, err := strconv.ParseUint(v, 10, 32); err == nil {
			eventPickup = uint32(n)
		} else {
			logger.Warn("EVENT_PICKUP_ITEM is not a number, using the default")
		}
	}
	lobby.UseEventPickups(eventPickup)
	// EVENT_DROP_*: the event item players drop in matches (picked up for
	// EVENT_PICKUP_ITEM). EVENT_DROP_ITEM=0 turns drops off.
	drop := proudnet.DefaultEventDrop
	for key, set := range map[string]func(uint64){
		"EVENT_DROP_ITEM":        func(v uint64) { drop.Item = uint32(v) },
		"EVENT_DROP_CHANCE":      func(v uint64) { drop.Chance = uint8(clampUint(v, 100)) },
		"EVENT_DROP_MAX":         func(v uint64) { drop.Max = uint8(clampUint(v, 255)) },
		"EVENT_DROP_MIN_PLAYERS": func(v uint64) { drop.MinPlayers = uint8(clampUint(v, 16)) },
	} {
		if v := strings.TrimSpace(configuration.GetEnvString(key)); v != "" {
			if n, err := strconv.ParseUint(v, 10, 32); err == nil {
				set(n)
			} else {
				logger.Warn(key + " is not a number, using the default")
			}
		}
	}
	lobby.UseEventDrop(drop)

	// Server notices. Only answered for requests from this machine, since the
	// endpoint has no other authentication.
	app.Post("/admin/notice", func(c *fiber.Ctx) error {
		if ip := net.ParseIP(c.IP()); ip == nil || !ip.IsLoopback() {
			return c.SendStatus(fiber.StatusForbidden)
		}
		text := strings.TrimSpace(string(c.Body()))
		if text == "" {
			return c.Status(fiber.StatusBadRequest).SendString("empty notice")
		}
		return c.JSON(fiber.Map{"sent": chat.Announce(text)})
	})

	// /admin/mute and /admin/ban take ?name=<character>&on=true|false.
	for path, apply := range map[string]func(string, bool) error{
		"/admin/mute": moderation.Mute,
		"/admin/ban":  moderation.Ban,
	} {
		apply := apply
		app.Post(path, func(c *fiber.Ctx) error {
			if ip := net.ParseIP(c.IP()); ip == nil || !ip.IsLoopback() {
				return c.SendStatus(fiber.StatusForbidden)
			}
			name := strings.TrimSpace(c.Query("name"))
			if name == "" {
				return c.Status(fiber.StatusBadRequest).SendString("missing ?name=")
			}
			if err := apply(name, c.Query("on", "true") != "false"); err != nil {
				return c.Status(fiber.StatusNotFound).SendString(err.Error())
			}
			return c.SendString("ok")
		})
	}
	// Admin panel (server PC only): lobby state, player reports, and GM
	// commands run with owner rights. ?by= names the panel user for the audit
	// log.
	app.Get("/admin/status", func(c *fiber.Ctx) error {
		if ip := net.ParseIP(c.IP()); ip == nil || !ip.IsLoopback() {
			return c.SendStatus(fiber.StatusForbidden)
		}
		return c.JSON(commands.Status())
	})
	app.Get("/admin/reports", func(c *fiber.Ctx) error {
		if ip := net.ParseIP(c.IP()); ip == nil || !ip.IsLoopback() {
			return c.SendStatus(fiber.StatusForbidden)
		}
		return c.JSON(moderation.RecentReports(50))
	})
	app.Post("/admin/command", func(c *fiber.Ctx) error {
		if ip := net.ParseIP(c.IP()); ip == nil || !ip.IsLoopback() {
			return c.SendStatus(fiber.StatusForbidden)
		}
		text := strings.TrimSpace(string(c.Body()))
		if text == "" || len(text) > 500 {
			return c.Status(fiber.StatusBadRequest).SendString("empty or too long")
		}
		by := strings.TrimSpace(c.Query("by"))
		if by == "" || len(by) > 32 {
			by = "panel"
		}
		logger.Info(fmt.Sprintf("admin panel (%s): %s", by, text))
		return c.JSON(fiber.Map{"lines": commands.Console(by, text)})
	})
	proudnet.NewGameActionHandle(gameServer)

	if err := gameServer.Listen(":" + config.LoginServerPort); err != nil {
		log.Fatalf("proudnet listen on :%s failed: %v", config.LoginServerPort, err)
	}
	logger.Info("ProudNet game-login server listening on port " + config.LoginServerPort)

	httpsPort := configuration.GetEnvString("HTTPS_PORT")
	certFile, keyFile := configuration.GetEnvString("TLS_CERT_FILE"), configuration.GetEnvString("TLS_KEY_FILE")
	acmeDomains := splitDomains(configuration.GetEnvString("ACME_DOMAINS"))
	if len(acmeDomains) > 0 && (certFile != "" || keyFile != "") {
		log.Fatal("set either ACME_DOMAINS or TLS_CERT_FILE/TLS_KEY_FILE, not both")
	}
	if len(acmeDomains) > 0 && configuration.GetEnvString("ACME_ACCEPT_TOS") != "1" {
		log.Fatal("ACME_DOMAINS needs ACME_ACCEPT_TOS=1 (agreeing to Let's Encrypt's subscriber agreement)")
	}
	if len(acmeDomains) > 0 && httpsPort == "" {
		httpsPort = "443"
	}
	httpsOn := httpsPort != "" && (len(acmeDomains) > 0 || (certFile != "" && keyFile != ""))
	if httpsPort != "" && !httpsOn {
		log.Fatal("HTTPS_PORT is set but TLS_CERT_FILE or TLS_KEY_FILE is missing")
	}
	if httpsOn {
		var ln net.Listener
		var err error
		if len(acmeDomains) > 0 {
			if httpsPort != "443" {
				logger.Warn("ACME: Let's Encrypt checks the domain on port 443; HTTPS_PORT " + httpsPort + " only works if 443 is forwarded to it")
			}
			ln, err = acmeListener(httpsPort, acmeDomains, configuration.GetEnvStringOr("ACME_CACHE_DIR", "certs"), configuration.GetEnvString("ACME_EMAIL"))
			logger.Info("HTTPS certificates from Let's Encrypt for " + strings.Join(acmeDomains, ", "))
		} else {
			ln, err = httpsListener(httpsPort, certFile, keyFile)
		}
		if err != nil {
			log.Fatalf("https listen on :%s failed: %v", httpsPort, err)
		}
		go func() {
			logger.Info("FEAR Online Server listening for HTTPS on port " + httpsPort)
			if err := app.Listener(ln); err != nil {
				logger.Error("https server stopped: " + err.Error())
			}
		}()
	}
	httpAddr := httpAddress(config.Port, httpsOn, configuration.GetEnvString("HTTP_PUBLIC") == "1")
	go func() {
		logger.Info("FEAR Online Server listening on " + httpAddr)
		if err := app.Listen(httpAddr); err != nil {
			logger.Error("server stopped: " + err.Error())
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	logger.Info("shutting down...")
	if err := app.Shutdown(); err != nil {
		logger.Error("graceful shutdown failed: " + err.Error())
	}
	if err := gameServer.Close(); err != nil {
		logger.Error("proudnet close failed: " + err.Error())
	}
	if err := db.Disconnect(); err != nil {
		logger.Error("mongodb disconnect failed: " + err.Error())
	}
}

// clampUint caps v at max.
func clampUint(v, max uint64) uint64 {
	if v > max {
		return max
	}
	return v
}
