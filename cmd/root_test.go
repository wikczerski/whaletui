package cmd

import (
	"errors"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/wikczerski/whaletui/internal/config"
)

func TestRootCmd(t *testing.T) {
	// Test that root command is properly configured
	assert.NotNil(t, rootCmd)
	assert.Equal(t, "whaletui", rootCmd.Use)
	assert.Equal(t, "whaletui - Docker CLI Dashboard", rootCmd.Short)
	assert.Contains(t, rootCmd.Long, "Docker containers")
	assert.Contains(t, rootCmd.Long, "images, volumes, and networks")
}

func TestThemeCmd(t *testing.T) {
	// Test that theme command is properly configured
	assert.NotNil(t, themeCmd)
	assert.Equal(t, "theme", themeCmd.Use)
	assert.Equal(t, "Manage theme configuration", themeCmd.Short)
}

func TestRootCmdFlags(t *testing.T) {
	// Test that all expected global flags are registered
	flags := rootCmd.PersistentFlags()

	refreshFlag := flags.Lookup("refresh")
	assert.NotNil(t, refreshFlag)
	assert.Equal(t, "refresh", refreshFlag.Name)

	logLevelFlag := flags.Lookup("log-level")
	assert.NotNil(t, logLevelFlag)
	assert.Equal(t, "log-level", logLevelFlag.Name)

	themeFlag := flags.Lookup("theme")
	assert.NotNil(t, themeFlag)
	assert.Equal(t, "theme", themeFlag.Name)
}

func TestApplyFlagOverrides(t *testing.T) {
	originalRefresh, originalLevel, originalTheme := refresh, logLevel, theme
	t.Cleanup(func() { refresh, logLevel, theme = originalRefresh, originalLevel, originalTheme })
	cmd := &cobra.Command{}
	cmd.Flags().IntVar(&refresh, "refresh", 5, "")
	cmd.Flags().StringVar(&logLevel, "log-level", "INFO", "")
	cmd.Flags().StringVar(&theme, "theme", "", "")

	cfg := &config.Config{RefreshInterval: 15, LogLevel: "DEBUG", Theme: "dark"}
	applyFlagOverrides(cmd, cfg)
	assert.Equal(t, 15, cfg.RefreshInterval)
	assert.Equal(t, "DEBUG", cfg.LogLevel)
	assert.Equal(t, "dark", cfg.Theme)

	assert.NoError(
		t,
		cmd.ParseFlags([]string{"--refresh", "5", "--log-level", "INFO", "--theme", "default"}),
	)
	applyFlagOverrides(cmd, cfg)
	assert.Equal(t, 5, cfg.RefreshInterval)
	assert.Equal(t, "INFO", cfg.LogLevel)
	assert.Equal(t, "default", cfg.Theme)
}

func TestRootCmdSubcommands(t *testing.T) {
	// Test that all expected subcommands are added
	subcommands := rootCmd.Commands()

	// Check that expected commands are present (don't check exact count as cobra may add built-in commands)
	commandNames := make([]string, len(subcommands))
	for i, cmd := range subcommands {
		commandNames[i] = cmd.Use
	}

	assert.Contains(t, commandNames, "connect [flags]")
	assert.Contains(t, commandNames, "theme")
}

func TestConnectCommand(t *testing.T) {
	// Test connect command flags
	connectFlags := connectCmd.Flags()

	// Check that required flags exist
	hostFlag := connectFlags.Lookup("host")
	assert.NotNil(t, hostFlag)
	assert.Equal(t, "host", hostFlag.Name)

	userFlag := connectFlags.Lookup("user")
	assert.NotNil(t, userFlag)
	assert.Equal(t, "user", userFlag.Name)

	portFlag := connectFlags.Lookup("port")
	assert.NotNil(t, portFlag)
	assert.Equal(t, "port", portFlag.Name)
	assert.Equal(t, "0", portFlag.DefValue)
}

func TestRootCmdIntegration(t *testing.T) {
	// Test that root command can be created and configured without panicking
	cmd := &cobra.Command{}
	cmd.AddCommand(rootCmd)

	// This is a basic test to ensure the command structure is valid
	assert.NotNil(t, cmd.Commands())
	assert.Len(t, cmd.Commands(), 1)
	assert.Equal(t, "whaletui", cmd.Commands()[0].Use)
}

func TestIsDockerConnectionError(t *testing.T) {
	// Test various Docker connection error patterns
	tests := []struct {
		err      error
		name     string
		expected bool
	}{
		{
			name:     "docker client creation failed",
			err:      assert.AnError,
			expected: false, // assert.AnError doesn't contain our patterns
		},
		{
			name:     "connection refused error",
			err:      errors.New("connection refused"),
			expected: true,
		},
		{
			name:     "permission denied error",
			err:      errors.New("permission denied"),
			expected: true,
		},
		{
			name:     "timeout error",
			err:      errors.New("timeout"),
			expected: true,
		},
		{
			name:     "docker client creation failed error",
			err:      errors.New("docker client creation failed"),
			expected: true,
		},
		{
			name:     "non-docker error",
			err:      errors.New("some other error"),
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isDockerConnectionError(tt.err)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestConfigureRemoteConnection(t *testing.T) {
	for _, tc := range []struct {
		name, host, user, want string
		port                   int
	}{
		{name: "direct TCP", host: "tcp://localhost:2375", want: "tcp://localhost:2375"},
		{
			name: "SSH socket",
			host: "ssh://dev@example.com/run/user/1000/docker.sock",
			want: "ssh://dev@example.com/run/user/1000/docker.sock",
		},
		{name: "SSH port", host: "example.com", user: "dev", port: 2222, want: "ssh://dev@example.com:2222"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.DefaultConfig()
			assert.NoError(t, validateConnectParameters(tc.host, tc.user))
			assert.NoError(t, configureRemoteConnection(cfg, tc.host, tc.user, tc.port))
			assert.Equal(t, tc.want, cfg.RemoteHost)
			assert.Equal(t, tc.want, cfg.DockerHost)
		})
	}
}
