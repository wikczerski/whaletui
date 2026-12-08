package services

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/swarm"
	dockertypes "github.com/wikczerski/whaletui/internal/docker/types"
	"github.com/wikczerski/whaletui/internal/docker/utils"
)

const (
	swarmServiceLabel = "com.docker.swarm.service.id"
	swarmTaskLabel    = "com.docker.swarm.task.id"
)

// ListSwarmServiceTasks returns current and historical tasks for a service.
func (s *SwarmService) ListSwarmServiceTasks(ctx context.Context, serviceID string) ([]dockertypes.SwarmTask, error) {
	if err := s.validateClient(); err != nil {
		return nil, err
	}
	if err := utils.ValidateID(serviceID, "service ID"); err != nil {
		return nil, err
	}
	tasks, err := s.cli.TaskList(ctx, swarm.TaskListOptions{
		Filters: filters.NewArgs(filters.Arg("service", serviceID)),
	})
	if err != nil {
		return nil, fmt.Errorf("list tasks for service %s: %w", serviceID, err)
	}
	result := make([]dockertypes.SwarmTask, 0, len(tasks))
	if len(tasks) == 0 {
		return result, nil
	}

	nodes := s.resolveTaskNodes(ctx, tasks)
	localNode := s.connectedNodeID(ctx)
	var local map[string]container.Summary
	if slices.ContainsFunc(tasks, func(task swarm.Task) bool {
		return task.ServiceID == serviceID && (localNode == "" || task.NodeID == localNode) &&
			task.Status.ContainerStatus != nil && task.Status.ContainerStatus.ContainerID != ""
	}) {
		local = s.listLocalServiceContainers(ctx, serviceID)
	}
	for _, task := range tasks {
		if task.ServiceID != serviceID {
			continue
		}
		item := describeSwarmTask(task, nodes[task.NodeID])
		item.OnConnectedNode = localNode != "" && item.NodeID == localNode
		if match, ok := local[item.ContainerID]; ok && (localNode == "" || item.OnConnectedNode) &&
			matchesSwarmContainer(item, match.ID, match.Labels) {
			item.OnConnectedNode = true
			item.OnConnectedEngine = true
			if len(match.Names) > 0 {
				item.ContainerName = strings.TrimPrefix(match.Names[0], "/")
			}
		}
		result = append(result, item)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(result, compareSwarmTasks)
	return result, nil
}

// InspectSwarmTask re-reads the exact task before an action is dispatched.
func (s *SwarmService) InspectSwarmTask(ctx context.Context, taskID string) (dockertypes.SwarmTask, error) {
	task, err := s.inspectTask(ctx, taskID)
	if err != nil {
		return dockertypes.SwarmTask{}, err
	}
	var node swarm.Node
	if task.NodeID != "" {
		node, _ = s.InspectSwarmNode(ctx, task.NodeID)
	}
	item := describeSwarmTask(task, node)
	localNode := s.connectedNodeID(ctx)
	item.OnConnectedNode = localNode != "" && item.NodeID == localNode
	if err := ctx.Err(); err != nil {
		return dockertypes.SwarmTask{}, err
	}
	if item.ContainerID == "" || (localNode != "" && !item.OnConnectedNode) {
		return item, nil
	}
	local, err := s.cli.ContainerInspect(ctx, item.ContainerID)
	if ctx.Err() != nil {
		return dockertypes.SwarmTask{}, ctx.Err()
	}
	if err == nil && local.Config != nil && matchesSwarmContainer(item, local.ID, local.Config.Labels) {
		item.OnConnectedNode = true
		item.OnConnectedEngine = true
		item.ContainerName = strings.TrimPrefix(local.Name, "/")
	}
	return item, nil
}

func (s *SwarmService) connectedNodeID(ctx context.Context) string {
	info, err := s.cli.Info(ctx)
	if err != nil {
		s.log.Debug("Could not resolve the connected Swarm node", "error", err)
		return ""
	}
	return info.Swarm.NodeID
}

// GetSwarmTaskLogs reads an individual task's logs through the manager.
func (s *SwarmService) GetSwarmTaskLogs(ctx context.Context, taskID string) (string, error) {
	task, err := s.inspectTask(ctx, taskID)
	if err != nil {
		return "", err
	}
	spec := task.Spec.ContainerSpec
	if spec == nil {
		return "", fmt.Errorf("task %s does not have a container specification", taskID)
	}
	response, err := s.cli.TaskLogs(ctx, taskID, container.LogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Timestamps: true,
		Tail:       "100",
	})
	if err != nil {
		return "", fmt.Errorf("get logs for task %s: %w", taskID, err)
	}
	defer s.closeServiceLogsResponse(response)
	return readDockerOutput(response, spec.TTY)
}

