package proudnet

import (
	"fmt"
	"runtime/debug"

	"go-service-template/pkg/logger"
)

// safely runs f and turns a panic into a logged error, so a bug in background
// work (lobby feed, ranked queue, delayed match ends) cannot stop the server.
func safely(log logger.Interface, what string, f func()) {
	defer func() {
		if r := recover(); r != nil && log != nil {
			log.Error(fmt.Sprintf("proudnet: %s panicked: %v %s", what, r, debug.Stack()))
		}
	}()
	f()
}
