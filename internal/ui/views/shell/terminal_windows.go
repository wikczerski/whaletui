package shell

import (
	"context"
	"io"
	"os"
	"runtime"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

var cancelSynchronousIO = windows.NewLazySystemDLL("kernel32.dll").NewProc("CancelSynchronousIo")

func prepareTerminalOutput(output *os.File) (func() error, error) {
	handle := windows.Handle(output.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(handle, &mode); err != nil {
		return nil, err
	}
	if err := windows.SetConsoleMode(
		handle,
		mode|windows.ENABLE_PROCESSED_OUTPUT|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING,
	); err != nil {
		return nil, err
	}
	return func() error { return windows.SetConsoleMode(handle, mode) }, nil
}

func copyTerminalInput(ctx context.Context, input *os.File, writer io.Writer) error {
	if err := cancelSynchronousIO.Find(); err != nil {
		return err
	}
	// Windows console input is synchronous. Give cancellation the reader's
	// actual thread handle and wait for it before returning to tcell input.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	thread, err := windows.OpenThread(windows.THREAD_TERMINATE, false, windows.GetCurrentThreadId())
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(thread) }()

	readerDone, cancelDone := make(chan struct{}), make(chan struct{})
	go interruptConsoleRead(ctx, thread, readerDone, cancelDone)
	defer func() {
		close(readerDone)
		<-cancelDone
	}()

	handle := windows.Handle(input.Fd())
	var inputBuffer [129]uint16
	var pending uint32
	for ctx.Err() == nil {
		var count uint32
		if err := windows.ReadConsole(
			handle,
			&inputBuffer[pending],
			uint32(len(inputBuffer))-pending,
			&count,
			nil,
		); err != nil {
			return err
		}
		end := pending + count
		pending = 0
		if end > 0 && inputBuffer[end-1] >= 0xd800 && inputBuffer[end-1] <= 0xdbff {
			end--
			pending = 1
		}
		if end > 0 {
			if _, err := io.WriteString(
				writer,
				string(utf16.Decode(inputBuffer[:end])),
			); err != nil {
				return err
			}
		}
		if pending != 0 {
			inputBuffer[0] = inputBuffer[end]
		}
	}
	return ctx.Err()
}

func interruptConsoleRead(
	ctx context.Context,
	thread windows.Handle,
	readerDone <-chan struct{},
	done chan<- struct{},
) {
	defer close(done)
	select {
	case <-readerDone:
		return
	case <-ctx.Done():
	}
	// Cancellation can race with the thread entering ReadConsole.
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		_, _, _ = cancelSynchronousIO.Call(uintptr(thread))
		select {
		case <-readerDone:
			return
		case <-ticker.C:
		}
	}
}
