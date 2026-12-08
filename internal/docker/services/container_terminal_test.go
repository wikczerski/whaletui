package services

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/require"
)

func TestContainerTerminalOutput(t *testing.T) {
	var framing, stdout, stderr bytes.Buffer
	writeDockerStreamFrame(&framing, stdcopy.Stdout, "output")
	writeDockerStreamFrame(&framing, stdcopy.Stderr, "error")
	multiplexed := ContainerTerminal{
		response: client.HijackedResponse{Reader: bufio.NewReader(&framing)},
	}
	require.NoError(t, multiplexed.CopyOutput(&stdout, &stderr))
	require.Equal(t, "output", stdout.String())
	require.Equal(t, "error", stderr.String())

	stdout.Reset()
	stderr.Reset()
	raw := ContainerTerminal{
		tty: true,
		response: client.HijackedResponse{
			Reader: bufio.NewReader(strings.NewReader("\x1b[32mλ\x1b[0m")),
		},
	}
	require.NoError(t, raw.CopyOutput(&stdout, &stderr))
	require.Equal(t, "\x1b[32mλ\x1b[0m", stdout.String())
	require.Empty(t, stderr.String())
}

func writeDockerStreamFrame(wire *bytes.Buffer, stream stdcopy.StdType, data string) {
	var header [8]byte
	header[0] = byte(stream)
	binary.BigEndian.PutUint32(header[4:], uint32(len(data)))
	wire.Write(header[:])
	wire.WriteString(data)
}

func TestAttachTerminalCancelsUpgrade(t *testing.T) {
	upgrade := make(chan struct{})
	connectionClosed := make(chan struct{})
	dial := func(context.Context, string, string) (net.Conn, error) {
		local, server := net.Pipe()
		go func() {
			defer func() { _ = server.Close() }()
			reader := bufio.NewReader(server)
			request, err := http.ReadRequest(reader)
			if err != nil {
				t.Error(err)
				return
			}
			_ = request.Body.Close()
			switch request.URL.Path {
			case "/v1.51/containers/fixture/json":
				body := `{"State":{"Running":true},"Config":{"Tty":true,"OpenStdin":true}}`
				_, _ = fmt.Fprintf(
					server,
					"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n"+
						"Content-Length: %d\r\nConnection: close\r\n\r\n%s",
					len(body),
					body,
				)
			case "/v1.51/containers/fixture/attach":
				if request.URL.Query().Get("stdin") != "1" {
					t.Error("attach did not request stdin")
				}
				close(upgrade)
				_, _ = io.Copy(io.Discard, reader)
				close(connectionClosed)
			default:
				t.Errorf("unexpected request %q", request.URL)
			}
		}()
		return local, nil
	}
	engine, err := client.New(
		client.WithHost("tcp://fixture:2375"),
		client.WithAPIVersion("1.51"),
		client.WithDialContext(dial),
	)
	require.NoError(t, err)
	defer func() { _ = engine.Close() }()

	service := NewContainerService(engine, slog.Default())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := service.AttachTerminal(ctx, "fixture")
		done <- err
	}()
	select {
	case <-upgrade:
	case err := <-done:
		t.Fatalf("attach returned before the upgrade request: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("attach did not reach the upgrade request")
	}
	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("attach upgrade did not return after cancellation")
	}
	select {
	case <-connectionClosed:
	case <-time.After(5 * time.Second):
		t.Fatal("attach upgrade connection was not closed")
	}
}