func (s *SwarmService) inspectTask(ctx context.Context, taskID string) (swarm.Task, error) {
	if err := s.validateClient(); err != nil {
		return swarm.Task{}, err
	}
	if err := utils.ValidateID(taskID, "task ID"); err != nil {
		return swarm.Task{}, err
	}
	task, _, err := s.cli.TaskInspectWithRaw(ctx, taskID)
	if err != nil {
		return swarm.Task{}, fmt.Errorf("inspect task %s: %w", taskID, err)
	}
	if task.ID != taskID {
		return swarm.Task{}, fmt.Errorf("Docker returned a different task for %s", taskID)
	}
	return task, nil
}

func (s *SwarmService) resolveTaskNodes(ctx context.Context, tasks []swarm.Task) map[string]swarm.Node {
	nodeFilters := filters.NewArgs()
	for _, task := range tasks {
		if task.NodeID != "" {
			nodeFilters.Add("id", task.NodeID)
		}
	}
	if nodeFilters.Len() == 0 {
		return nil
	}
	nodes, err := s.cli.NodeList(ctx, swarm.NodeListOptions{Filters: nodeFilters})
	if err != nil {
		s.log.Debug("Could not resolve Swarm task nodes", "error", err)
		return nil
	}
	byID := make(map[string]swarm.Node, len(nodes))
	for _, node := range nodes {
		byID[node.ID] = node
	}
	return byID
}

func (s *SwarmService) listLocalServiceContainers(ctx context.Context, serviceID string) map[string]container.Summary {
	containers, err := s.cli.ContainerList(ctx, container.ListOptions{
		All:     true,
		Filters: filters.NewArgs(filters.Arg("label", swarmServiceLabel+"="+serviceID)),
	})
	if err != nil {
		s.log.Debug("Could not resolve service containers on the connected engine", "error", err)
		return nil
	}
	byID := make(map[string]container.Summary, len(containers))
	for _, item := range containers {
		byID[item.ID] = item
	}
	return byID
}

func describeSwarmTask(task swarm.Task, node swarm.Node) dockertypes.SwarmTask {
	item := dockertypes.SwarmTask{
		ID:           task.ID,
		ServiceID:    task.ServiceID,
		Name:         task.Name,
		Slot:         task.Slot,
		NodeID:       task.NodeID,
		NodeName:     node.Description.Hostname,
		NodeAddress:  node.Status.Addr,
		State:        string(task.Status.State),
		DesiredState: string(task.DesiredState),
		Message:      task.Status.Message,
		Error:        task.Status.Err,
		Created:      task.CreatedAt,
	}
	if spec := task.Spec.ContainerSpec; spec != nil {
		item.Image = spec.Image
	}
	if status := task.Status.ContainerStatus; status != nil && status.ContainerID != "" {
		item.ContainerID = status.ContainerID
		switch task.Status.State {
		case swarm.TaskStateComplete, swarm.TaskStateFailed, swarm.TaskStateShutdown:
			exitCode := status.ExitCode
			item.ExitCode = &exitCode
		}
	}
	return item
}

func matchesSwarmContainer(task dockertypes.SwarmTask, id string, labels map[string]string) bool {
	return task.ID != "" && task.ServiceID != "" && id == task.ContainerID && id != "" &&
		labels[swarmTaskLabel] == task.ID && labels[swarmServiceLabel] == task.ServiceID
}

func compareSwarmTasks(left, right dockertypes.SwarmTask) int {
	if order := cmp.Compare(left.Slot, right.Slot); order != 0 {
		return order
	}
	if order := right.Created.Compare(left.Created); order != 0 {
		return order
	}
	return cmp.Compare(left.ID, right.ID)
}
