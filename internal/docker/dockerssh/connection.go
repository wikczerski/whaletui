package dockerssh

import (
	"context"
	"fmt"
	"net"

	"golang.org/x/crypto/ssh"
)

// SSHConnection forwards Docker API requests to the remote Unix socket.
type SSHConnection struct {
	client *ssh.Client
}

// DialDocker opens a new forwarded connection on the existing SSH session.
func (s *SSHConnection) DialDocker(ctx context.Context, socketPath string) (net.Conn, error) {
	conn, err := s.client.DialContext(ctx, "unix", socketPath)
	if err != nil {
		return nil, fmt.Errorf("open remote Docker socket over SSH: %w", err)
	}
	return conn, nil
}

func (s *SSHConnection) GetConnectionMethod() string {
	return "SSH Tunnel"
}

// Close closes the SSH session and all forwarded connections.
func (s *SSHConnection) Close() error {
	if s == nil || s.client == nil {
		return nil
	}
	return s.client.Close()
}
