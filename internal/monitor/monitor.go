package monitor

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/RobStar11/mc-panel/internal/database"
	"github.com/RobStar11/mc-panel/internal/docker"
	"github.com/jmoiron/sqlx"
)

const (
	defaultReconcileInterval = 5 * time.Second
	defaultStatsInterval     = 2 * time.Second
	defaultStorageInterval   = 60 * time.Second
	defaultCallTimeout       = 5 * time.Second
	eventReconnectDelay      = time.Second
	capacityMarginPercent    = 10
)

// Docker is the Docker Engine surface the monitor needs.
type Docker interface {
	HostInfo(ctx context.Context) (docker.HostInfo, error)
	ListManagedContainers(ctx context.Context) ([]docker.ManagedContainer, error)
	ContainerStats(ctx context.Context, containerID string) (docker.ContainerStats, error)
	VolumeUsage(ctx context.Context) (map[string]int64, error)
	Events(ctx context.Context) <-chan struct{}
}

// Monitor reconciles panel inventory with Docker and publishes dashboard
// snapshots and per-server stats deltas to subscribers.
type Monitor struct {
	db     *sqlx.DB
	driver database.Driver
	docker Docker
	logger *slog.Logger

	reconcileInterval time.Duration
	statsInterval     time.Duration
	storageInterval   time.Duration
	callTimeout       time.Duration
	host              hostCollector

	mu             sync.RWMutex
	snapshot       Snapshot
	subscribers    map[chan Event]struct{}
	dockerKnown    bool
	dockerLastSeen bool
	storageAlerted map[int64]bool
	trigger        chan struct{}
}

func New(db *sqlx.DB, driver database.Driver, dockerClient Docker, logger *slog.Logger) *Monitor {
	if logger == nil {
		logger = slog.Default()
	}
	collector := hostCollector{
		procRoot: "/proc",
		statfs:   syscall.Statfs,
	}
	return &Monitor{
		db:                db,
		driver:            driver,
		docker:            dockerClient,
		logger:            logger,
		reconcileInterval: defaultReconcileInterval,
		statsInterval:     defaultStatsInterval,
		storageInterval:   defaultStorageInterval,
		callTimeout:       defaultCallTimeout,
		host:              collector,
		snapshot:          emptySnapshot(),
		subscribers:       make(map[chan Event]struct{}),
		storageAlerted:    make(map[int64]bool),
		trigger:           make(chan struct{}, 1),
	}
}

// RequestRefresh asks the monitor to reconcile outside its periodic timer.
func (m *Monitor) RequestRefresh() {
	if m == nil {
		return
	}
	select {
	case m.trigger <- struct{}{}:
	default:
	}
}

// Start performs the initial reconciliation and launches the background loops.
func (m *Monitor) Start(ctx context.Context) {
	m.refresh(ctx)
	signals := m.watchEvents(ctx)
	go m.refreshLoop(ctx, signals)
	go m.statsLoop(ctx)
	go m.storageLoop(ctx)
}

// Snapshot returns the current full dashboard state.
func (m *Monitor) Snapshot() Snapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return cloneSnapshot(m.snapshot)
}

// Subscribe registers a stream client and returns the current snapshot.
func (m *Monitor) Subscribe() (<-chan Event, Snapshot, func()) {
	events := make(chan Event, 16)
	m.mu.Lock()
	m.subscribers[events] = struct{}{}
	snapshot := cloneSnapshot(m.snapshot)
	m.mu.Unlock()
	unsubscribe := func() {
		m.mu.Lock()
		delete(m.subscribers, events)
		m.mu.Unlock()
	}
	return events, snapshot, unsubscribe
}

func (m *Monitor) refreshLoop(ctx context.Context, signals <-chan struct{}) {
	ticker := time.NewTicker(m.reconcileInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.refresh(ctx)
		case <-signals:
			m.refresh(ctx)
		case <-m.trigger:
			m.refresh(ctx)
		}
	}
}

func (m *Monitor) statsLoop(ctx context.Context) {
	ticker := time.NewTicker(m.statsInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.collectStats(ctx)
		}
	}
}

func (m *Monitor) storageLoop(ctx context.Context) {
	m.collectStorage(ctx)
	ticker := time.NewTicker(m.storageInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.collectStorage(ctx)
		}
	}
}

