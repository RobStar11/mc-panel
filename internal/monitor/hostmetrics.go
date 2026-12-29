package monitor

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/RobStar11/mc-panel/internal/docker"
)

type cpuSample struct {
	idle  uint64
	total uint64
}

type hostCollector struct {
	procRoot string
	statfs   func(path string, buf *syscall.Statfs_t) error
	prevCPU  *cpuSample
}

func (h *hostCollector) collect(info docker.HostInfo) HostMetrics {
	var metrics HostMetrics
	if info.CPUCount > 0 {
		cores := info.CPUCount
		metrics.CPUCores = &cores
	}
	if info.MemoryTotalBytes > 0 {
		total := info.MemoryTotalBytes
		metrics.MemoryTotalBytes = &total
		if available, ok := h.memAvailable(); ok {
			used := total - available
			if used < 0 {
				used = 0
			}
			metrics.MemoryUsedBytes = &used
		}
	}
	metrics.CPUUsagePercent = h.cpuUsagePercent()
	if info.DockerRootDir != "" {
		var stat syscall.Statfs_t
		if err := h.statfs(info.DockerRootDir, &stat); err == nil && stat.Blocks > 0 && stat.Bsize > 0 {
			total := int64(stat.Blocks) * int64(stat.Bsize)
			available := int64(stat.Bavail) * int64(stat.Bsize)
			if available > total {
				available = total
			}
			used := total - available
			metrics.DiskTotalBytes = &total
			metrics.DiskUsedBytes = &used
		}
	}
	return metrics
}

func (h *hostCollector) cpuUsagePercent() *float64 {
	sample, ok := h.readCPUSample()
	if !ok {
		return nil
	}
	previous := h.prevCPU
	h.prevCPU = &sample
	if previous == nil || sample.total <= previous.total || sample.idle < previous.idle {
		return nil
	}
	totalDelta := sample.total - previous.total
	idleDelta := sample.idle - previous.idle
	if idleDelta > totalDelta {
		idleDelta = totalDelta
	}
	usage := (1 - float64(idleDelta)/float64(totalDelta)) * 100
	if usage < 0 {
		usage = 0
	}
	if usage > 100 {
		usage = 100
	}
	return &usage
}

func (h *hostCollector) readCPUSample() (cpuSample, bool) {
	data, err := os.ReadFile(filepath.Join(h.procRoot, "stat"))
	if err != nil {
		return cpuSample{}, false
	}
	firstLine, _, _ := strings.Cut(string(data), "\n")
	fields := strings.Fields(firstLine)
	if len(fields) < 5 || fields[0] != "cpu" {
		return cpuSample{}, false
	}
	values := make([]uint64, 0, len(fields)-1)
	for _, field := range fields[1:] {
		value, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return cpuSample{}, false
		}
		values = append(values, value)
	}
	if len(values) < 4 {
		return cpuSample{}, false
	}
	idle := values[3]
	if len(values) > 4 {
		idle += values[4]
	}
	limit := 8
	if len(values) < limit {
		limit = len(values)
	}
	var total uint64
	for _, value := range values[:limit] {
		total += value
	}
	return cpuSample{idle: idle, total: total}, true
}

func (h *hostCollector) memAvailable() (int64, bool) {
	data, err := os.ReadFile(filepath.Join(h.procRoot, "meminfo"))
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(data), "\n") {
		key, rest, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(key) != "MemAvailable" {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) < 1 {
			return 0, false
		}
		value, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil || value < 0 {
			return 0, false
		}
		if len(fields) >= 2 && strings.EqualFold(fields[1], "kB") {
			value *= 1024
		}
		return value, true
	}
	return 0, false
}
