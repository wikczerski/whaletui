//go:build unix

package shell

import (
	"context"
	"errors"
	"io"
	"math"
	"os"

	"golang.org/x/sys/unix"
)

func prepareTerminalOutput(_ *os.File) (func() error, error) {
	return func() error { return nil }, nil
}

func copyTerminalInput(ctx context.Context, input *os.File, writer io.Writer) error {
	fd := input.Fd()
	if fd > math.MaxInt32 {
		return unix.EBADF
	}
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	var buffer [4096]byte
	for ctx.Err() == nil {
		ready, err := unix.Poll(fds, 100)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return err
		}
		if ready == 0 || ctx.Err() != nil {
			continue
		}
		n, err := input.Read(buffer[:])
		if n > 0 {
			if _, writeErr := writer.Write(buffer[:n]); writeErr != nil {
				return writeErr
			}
		}
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}
