package proudnet

import (
	"testing"

	"go-service-template/pkg/logger"

	"github.com/stretchr/testify/mock"
)

// A handler that indexes past a short body must not take the server down.
func TestDispatchSurvivesAPanickingHandler(t *testing.T) {
	log := &logger.Mock{}
	log.On("Error", mock.Anything).Return()
	log.On("Info", mock.Anything).Return()
	log.On("Warn", mock.Anything).Return()
	s := NewServer(log, nil, "", 0)
	s.Handle(0x1234, func(_ *Session, msg Message) error {
		_ = msg.Body[10] // short body
		return nil
	})
	s.dispatch(&Session{}, Message{ID: 0x1234, Body: []byte{1}})
	log.AssertCalled(t, "Error", mock.Anything)
}
