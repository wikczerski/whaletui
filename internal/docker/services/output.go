package services

import (
	"fmt"
	"io"
	"strings"

	"github.com/docker/docker/pkg/stdcopy"
)

// readDockerOutput combines stdout and stderr in the order sent by Docker.
func readDockerOutput(reader io.Reader, tty bool) (string, error) {
	var output strings.Builder
	var err error
	if tty {
		_, err = io.Copy(&output, reader)
	} else {
		_, err = stdcopy.StdCopy(&output, &output, reader)
	}
	if err != nil {
		return output.String(), fmt.Errorf("read Docker output: %w", err)
	}
	return output.String(), nil
}
