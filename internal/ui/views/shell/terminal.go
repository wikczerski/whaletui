package shell

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"time"

	"golang.org/x/term"
)

var errDetached = errors.New("terminal detached")

// Terminal is an attached Docker connection whose input and output can be closed together.
type Terminal interface {
	io.WriteCloser
	CopyOutput(stdout, stderr io.Writer) error
	Resize(context.Context, uint, uint) error
	AcceptsInput() bool
}

// RunAttachedTerminal gives the session exclusive access to the local terminal until it ends.
func RunAttachedTerminal(ctx context.Context, session Terminal) (result error) {
	stdin, stdout := os.Stdin, os.Stdout
	if !term.IsTerminal(int(stdin.Fd())) || !term.IsTerminal(int(stdout.Fd())) {
		_ = session.Close()
		return errors.New("attach requires an interactive terminal on stdin and stdout")
	}
	restoreOutput, err := prepareTerminalOutput(stdout)
	if err != nil {
		_ = session.Close()
		return fmt.Errorf("prepare terminal output: %w", err)
	}
	defer func() { result = errors.Join(result, restoreOutput()) }()

	state, err := term.MakeRaw(int(stdin.Fd()))
	if err != nil {
		_ = session.Close()
		return fmt.Errorf("prepare terminal input: %w", err)
	}
	defer func() {
		result = errors.Join(result, term.Restore(int(stdin.Fd()), state))
	}()

	if session.AcceptsInput() {
		_, _ = fmt.Fprint(stdout, "Attached. Ctrl+] returns to WhaleTUI.\r\n")
	} else {
		_, _ = fmt.Fprint(stdout, "Attached for output only. Ctrl+] returns to WhaleTUI.\r\n")
	}

	// Reset modes a full-screen application may leave enabled after detaching.
	defer func() {
		_, _ = io.WriteString(stdout, "\x1b[?1049l\x1b[?2004l\x1b[?1000;1002;1003;1006l\x1b[?25h\x1b[0m\r\n")
	}()

	return relayTerminal(ctx, session, stdout, os.Stderr, func(ctx context.Context, writer io.Writer) error {
		return copyTerminalInput(ctx, stdin, writer)
	}, func() (int, int, error) {
		return term.GetSize(int(stdout.Fd()))
	})
}

func relayTerminal(
	ctx context.Context,
	session Terminal,
	stdout, stderr io.Writer,
	readInput func(context.Context, io.Writer) error,
	size func() (int, int, error),
) error {
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	fromContainer := make(chan error, 1)
	toContainer := make(chan error, 1)
	resizeDone := make(chan struct{})
	go func() { fromContainer <- session.CopyOutput(stdout, stderr) }()
	go func() { toContainer <- readInput(streamCtx, detachWriter{session}) }()
	go func() {
		defer close(resizeDone)
		watchTerminalSize(streamCtx, session, size)
	}()

	var result error
	select {
	case result = <-fromContainer:
		cancel()
		_ = session.Close()
		<-toContainer
	case result = <-toContainer:
		cancel()
		_ = session.Close()
		<-fromContainer
	case <-ctx.Done():
		cancel()
		_ = session.Close()
		<-toContainer
		<-fromContainer
	}
	<-resizeDone
	if errors.Is(result, errDetached) || errors.Is(result, io.EOF) ||
		errors.Is(result, net.ErrClosed) || ctx.Err() != nil {
		return nil
	}
	return result
}

type detachWriter struct{ io.Writer }

func (w detachWriter) Write(data []byte) (int, error) {
	const ctrlRightBracket = 0x1d
	index := bytes.IndexByte(data, ctrlRightBracket)
	if index < 0 {
		return w.Writer.Write(data)
	}
	if index > 0 {
		n, err := w.Writer.Write(data[:index])
		if err != nil {
			return n, err
		}
		if n != index {
			return n, io.ErrShortWrite
		}
	}
	return index, errDetached
}

func watchTerminalSize(ctx context.Context, session Terminal, size func() (int, int, error)) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	var lastWidth, lastHeight int
	for {
		width, height, err := size()
		if err == nil && width > 0 && height > 0 && (width != lastWidth || height != lastHeight) {
			resizeCtx, stop := context.WithTimeout(ctx, 2*time.Second)
			err := session.Resize(resizeCtx, uint(width), uint(height))
			stop()
			if err == nil {
				lastWidth, lastHeight = width, height
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
