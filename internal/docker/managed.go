package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// ManagedContainer describes a panel-owned container and its resource limits.
type ManagedContainer struct {
	ID               string
	ServerID         int64
	Name             string
	State            string
	CPULimitCores    float64
	MemoryLimitBytes int64
}

// HostInfo holds the host totals reported by Docker.
type HostInfo struct {
	CPUCount         int
	MemoryTotalBytes int64
	DockerRootDir    string
}

// ContainerStats holds the latest usage sample for a container.
type ContainerStats struct {
	CPUUsageCores    float64
	MemoryUsageBytes uint64
}

// HostInfo reads host totals from Docker Engine info.
func (c *Client) HostInfo(ctx context.Context) (HostInfo, error) {
	result, err := c.api.Info(ctx, client.InfoOptions{})
	if err != nil {
		return HostInfo{}, fmt.Errorf("docker info: %w", err)
	}
	return HostInfo{
		CPUCount:         result.Info.NCPU,
		MemoryTotalBytes: result.Info.MemTotal,
		DockerRootDir:    result.Info.DockerRootDir,
	}, nil
}

// ListManagedContainers lists owned containers with valid server IDs and
// inspects each one to read its name, state, and resource limits.
func (c *Client) ListManagedContainers(ctx context.Context) ([]ManagedContainer, error) {
	summaries, err := c.ListOwnedContainers(ctx)
	if err != nil {
		return nil, err
	}

	managed := make([]ManagedContainer, 0, len(summaries))
	for _, summary := range summaries {
		serverID, err := strconv.ParseInt(summary.Labels[LabelServerID], 10, 64)
		if err != nil || serverID <= 0 {
			continue
		}
		inspect, err := c.InspectOwnedContainer(ctx, summary.ID)
		if err != nil {
			if errors.Is(err, ErrNotOwned) || errdefs.IsNotFound(err) {
				continue
			}
			return nil, err
		}

		state := string(summary.State)
		if inspect.State != nil {
			state = string(inspect.State.Status)
		}
		name := strings.TrimPrefix(inspect.Name, "/")
		if name == "" && len(summary.Names) > 0 {
			name = strings.TrimPrefix(summary.Names[0], "/")
		}

		var cpuLimit float64
		var memoryLimit int64
		if inspect.HostConfig != nil {
			if inspect.HostConfig.Resources.NanoCPUs > 0 {
				cpuLimit = float64(inspect.HostConfig.Resources.NanoCPUs) / 1e9
			}
			if inspect.HostConfig.Resources.Memory > 0 {
				memoryLimit = inspect.HostConfig.Resources.Memory
			}
		}

		managed = append(managed, ManagedContainer{
			ID:               inspect.ID,
			ServerID:         serverID,
			Name:             name,
			State:            state,
			CPULimitCores:    cpuLimit,
			MemoryLimitBytes: memoryLimit,
		})
	}
	return managed, nil
}

// ContainerStats reads a one-shot stats sample with the previous sample for
// CPU delta calculation.
func (c *Client) ContainerStats(ctx context.Context, containerID string) (ContainerStats, error) {
	result, err := c.api.ContainerStats(ctx, containerID, client.ContainerStatsOptions{
		Stream:                false,
		IncludePreviousSample: true,
	})
	if err != nil {
		return ContainerStats{}, fmt.Errorf("read stats for container %q: %w", containerID, err)
	}
	defer result.Body.Close()

	var stats container.StatsResponse
	if err := json.NewDecoder(result.Body).Decode(&stats); err != nil {
		return ContainerStats{}, fmt.Errorf("decode stats for container %q: %w", containerID, err)
	}
	return ContainerStats{
		CPUUsageCores:    cpuUsageCores(stats),
		MemoryUsageBytes: memoryUsageBytes(stats),
	}, nil
}

// Events returns a coalesced signal channel for managed container events.
// The channel closes when the context ends or the Docker event stream stops;
// callers reopen it to continue watching.
func (c *Client) Events(ctx context.Context) <-chan struct{} {
	out := make(chan struct{}, 1)
	filters := make(client.Filters).
		Add("type", "container").
		Add("label", LabelManaged+"="+managedLabelValue)
	result := c.api.Events(ctx, client.EventsListOptions{Filters: filters})

	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case <-result.Err:
				return
			case _, ok := <-result.Messages:
				if !ok {
					return
				}
				select {
				case out <- struct{}{}:
				default:
				}
			}
		}
	}()
	return out
}

func cpuUsageCores(stats container.StatsResponse) float64 {
	currentCPU := stats.CPUStats.CPUUsage.TotalUsage
	previousCPU := stats.PreCPUStats.CPUUsage.TotalUsage
	currentSystem := stats.CPUStats.SystemUsage
	previousSystem := stats.PreCPUStats.SystemUsage
	if currentCPU <= previousCPU || currentSystem <= previousSystem {
		return 0
	}
	cpus := float64(stats.CPUStats.OnlineCPUs)
	if cpus == 0 {
		cpus = float64(len(stats.CPUStats.CPUUsage.PercpuUsage))
	}
	if cpus == 0 {
		cpus = 1
	}
	return float64(currentCPU-previousCPU) / float64(currentSystem-previousSystem) * cpus
}

func memoryUsageBytes(stats container.StatsResponse) uint64 {
	usage := stats.MemoryStats.Usage
	cache, ok := stats.MemoryStats.Stats["total_inactive_file"]
	if !ok {
		cache = stats.MemoryStats.Stats["inactive_file"]
	}
	if cache >= usage {
		return 0
	}
	return usage - cache
}
