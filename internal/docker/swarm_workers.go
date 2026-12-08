package docker

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/client"
	dockertypes "github.com/wikczerski/whaletui/internal/docker/types"
)

// ErrStaleSwarmTask indicates that a selected task's container can no longer be addressed.
var ErrStaleSwarmTask = errors.New("the selected Swarm task container changed or was removed")

type swarmWorkerPool struct {
	mu      sync.Mutex
	clients map[string]*Client
	closed  bool
}

// HasSwarmNodeEndpoint reports whether a remote node has a configured endpoint.
func (c *Client) HasSwarmNodeEndpoint(nodeID string) bool {
	if c.cfg == nil || nodeID == "" {
		return false
	}
	endpoint := c.cfg.SwarmNodes[nodeID]
	return endpoint.Host != "" || endpoint.Context != ""
}

// SwarmTaskEngine returns the verified owning engine for the exact task container.
func (c *Client) SwarmTaskEngine(ctx context.Context, task dockertypes.SwarmTask) (*Client, error) {
	if task.NodeID == "" || task.ContainerID == "" {
		return nil, ErrStaleSwarmTask
	}
	target := c
	if task.OnConnectedEngine {
		if err := target.verifySwarmNode(ctx, task.NodeID); err != nil {
			return nil, err
		}
	} else {
		var err error
		target, err = c.getSwarmWorker(ctx, task.NodeID)
		if err != nil {
			return nil, err
		}
	}
	if err := target.verifySwarmContainer(ctx, task); err != nil {
		return nil, err
	}
	return target, nil
}

func (c *Client) getSwarmWorker(ctx context.Context, nodeID string) (*Client, error) {
	if !c.HasSwarmNodeEndpoint(nodeID) {
		return nil, fmt.Errorf(
			"configure a Docker endpoint for Swarm node %s to use container actions",
			nodeID,
		)
	}
	pool := &c.workers
	cached, closed := pool.lookup(nodeID)
	if closed {
		return nil, errors.New("the Swarm worker connections are closed")
	}
	if cached != nil {
		if err := cached.verifySwarmNode(ctx, nodeID); err != nil {
			if ctx.Err() == nil {
				pool.discard(nodeID, cached)
			}
			return nil, err
		}
		return cached, nil
	}
	worker, err := openSwarmWorker(ctx, c.cfg.SwarmNodes[nodeID], c.log)
	if err != nil {
		return nil, fmt.Errorf("connect to Swarm node %s: %w", nodeID, err)
	}
	if err := worker.verifySwarmNode(ctx, nodeID); err != nil {
		_ = worker.Close()
		return nil, err
	}
	return pool.cache(ctx, nodeID, worker)
}

func (pool *swarmWorkerPool) cache(
	ctx context.Context,
	nodeID string,
	worker *Client,
) (*Client, error) {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if pool.closed || ctx.Err() != nil {
		_ = worker.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("the Swarm worker connections are closed")
	}
	if pool.clients == nil {
		pool.clients = make(map[string]*Client)
	}
	if existing := pool.clients[nodeID]; existing != nil {
		_ = worker.Close()
		return existing, nil
	}
	pool.clients[nodeID] = worker
	return worker, nil
}

func (p *swarmWorkerPool) lookup(nodeID string) (*Client, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.clients[nodeID], p.closed
}

func (p *swarmWorkerPool) discard(nodeID string, worker *Client) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.clients[nodeID] == worker {
		delete(p.clients, nodeID)
		_ = worker.Close()
	}
}

func (p *swarmWorkerPool) close() error {
	p.mu.Lock()
	p.closed = true
	clients := p.clients
	p.clients = nil
	p.mu.Unlock()

	var failures []error
	for nodeID, worker := range clients {
		if err := worker.Close(); err != nil {
			failures = append(failures, fmt.Errorf("close node %s: %w", nodeID, err))
		}
	}
	return errors.Join(failures...)
}

func (c *Client) verifySwarmNode(ctx context.Context, nodeID string) error {
	info, err := c.cli.Info(ctx, client.InfoOptions{})
	if err != nil {
		return fmt.Errorf("verify Docker endpoint for Swarm node %s: %w", nodeID, err)
	}
	actualNodeID := info.Info.Swarm.NodeID
	if actualNodeID != nodeID {
		return fmt.Errorf(
			"expected Swarm node %q, Docker endpoint reports %q",
			nodeID,
			actualNodeID,
		)
	}
	return nil
}

func (c *Client) verifySwarmContainer(ctx context.Context, task dockertypes.SwarmTask) error {
	inspected, err := c.cli.ContainerInspect(
		ctx,
		task.ContainerID,
		client.ContainerInspectOptions{},
	)
	info := inspected.Container
	if errdefs.IsNotFound(err) {
		return ErrStaleSwarmTask
	}
	if err != nil {
		return fmt.Errorf("verify task container on node %s: %w", task.NodeID, err)
	}
	if info.ID != task.ContainerID || info.Config == nil ||
		info.Config.Labels["com.docker.swarm.task.id"] != task.ID ||
		info.Config.Labels["com.docker.swarm.service.id"] != task.ServiceID {
		return ErrStaleSwarmTask
	}
	return nil
}
