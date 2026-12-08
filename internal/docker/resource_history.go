package docker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/moby/moby/api/types/events"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/client"
	"github.com/wikczerski/whaletui/internal/docker/utils"
)

// ResourceHistory reads image layers or recent lifecycle events for one resource.
func (c *Client) ResourceHistory(ctx context.Context, kind, id string) (string, error) {
	if strings.TrimSpace(id) == "" {
		return "", errors.New("resource ID is required")
	}
	switch kind {
	case "image":
		layers, err := c.cli.ImageHistory(ctx, id)
		if err != nil {
			return "", fmt.Errorf("read image history: %w", err)
		}
		return formatImageLayers(layers.Items), nil
	case "container", "network", "volume":
		return c.resourceEvents(ctx, kind, id)
	default:
		return "", fmt.Errorf("history is unavailable for %s", kind)
	}
}

func formatImageLayers(layers []image.HistoryResponseItem) string {
	if len(layers) == 0 {
		return "Docker returned no image layers."
	}
	var output strings.Builder
	for _, layer := range layers {
		fmt.Fprintf(
			&output,
			"%s  %s  %s\n",
			time.Unix(layer.Created, 0).Local().Format(time.DateTime),
			utils.FormatSize(layer.Size),
			layer.ID,
		)
		if layer.CreatedBy != "" {
			fmt.Fprintln(&output, layer.CreatedBy)
		}
		if layer.Comment != "" {
			fmt.Fprintln(&output, layer.Comment)
		}
		fmt.Fprintln(&output)
	}
	return output.String()
}

func (c *Client) resourceEvents(ctx context.Context, kind, id string) (string, error) {
	now := time.Now()
	// Event timestamps and the upper bound are evaluated on the engine.
	if info, err := c.cli.Info(ctx, client.InfoOptions{}); err == nil {
		if engineNow, err := time.Parse(time.RFC3339Nano, info.Info.SystemTime); err == nil {
			now = engineNow
		}
	}
	stream := c.cli.Events(ctx, client.EventsListOptions{
		Since:   now.Add(-24 * time.Hour).Format(time.RFC3339Nano),
		Until:   now.Format(time.RFC3339Nano),
		Filters: client.Filters{}.Add("type", kind).Add(kind, id),
	})
	var recent []events.Message
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case event := <-stream.Messages:
			recent = append(recent, event)
		case err := <-stream.Err:
			if err != nil && !errors.Is(err, io.EOF) {
				return "", fmt.Errorf("read %s history: %w", kind, err)
			}
			return formatResourceEvents(recent), nil
		}
	}
}

func formatResourceEvents(recent []events.Message) string {
	if len(recent) == 0 {
		return "Docker retained no events for this resource in the last 24 hours."
	}
	var output strings.Builder
	output.WriteString("Recent events retained by Docker in the last 24 hours\n\n")
	for i := len(recent) - 1; i >= 0; i-- {
		event := recent[i]
		at := time.Unix(event.Time, 0)
		if event.TimeNano != 0 {
			at = time.Unix(0, event.TimeNano)
		}
		fmt.Fprintf(&output, "%s  %s", at.Local().Format(time.DateTime), event.Action)
		if exitCode := event.Actor.Attributes["exitCode"]; exitCode != "" {
			fmt.Fprintf(&output, "  (exit code %s)", exitCode)
		}
		if name := event.Actor.Attributes["container"]; name != "" {
			fmt.Fprintf(&output, "  container %s", name)
		}
		output.WriteByte('\n')
	}
	return output.String()
}
