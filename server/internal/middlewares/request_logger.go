package middlewares

import (
	"net/url"
	"strconv"
	"strings"

	"go-service-template/pkg/logger"

	"github.com/gofiber/fiber/v2"
)

func RequestLogger(logger logger.Interface) fiber.Handler {
	return func(c *fiber.Ctx) error {
		err := c.Next()
		logger.Info(c.Method() + " " + redactURL(c.OriginalURL()) + " -> " + strconv.Itoa(c.Response().StatusCode()))
		return err
	}
}

// secretParams never reach the log: a Steam session ticket or a login code
// is enough to log in as someone.
var secretParams = []string{"steam_session_ticket", "ticket", "code", "key", "token"}

func redactURL(raw string) string {
	separator := strings.IndexByte(raw, '?')
	if separator < 0 {
		return raw
	}
	path, query := raw[:separator], raw[separator+1:]
	values, err := url.ParseQuery(query)
	if err != nil {
		return path + "?REDACTED"
	}
	changed := false
	for _, name := range secretParams {
		if _, ok := values[name]; ok {
			values.Set(name, "REDACTED")
			changed = true
		}
	}
	if !changed {
		return raw
	}
	return path + "?" + values.Encode()
}
