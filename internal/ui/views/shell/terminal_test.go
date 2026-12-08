package shell

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDetachWriterKeepsInputBeforeShortcut(t *testing.T) {
	var received bytes.Buffer
	writer := detachWriter{&received}
	n, err := writer.Write([]byte("λ\x03\x1dignored"))
	require.ErrorIs(t, err, errDetached)
	require.Equal(t, len("λ\x03"), n)
	require.Equal(t, "λ\x03", received.String())
}

type relayTestTerminal struct {
	io.WriteCloser
	copyOutput func() error
}

func (s relayTestTerminal) CopyOutput(_, _ io.Writer) error          { return s.copyOutput() }
func (s relayTestTerminal) Resize(context.Context, uint, uint) error { return nil }
func (s relayTestTerminal) AcceptsInput() bool                       { return true }

func TestTerminalRemoteExitCancelsLocalInput(t *testing.T) {
	_, input := io.Pipe()
	inputExited := make(chan struct{})
	session := relayTestTerminal{
		WriteCloser: input,
		copyOutput:  func() error { return nil },
	}
	require.NoError(t, relayTerminal(t.Context(), session, io.Discard, io.Discard,
		func(ctx context.Context, _ io.Writer) error {
			<-ctx.Done()
			close(inputExited)
			return ctx.Err()
		},
		func() (int, int, error) { return 80, 24, nil },
	))
	select {
	case <-inputExited:
	default:
		t.Fatal("terminal returned before releasing input")
	}
	_, err := input.Write([]byte("test"))
	require.ErrorIs(t, err, io.ErrClosedPipe)
}
