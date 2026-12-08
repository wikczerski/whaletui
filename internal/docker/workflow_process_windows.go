package docker

import (
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/sys/windows"
)

func configureWorkflowProcess(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		systemDir, err := windows.GetSystemDirectory()
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			// Compose is a child process of the Docker executable.
			killer := exec.CommandContext(
				ctx,
				filepath.Join(
					systemDir,
					"taskkill.exe",
				), //nolint:gosec // Uses the system utility and a numeric process ID.
				"/T",
				"/F",
				"/PID",
				strconv.Itoa(cmd.Process.Pid),
			)
			if killer.Run() == nil {
				return nil
			}
		}
		return cmd.Process.Kill()
	}
}
