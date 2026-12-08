package container

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	dockertypes "github.com/moby/moby/api/types/container"
	"github.com/rivo/tview"
	dockerutils "github.com/wikczerski/whaletui/internal/docker/utils"
)

type statsResult struct {
	sample dockertypes.StatsResponse
	err    error
}

// StatsView displays the latest sample for a container.
type StatsView struct {
	*tview.TextView
	ctx      context.Context
	cancel   context.CancelFunc
	fetch    func(context.Context) (dockertypes.StatsResponse, error)
	results  chan statsResult
	fetching bool
}

func NewStatsView(
	fetch func(context.Context) (dockertypes.StatsResponse, error),
	back func(),
) *StatsView {
	ctx, cancel := context.WithCancel(context.Background())
	text := tview.NewTextView().SetText("Loading container stats…")
	text.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyEscape, tcell.KeyEnter:
			back()
			return nil
		default:
			return event
		}
	})
	return &StatsView{
		TextView: text,
		ctx:      ctx,
		cancel:   cancel,
		fetch:    fetch,
		results:  make(chan statsResult, 1),
	}
}

// Refresh applies the completed sample and starts the next read when idle.
func (v *StatsView) Refresh() {
	select {
	case result := <-v.results:
		v.fetching = false
		if result.err != nil {
			v.SetText(fmt.Sprintf("Could not read container stats: %v", result.err))
		} else {
			v.SetText(formatStats(result.sample))
		}
	default:
	}
	if v.fetching {
		return
	}
	v.fetching = true
	go func() {
		ctx, cancel := context.WithTimeout(v.ctx, 5*time.Second)
		defer cancel()
		stats, err := v.fetch(ctx)
		v.results <- statsResult{sample: stats, err: err}
	}()
}

func (v *StatsView) Close() {
	v.cancel()
}

func formatStats(stats dockertypes.StatsResponse) string {
	if stats.Read.IsZero() {
		return "No stats available. Start the container to see resource usage."
	}
	var received, transmitted uint64
	for _, iface := range stats.Networks {
		received += iface.RxBytes
		transmitted += iface.TxBytes
	}
	read := stats.StorageStats.ReadSizeBytes
	written := stats.StorageStats.WriteSizeBytes
	for _, io := range stats.BlkioStats.IoServiceBytesRecursive {
		switch strings.ToLower(io.Op) {
		case "read":
			read += io.Value
		case "write":
			written += io.Value
		}
	}
	memory := sizeForStats(memoryUsage(stats))
	if stats.MemoryStats.Limit > 0 {
		memory += " / " + sizeForStats(stats.MemoryStats.Limit)
	}
	return fmt.Sprintf(
		"CPU          %s\nMemory       %s\nNetwork I/O  %s received / %s sent"+
			"\nDisk I/O     %s read / %s written\n\nUpdated %s",
		formatCPU(stats),
		memory,
		sizeForStats(received),
		sizeForStats(transmitted),
		sizeForStats(read),
		sizeForStats(written),
		stats.Read.Local().Format("15:04:05"),
	)
}

func memoryUsage(stats dockertypes.StatsResponse) uint64 {
	mem := stats.MemoryStats.Usage
	if cache, ok := stats.MemoryStats.Stats["total_inactive_file"]; ok && cache < mem {
		mem -= cache
	} else if cache := stats.MemoryStats.Stats["inactive_file"]; cache < mem {
		mem -= cache
	}
	if stats.MemoryStats.PrivateWorkingSet > 0 {
		mem = stats.MemoryStats.PrivateWorkingSet
	}
	return mem
}

func sizeForStats(bytes uint64) string {
	return dockerutils.FormatSize(int64(min(bytes, math.MaxInt64)))
}

func formatCPU(stats dockertypes.StatsResponse) string {
	current, previous := stats.CPUStats, stats.PreCPUStats
	if current.CPUUsage.TotalUsage < previous.CPUUsage.TotalUsage {
		return "—"
	}
	usage := float64(current.CPUUsage.TotalUsage - previous.CPUUsage.TotalUsage)
	if previous.SystemUsage > 0 && current.SystemUsage > previous.SystemUsage {
		cpus := float64(current.OnlineCPUs)
		if cpus == 0 {
			cpus = float64(len(current.CPUUsage.PercpuUsage))
		}
		return fmt.Sprintf(
			"%.2f%%",
			100*usage*cpus/float64(current.SystemUsage-previous.SystemUsage),
		)
	}
	if elapsed := stats.Read.Sub(
		stats.PreRead,
	); !stats.PreRead.IsZero() && elapsed > 0 &&
		stats.NumProcs > 0 {
		return fmt.Sprintf(
			"%.2f%%",
			100*usage/(float64(elapsed.Nanoseconds())/100*float64(stats.NumProcs)),
		)
	}
	return "—"
}
