package monitor

const (
	EventSnapshot = "snapshot"
	EventStats    = "stats"
)

// Snapshot is the full dashboard state sent on connect, after container
// events, and periodically as a resync fallback.
type Snapshot struct {
	Docker   DockerState `json:"docker"`
	Host     HostMetrics `json:"host"`
	Capacity Capacity    `json:"capacity"`
	Servers  []Server    `json:"servers"`
}

type DockerState struct {
	Available bool `json:"available"`
}

type HostMetrics struct {
	CPUCores         *int     `json:"cpuCores"`
	CPUUsagePercent  *float64 `json:"cpuUsagePercent"`
	MemoryTotalBytes *int64   `json:"memoryTotalBytes"`
	MemoryUsedBytes  *int64   `json:"memoryUsedBytes"`
	DiskTotalBytes   *int64   `json:"diskTotalBytes"`
	DiskUsedBytes    *int64   `json:"diskUsedBytes"`
}

// Capacity is computed from host totals, a fixed margin, and the hard limits
// of running managed servers. Nil fields mean the value is unavailable.
type Capacity struct {
	MarginPercent        int      `json:"marginPercent"`
	CPUTotalCores        *float64 `json:"cpuTotalCores"`
	CPUReservedCores     *float64 `json:"cpuReservedCores"`
	CPUAvailableCores    *float64 `json:"cpuAvailableCores"`
	MemoryTotalBytes     *int64   `json:"memoryTotalBytes"`
	MemoryReservedBytes  *int64   `json:"memoryReservedBytes"`
	MemoryAvailableBytes *int64   `json:"memoryAvailableBytes"`
}

type Server struct {
	ID                int64    `json:"id"`
	Name              string   `json:"name"`
	ContainerID       *string  `json:"containerId"`
	State             string   `json:"state"`
	CPULimitCores     *float64 `json:"cpuLimitCores"`
	MemoryLimitBytes  *int64   `json:"memoryLimitBytes"`
	StorageLimitBytes *int64   `json:"storageLimitBytes"`
	CPUUsageCores     *float64 `json:"cpuUsageCores"`
	MemoryUsageBytes  *uint64  `json:"memoryUsageBytes"`
	StorageUsageBytes *int64   `json:"storageUsageBytes"`
	StorageExceeded   bool     `json:"storageExceeded"`
}

// ServerStatsDelta updates one running server's live resource usage.
type ServerStatsDelta struct {
	ServerID         int64    `json:"serverId"`
	CPUUsageCores    *float64 `json:"cpuUsageCores"`
	MemoryUsageBytes *uint64  `json:"memoryUsageBytes"`
}

// Event is the SSE payload envelope. Type is "snapshot" or "stats".
type Event struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}
