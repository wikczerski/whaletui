package readtask

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type resultQueue struct {
	ctx     context.Context
	results chan func()
}

func (q resultQueue) ReadContext() context.Context { return q.ctx }
func (q resultQueue) QueueReadResult(apply func()) { q.results <- apply }

func TestTaskDiscardsSupersededResult(t *testing.T) {
	queue := resultQueue{ctx: context.Background(), results: make(chan func(), 2)}
	var task Task[string]
	var applied []string
	fetch := func(value string) {
		task.Start(queue, time.Second, func(context.Context) (string, error) {
			return value, nil
		}, func(result string, err error) {
			require.NoError(t, err)
			applied = append(applied, result)
		})
	}

	fetch("old")
	oldResult := nextResult(t, queue.results)
	fetch("new")
	oldResult()
	require.Empty(t, applied)

	nextResult(t, queue.results)()
	require.Equal(t, []string{"new"}, applied)
	require.False(t, task.Pending())
}

func TestTaskCancelsReadWithUI(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	queue := resultQueue{ctx: ctx, results: make(chan func(), 1)}
	var task Task[string]
	canceled := make(chan error, 1)

	task.Start(queue, time.Second, func(ctx context.Context) (string, error) {
		<-ctx.Done()
		canceled <- ctx.Err()
		return "", ctx.Err()
	}, func(string, error) { t.Error("canceled read applied") })
	cancel()

	select {
	case err := <-canceled:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("Docker read was not canceled")
	}
}

func nextResult(t *testing.T, queue <-chan func()) func() {
	t.Helper()
	select {
	case result := <-queue:
		return result
	case <-time.After(time.Second):
		t.Fatal("Docker read did not publish its result")
		return nil
	}
}
