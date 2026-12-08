package handlers

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wikczerski/whaletui/internal/ui/interfaces"
)

type creationUI struct {
	interfaces.UIInterface
	factory *creationFactory
}

func (ui creationUI) GetServices() interfaces.ServiceFactoryInterface { return ui.factory }
func (ui creationUI) GetApp() any                                     { return nil }

type creationFactory struct {
	interfaces.ServiceFactoryInterface
	received chan []string
}

func (f *creationFactory) CreateContainer(
	_ context.Context,
	name, image string,
	command []string,
) error {
	f.received <- append([]string{"container", name, image}, command...)
	return nil
}

func (f *creationFactory) CreateInteractiveContainer(
	_ context.Context,
	name, image string,
	command []string,
) error {
	f.received <- append([]string{"container", "-it", name, image}, command...)
	return nil
}

func (f *creationFactory) CreateNetwork(_ context.Context, name, driver string) error {
	f.received <- []string{"network", name, driver}
	return nil
}

func (f *creationFactory) CreateVolume(_ context.Context, name, driver string) error {
	f.received <- []string{"volume", name, driver}
	return nil
}

func TestCommandCreatesRequestedResource(t *testing.T) {
	for _, tt := range []struct {
		input string
		want  []string
	}{
		{
			input: `create container my-container alpine:3.22 sh -c 'printf "%s" "hello world"'`,
			want:  []string{"container", "my-container", "alpine:3.22", "sh", "-c", `printf "%s" "hello world"`},
		},
		{
			input: "create container -it shell alpine:3.22 sh",
			want:  []string{"container", "-it", "shell", "alpine:3.22", "sh"},
		},
		{input: "create network my-network bridge", want: []string{"network", "my-network", "bridge"}},
		{input: "create volume my-volume", want: []string{"volume", "my-volume", ""}},
	} {
		t.Run(tt.input, func(t *testing.T) {
			factory := &creationFactory{received: make(chan []string, 1)}
			handler := NewCommandHandler(creationUI{factory: factory})
			require.True(t, handler.processCommand(tt.input))
			select {
			case arguments := <-factory.received:
				require.Equal(t, tt.want, arguments)
			case <-time.After(time.Second):
				t.Fatal("creation command was not dispatched")
			}
		})
	}
}

func TestCreateCommandRejectsMalformedArguments(t *testing.T) {
	handler := NewCommandHandler(creationUI{})
	for _, command := range []string{
		"create", "create container name", "create volume name driver extra",
		"create network ''", "create unexpected name", "create container name alpine 'incomplete",
	} {
		require.False(t, handler.processCommand(command), "%q should stay in command mode", command)
	}
}