func (m *Monitor) collectStorage(ctx context.Context) {
	if ctx.Err() != nil || m.docker == nil {
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, m.callTimeout)
	usageByName, err := m.docker.VolumeUsage(callCtx)
	cancel()
	if err != nil {
		if ctx.Err() == nil {
			m.logger.Debug("docker volume usage failed", "error", err)
		}
		return
	}

	m.mu.Lock()
	servers := make([]Server, len(m.snapshot.Servers))
	copy(servers, m.snapshot.Servers)
	active := make(map[int64]bool, len(servers))
	newlyExceeded := make([]Server, 0)
	for i := range servers {
		server := &servers[i]
		active[server.ID] = true
		if size, ok := usageByName[docker.ServerVolumeName(server.ID)]; ok {
			value := size
			server.StorageUsageBytes = &value
		} else {
			server.StorageUsageBytes = nil
		}
		server.StorageExceeded = server.StorageLimitBytes != nil &&
			server.StorageUsageBytes != nil && *server.StorageUsageBytes > *server.StorageLimitBytes
		if server.StorageExceeded && !m.storageAlerted[server.ID] {
			m.storageAlerted[server.ID] = true
			newlyExceeded = append(newlyExceeded, *server)
		} else if !server.StorageExceeded && m.storageAlerted[server.ID] {
			delete(m.storageAlerted, server.ID)
		}
	}
	for id := range m.storageAlerted {
		if !active[id] {
			delete(m.storageAlerted, id)
		}
	}
	m.snapshot.Servers = servers
	stored := cloneSnapshot(m.snapshot)
	m.mu.Unlock()

	for _, server := range newlyExceeded {
		m.logger.Warn("server storage limit exceeded",
			"server_id", server.ID,
			"name", server.Name,
			"storage_usage_bytes", *server.StorageUsageBytes,
			"storage_limit_bytes", *server.StorageLimitBytes,
		)
	}
	m.broadcast(Event{Type: EventSnapshot, Data: stored})
}

func (m *Monitor) watchEvents(ctx context.Context) <-chan struct{} {
	out := make(chan struct{}, 1)
	if m.docker == nil {
		return out
	}
	go func() {
		for {
			events := m.docker.Events(ctx)
			for {
				select {
				case <-ctx.Done():
					return
				case _, ok := <-events:
					if !ok {
						goto reconnect
					}
					select {
					case out <- struct{}{}:
					default:
					}
				}
			}
		reconnect:
			select {
			case <-ctx.Done():
				return
			case <-time.After(eventReconnectDelay):
			}
		}
	}()
	return out
}

func (m *Monitor) refresh(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	if m.docker == nil {
		m.refreshUnavailable(ctx)
		return
	}

	dockerCtx, cancel := context.WithTimeout(ctx, m.callTimeout)
	info, err := m.docker.HostInfo(dockerCtx)
	if err == nil {
		var containers []docker.ManagedContainer
		containers, err = m.docker.ListManagedContainers(dockerCtx)
		if err == nil {
			cancel()
			m.refreshAvailable(ctx, info, containers)
			return
		}
	}
	cancel()
	if ctx.Err() != nil {
		return
	}
	m.logger.Debug("docker engine refresh failed", "error", err)
	m.refreshUnavailable(ctx)
}

func (m *Monitor) refreshAvailable(ctx context.Context, info docker.HostInfo, containers []docker.ManagedContainer) {
	for _, container := range containers {
		if err := m.ensureServer(ctx, container.ServerID, container.Name); err != nil {
			if ctx.Err() == nil {
				m.logger.Error("register managed server failed", "server_id", container.ServerID, "error", err)
			}
			return
		}
	}

	rows, err := m.listServers(ctx)
	if err != nil {
		if ctx.Err() == nil {
			m.logger.Error("list servers failed", "error", err)
		}
		return
	}

	byServerID := indexContainers(containers)
	servers := make([]Server, 0, len(rows))
	for _, row := range rows {
		server := Server{ID: row.ID, Name: row.Name, State: "missing"}
		if row.StorageLimitBytes.Valid {
			limit := row.StorageLimitBytes.Int64
			server.StorageLimitBytes = &limit
		}
		if container, ok := byServerID[row.ID]; ok {
			containerID := container.ID
			server.ContainerID = &containerID
			server.State = container.State
			if server.State == "" {
				server.State = "unknown"
			}
			if container.CPULimitCores > 0 {
				limit := container.CPULimitCores
				server.CPULimitCores = &limit
			}
			if container.MemoryLimitBytes > 0 {
				limit := container.MemoryLimitBytes
				server.MemoryLimitBytes = &limit
			}
		}
		servers = append(servers, server)
	}

	snapshot := Snapshot{
		Docker:   DockerState{Available: true},
		Host:     m.host.collect(info),
		Capacity: computeCapacity(info, servers),
		Servers:  servers,
	}

	m.mu.Lock()
	wasKnown := m.dockerKnown
	wasAvailable := m.dockerLastSeen
	mergeServerMetrics(snapshot.Servers, m.snapshot.Servers)
	m.snapshot = snapshot
	m.dockerKnown = true
	m.dockerLastSeen = true
	stored := cloneSnapshot(m.snapshot)
	m.mu.Unlock()

	if !wasKnown || !wasAvailable {
		m.logger.Info("docker engine available")
	}
	m.broadcast(Event{Type: EventSnapshot, Data: stored})
}

