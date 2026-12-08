package cmd

import (
	"log/slog"

	"github.com/wikczerski/whaletui/internal/app"
)

// runApplicationWithShutdown runs the UI and cleans up after it exits.
func runApplicationWithShutdown(application *app.App, _ *slog.Logger) error {
	defer cleanupAndShutdown(application)
	return application.Run()
}
