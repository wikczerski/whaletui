// Package dockerssh Responsible for all connection to remote docker host
package dockerssh

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
	"golang.org/x/term"
)

// SSHClient handles SSH connections for Docker access
type SSHClient struct {
	host     string
	port     string
	user     string
	config   *ssh.ClientConfig
	log      *slog.Logger
	keyPath  string
	password string
}

// NewSSHClient creates a new SSH client
func NewSSHClient(host, port, user string, log *slog.Logger) *SSHClient {
	return &SSHClient{
		host:   host,
		port:   port,
		user:   user,
		config: createSSHConfig(user, log, "", "", true),
		log:    log,
	}
}

// NewSSHClientWithAuth creates a new SSH client with authentication options
func NewSSHClientWithAuth(
	host, port, user, keyPath, password string,
	log *slog.Logger,
) *SSHClient {
	return &SSHClient{
		host:     host,
		port:     port,
		user:     user,
		config:   createSSHConfig(user, log, keyPath, password, true),
		log:      log,
		keyPath:  keyPath,
		password: password,
	}
}

// createSSHConfig creates the SSH client configuration
func createSSHConfig(
	username string,
	log *slog.Logger,
	keyPath, password string,
	allowPrompt bool,
) *ssh.ClientConfig {
	config := &ssh.ClientConfig{
		User:            username,
		Auth:            []ssh.AuthMethod{},
		HostKeyCallback: verifyHostKey,
		Timeout:         30 * time.Second,
	}

	// Try to use SSH key authentication
	if err := addSSHKeyAuth(config, log, keyPath); err != nil {
		log.Warn("Failed to add SSH key authentication", "error", err)
	}

	// Add password authentication
	if password != "" {
		config.Auth = append(config.Auth, ssh.Password(password))
		log.Info("Added password authentication")
	} else if allowPrompt {
		// Add interactive password callback as fallback
		config.Auth = append(config.Auth, ssh.PasswordCallback(func() (string, error) {
			return promptForSSHPassword()
		}))
	}

	return config
}

// addSSHKeyAuth adds SSH key authentication to the config
func addSSHKeyAuth(config *ssh.ClientConfig, log *slog.Logger, customKeyPath string) error {
	keyPaths := getSSHKeyPaths(customKeyPath)

	for _, keyPath := range keyPaths {
		if err := trySSHKeyAuth(config, log, keyPath); err == nil {
			return nil
		}
	}

	if customKeyPath != "" {
		return fmt.Errorf("SSH key not found at specified path: %s", customKeyPath)
	}
	return errors.New("no SSH keys found")
}

// getSSHKeyPaths returns the list of SSH key paths to try
func getSSHKeyPaths(customKeyPath string) []string {
	if customKeyPath != "" {
		return []string{customKeyPath}
	}

	homeDir, err := os.UserHomeDir()
	if err != nil {
		return []string{}
	}

	return []string{
		filepath.Join(homeDir, ".ssh", "id_rsa"),
		filepath.Join(homeDir, ".ssh", "id_ed25519"),
		filepath.Join(homeDir, ".ssh", "id_ecdsa"),
	}
}

// trySSHKeyAuth attempts to use a specific SSH key for authentication
func trySSHKeyAuth(config *ssh.ClientConfig, log *slog.Logger, keyPath string) error {
	if _, err := os.Stat(keyPath); err != nil {
		return err
	}

	key, err := os.ReadFile(keyPath) //nolint:gosec // SSH key file reading is necessary
	if err != nil {
		log.Warn("Failed to read SSH key", "path", keyPath, "error", err)
		return err
	}

	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		log.Warn("Failed to parse SSH key", "path", keyPath, "error", err)
		return err
	}

	config.Auth = append(config.Auth, ssh.PublicKeys(signer))
	log.Info("Added SSH key authentication", "path", keyPath)
	return nil
}

// verifyHostKey checks the server against the user’s OpenSSH known_hosts file.
func verifyHostKey(hostname string, remote net.Addr, key ssh.PublicKey) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path := filepath.Join(home, ".ssh", "known_hosts")
	verify, err := knownhosts.New(path)
	if err != nil {
		return fmt.Errorf("load SSH host keys from %s: %w", path, err)
	}
	if err := verify(hostname, remote, key); err != nil {
		return fmt.Errorf("verify SSH host %s using %s: %w", hostname, path, err)
	}
	return nil
}

// Connect establishes an authenticated SSH connection for Docker socket forwarding.
func (s *SSHClient) Connect() (*SSHConnection, error) {
	return s.connect(func(address string, config *ssh.ClientConfig) (*ssh.Client, error) {
		return ssh.Dial("tcp", address, config)
	})
}

// ConnectWithKey opens a cancellable SSH connection without reading the terminal.
func ConnectWithKey(
	ctx context.Context,
	host, port, user, keyPath string,
	log *slog.Logger,
) (*SSHConnection, error) {
	s := &SSHClient{host: host, port: port, config: createSSHConfig(user, log, keyPath, "", false)}
	if len(s.config.Auth) == 0 {
		return nil, errors.New("no usable SSH private key for the Swarm node")
	}
	return s.connect(func(address string, config *ssh.ClientConfig) (*ssh.Client, error) {
		ctx, cancel := context.WithTimeout(ctx, config.Timeout)
		defer cancel()
		dialer := net.Dialer{Timeout: config.Timeout}
		conn, err := dialer.DialContext(ctx, "tcp", address)
		if err != nil {
			return nil, err
		}
		stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
		clientConn, channels, requests, err := ssh.NewClientConn(conn, address, config)
		if !stop() {
			_ = conn.Close()
			return nil, ctx.Err()
		}
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		return ssh.NewClient(clientConn, channels, requests), nil
	})
}

func (s *SSHClient) connect(
	dial func(string, *ssh.ClientConfig) (*ssh.Client, error),
) (*SSHConnection, error) {
	if s.host == "" {
		return nil, errors.New("hostname cannot be empty")
	}
	addr := net.JoinHostPort(s.host, s.port)
	client, err := dial(addr, s.config)
	var mismatch *knownhosts.KeyError
	if errors.As(err, &mismatch) && len(mismatch.Want) > 0 {
		// The server may offer several key types while known_hosts records only one.
		// Keep verifying the key and restrict the retry to recorded algorithms.
		config := *s.config
		config.HostKeyAlgorithms = knownHostAlgorithms(mismatch.Want)
		client, err = dial(addr, &config)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to connect to SSH server %s: %w", addr, err)
	}
	return &SSHConnection{client: client}, nil
}

func knownHostAlgorithms(keys []knownhosts.KnownKey) []string {
	algorithms := make([]string, 0, len(keys))
	for _, key := range keys {
		if key.Key.Type() == ssh.KeyAlgoRSA {
			algorithms = append(algorithms, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256)
		} else {
			algorithms = append(algorithms, key.Key.Type())
		}
	}
	return algorithms
}

// promptForSSHPassword securely prompts the user for a password
func promptForSSHPassword() (string, error) {
	fmt.Print("SSH key authentication failed. Enter SSH password: ")

	// Read password from stdin without echoing
	passwordBytes, err := term.ReadPassword(int(os.Stdin.Fd()))
	if err != nil {
		return "", fmt.Errorf("failed to read password: %w", err)
	}

	fmt.Println() // Add newline after password input

	return string(passwordBytes), nil
}