func (m *Monitor) refreshUnavailable(ctx context.Context) {
	rows, err := m.listServers(ctx)
	if err != nil {
		if ctx.Err() == nil {
			m.logger.Error("list servers failed", "error", err)
		}
		return
	}
	servers := make([]Server, 0, len(rows))
	for _, row := range rows {
		server := Server{ID: row.ID, Name: row.Name, State: "unknown"}
		if row.StorageLimitBytes.Valid {
			limit := row.StorageLimitBytes.Int64
			server.StorageLimitBytes = &limit
		}
		servers = append(servers, server)
	}
	snapshot := Snapshot{
		Docker:   DockerState{Available: false},
		Host:     HostMetrics{},
		Capacity: Capacity{MarginPercent: capacityMarginPercent},
		Servers:  servers,
	}

	m.mu.Lock()
	wasKnown := m.dockerKnown
	wasAvailable := m.dockerLastSeen
	m.snapshot = snapshot
	m.dockerKnown = true
	m.dockerLastSeen = false
	m.storageAlerted = make(map[int64]bool)
	stored := cloneSnapshot(m.snapshot)
	m.mu.Unlock()

	if !wasKnown || wasAvailable {
		m.logger.Warn("dashboard running without docker engine")
	}
	m.broadcast(Event{Type: EventSnapshot, Data: stored})
}

type statsTarget struct {
	serverID    int64
	containerID string
}

type statsResult struct {
	target statsTarget
	stats  docker.ContainerStats
	err    error
}

func (m *Monitor) collectStats(ctx context.Context) {
	if ctx.Err() != nil || m.docker == nil {
		return
	}

	m.mu.RLock()
	targets := make([]statsTarget, 0, len(m.snapshot.Servers))
	for _, server := range m.snapshot.Servers {
		if server.State == "running" && server.ContainerID != nil {
			targets = append(targets, statsTarget{serverID: server.ID, containerID: *server.ContainerID})
		}
	}
	m.mu.RUnlock()
	if len(targets) == 0 {
		return
	}

	results := make(chan statsResult, len(targets))
	for _, target := range targets {
		go func(target statsTarget) {
			callCtx, cancel := context.WithTimeout(ctx, m.callTimeout)
			defer cancel()
			stats, err := m.docker.ContainerStats(callCtx, target.containerID)
			results <- statsResult{target: target, stats: stats, err: err}
		}(target)
	}
	for range targets {
		m.applyStats(<-results)
	}
}

func (m *Monitor) applyStats(result statsResult) {
	delta := ServerStatsDelta{ServerID: result.target.serverID}
	m.mu.Lock()
	servers := make([]Server, len(m.snapshot.Servers))
	copy(servers, m.snapshot.Servers)
	found := false
	for i := range servers {
		server := &servers[i]
		if server.ID != result.target.serverID || server.State != "running" ||
			server.ContainerID == nil || *server.ContainerID != result.target.containerID {
			continue
		}
		found = true
		if result.err != nil {
			server.CPUUsageCores = nil
			server.MemoryUsageBytes = nil
		} else {
			cpu := result.stats.CPUUsageCores
			memory := result.stats.MemoryUsageBytes
			server.CPUUsageCores = &cpu
			server.MemoryUsageBytes = &memory
			delta.CPUUsageCores = &cpu
			delta.MemoryUsageBytes = &memory
		}
		break
	}
	if found {
		m.snapshot.Servers = servers
	}
	m.mu.Unlock()
	if !found {
		return
	}
	if result.err != nil {
		m.logger.Debug("read container stats failed", "server_id", result.target.serverID, "error", result.err)
	}
	m.broadcast(Event{Type: EventStats, Data: delta})
}

