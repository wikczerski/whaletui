package logs

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	sharedmocks "github.com/wikczerski/whaletui/internal/mocks/shared"
	"github.com/wikczerski/whaletui/internal/shared/interfaces"
)

func TestNewLogsService(t *testing.T) {
	mockContainerService := sharedmocks.NewMockContainerService(t)
	logsService := NewLogsService(mockContainerService, nil)

	assert.NotNil(t, logsService)
}

func TestLogsService_GetLogs_Container(t *testing.T) {
	mockContainerService := sharedmocks.NewMockContainerService(t)
	mockContainerService.EXPECT().
		GetContainerLogs(context.Background(), "test-container-id").
		Return("test logs", nil)

	logsService := NewLogsService(mockContainerService, nil)

	ctx := context.Background()

	// Test container logs
	logs, err := logsService.GetLogs(ctx, "container", "test-container-id")

	assert.NoError(t, err)
	assert.Equal(t, "test logs", logs)
}

func TestLogsService_GetLogs_UnsupportedResourceType(t *testing.T) {
	mockContainerService := sharedmocks.NewMockContainerService(t)
	logsService := NewLogsService(mockContainerService, nil)

	ctx := context.Background()

	// Test unsupported resource type
	logs, err := logsService.GetLogs(ctx, "unsupported", "test-id")

	assert.Error(t, err)
	assert.Equal(t, "", logs)
	assert.Contains(t, err.Error(), "unsupported resource type")
}

func TestLogsService_GetActions(t *testing.T) {
	mockContainerService := sharedmocks.NewMockContainerService(t)
	logsService := NewLogsService(mockContainerService, nil)

	actions := logsService.GetActions()

	expectedActions := map[rune]string{
		'f': "Follow logs",
		't': "Tail logs",
		's': "Save logs",
		'c': "Clear logs",
		'w': "Wrap text",
	}

	assert.Equal(t, expectedActions, actions)
}

func TestLogsService_GetActionsString(t *testing.T) {
	mockContainerService := sharedmocks.NewMockContainerService(t)
	logsService := NewLogsService(mockContainerService, nil)

	actionsString := logsService.GetActionsString()

	expectedString := "<f> Follow logs\n<t> Tail logs\n<s> Save logs\n<c> Clear logs\n<w> Wrap text"
	assert.Equal(t, expectedString, actionsString)
}

func TestLogsService_GetLogs_Service(t *testing.T) {
	mockContainerService := sharedmocks.NewMockContainerService(t)
	mockSwarmService := sharedmocks.NewMockSwarmServiceService(t)
	mockSwarmService.EXPECT().
		GetServiceLogs(context.Background(), "test-service-id").
		Return("service logs", nil)

	logsService := NewLogsService(mockContainerService, mockSwarmService)

	ctx := context.Background()

	// Test service logs
	logs, err := logsService.GetLogs(ctx, "service", "test-service-id")

	assert.NoError(t, err)
	assert.Equal(t, "service logs", logs)
}

type taskLogFixture struct {
	interfaces.SwarmServiceService
	logs func(context.Context, string) (string, error)
}

func (s taskLogFixture) GetTaskLogs(ctx context.Context, id string) (string, error) {
	return s.logs(ctx, id)
}

func TestLogsService_GetLogs_Task(t *testing.T) {
	ctx := context.Background()
	service := NewLogsService(nil, taskLogFixture{
		logs: func(gotCtx context.Context, id string) (string, error) {
			assert.Equal(t, ctx, gotCtx)
			assert.Equal(t, "worker-task", id)
			return "worker task output", nil
		},
	})
	output, err := service.GetLogs(ctx, "task", "worker-task")
	assert.NoError(t, err)
	assert.Equal(t, "worker task output", output)

	service = NewLogsService(nil, nil)
	_, err = service.GetLogs(ctx, "task", "worker-task")
	assert.ErrorContains(t, err, "Swarm task logs service not available")
}
