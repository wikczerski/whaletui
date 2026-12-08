package dockerssh

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/wikczerski/whaletui/internal/logger"
)

func TestSSHConnection_Close(t *testing.T) {
	assert.NoError(t, (&SSHConnection{}).Close())
}

func TestSSHContext_Close(t *testing.T) {
	conn := &SSHContext{
		client: nil,
		log:    logger.GetLogger(),
	}
	err := conn.Close()
	assert.NoError(t, err)
}