func (m *Monitor) broadcast(event Event) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for subscriber := range m.subscribers {
		select {
		case subscriber <- event:
		default:
		}
	}
}

type serverRow struct {
	ID                int64         `db:"id"`
	Name              string        `db:"name"`
	StorageLimitBytes sql.NullInt64 `db:"storage_limit_bytes"`
}

func (m *Monitor) listServers(ctx context.Context) ([]serverRow, error) {
	var rows []serverRow
	if err := m.db.SelectContext(ctx, &rows, "SELECT id, name, storage_limit_bytes FROM servers ORDER BY id"); err != nil {
		return nil, fmt.Errorf("query servers: %w", err)
	}
	return rows, nil
}

func (m *Monitor) ensureServer(ctx context.Context, id int64, name string) error {
	query := m.query("INSERT INTO servers (id, name) VALUES (?, ?) ON CONFLICT (id) DO NOTHING")
	if _, err := m.db.ExecContext(ctx, query, id, name); err != nil {
		return fmt.Errorf("insert server %d: %w", id, err)
	}
	return nil
}

func (m *Monitor) query(query string) string {
	if m.driver != database.DriverPostgres {
		return query
	}
	var builder strings.Builder
	builder.Grow(len(query) + 8)
	position := 1
	for _, char := range query {
		if char == '?' {
			builder.WriteByte('$')
			builder.WriteString(fmt.Sprintf("%d", position))
			position++
			continue
		}
		builder.WriteRune(char)
	}
	return builder.String()
}

func indexContainers(containers []docker.ManagedContainer) map[int64]docker.ManagedContainer {
	byServerID := make(map[int64]docker.ManagedContainer, len(containers))
	for _, container := range containers {
		existing, ok := byServerID[container.ServerID]
		if !ok || (existing.State != "running" && container.State == "running") {
			byServerID[container.ServerID] = container
		}
	}
	return byServerID
}

func computeCapacity(info docker.HostInfo, servers []Server) Capacity {
	capacity := Capacity{MarginPercent: capacityMarginPercent}
	if info.CPUCount > 0 {
		total := float64(info.CPUCount)
		usable := total * float64(100-capacityMarginPercent) / 100
		var reserved float64
		for _, server := range servers {
			if server.State == "running" && server.CPULimitCores != nil {
				reserved += *server.CPULimitCores
			}
		}
		available := usable - reserved
		if available < 0 {
			available = 0
		}
		capacity.CPUTotalCores = &total
		capacity.CPUReservedCores = &reserved
		capacity.CPUAvailableCores = &available
	}
	if info.MemoryTotalBytes > 0 {
		total := info.MemoryTotalBytes
		usable := total * (100 - capacityMarginPercent) / 100
		var reserved int64
		for _, server := range servers {
			if server.State == "running" && server.MemoryLimitBytes != nil {
				reserved += *server.MemoryLimitBytes
			}
		}
		available := usable - reserved
		if available < 0 {
			available = 0
		}
		capacity.MemoryTotalBytes = &total
		capacity.MemoryReservedBytes = &reserved
		capacity.MemoryAvailableBytes = &available
	}
	return capacity
}

func mergeServerMetrics(destination, previous []Server) {
	for i := range destination {
		server := &destination[i]
		for _, old := range previous {
			if old.ID != server.ID {
				continue
			}
			if server.State == "running" && server.ContainerID != nil &&
				old.State == "running" && old.ContainerID != nil &&
				*old.ContainerID == *server.ContainerID {
				if old.CPUUsageCores != nil {
					value := *old.CPUUsageCores
					server.CPUUsageCores = &value
				}
				if old.MemoryUsageBytes != nil {
					value := *old.MemoryUsageBytes
					server.MemoryUsageBytes = &value
				}
			}
			if old.StorageUsageBytes != nil {
				value := *old.StorageUsageBytes
				server.StorageUsageBytes = &value
			}
			server.StorageExceeded = server.StorageLimitBytes != nil &&
				server.StorageUsageBytes != nil && *server.StorageUsageBytes > *server.StorageLimitBytes
			break
		}
	}
}

func emptySnapshot() Snapshot {
	return Snapshot{
		Docker:   DockerState{Available: false},
		Capacity: Capacity{MarginPercent: capacityMarginPercent},
		Servers:  []Server{},
	}
}

func cloneSnapshot(snapshot Snapshot) Snapshot {
	servers := make([]Server, len(snapshot.Servers))
	copy(servers, snapshot.Servers)
	snapshot.Servers = servers
	return snapshot
}
