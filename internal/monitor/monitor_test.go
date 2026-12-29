package monitor

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/RobStar11/mc-panel/internal/database"
	"github.com/RobStar11/mc-panel/internal/docker"
	"github.com/jmoiron/sqlx"
)

type fakeDocker struct {
	mu         sync.Mutex
	info       docker.HostInfo
	infoErr    error
	containers []docker.ManagedContainer
	listErr    error
	stats      map[string]docker.ContainerStats
	statsErr   map[string]error
	statsCalls []string
	usage      map[string]int64
	usageErr   error
	usageCalls int
}

func (f *fakeDocker) VolumeUsage(context.Context) (map[string]int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.usageCalls++
	if f.usageErr != nil {
		return nil, f.usageErr
	}
	usage := make(map[string]int64, len(f.usage))
	for name, size := range f.usage {
		usage[name] = size
	}
	return usage, nil
}

func (f *fakeDocker) HostInfo(context.Context) (docker.HostInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.info, f.infoErr
}

func (f *fakeDocker) ListManagedContainers(context.Context) ([]docker.ManagedContainer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	containers := make([]docker.ManagedContainer, len(f.containers))
	copy(containers, f.containers)
	return containers, nil
}

func (f *fakeDocker) ContainerStats(_ context.Context, containerID string) (docker.ContainerStats, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statsCalls = append(f.statsCalls, containerID)
	if err := f.statsErr[containerID]; err != nil {
		return docker.ContainerStats{}, err
	}
	return f.stats[containerID], nil
}

func (f *fakeDocker) Events(context.Context) <-chan struct{} {
	return make(chan struct{})
}

func testMonitor(t *testing.T, fake Docker) (*Monitor, *sqlx.DB, string) {
	t.Helper()
	db, err := database.Open(context.Background(), database.Config{
		Driver: database.DriverSQLite,
		DSN:    filepath.Join(t.TempDir(), "panel.db"),
	})
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if _, err := database.Migrate(context.Background(), db, database.DriverSQLite, logger); err != nil {
		t.Fatalf("database.Migrate() error = %v", err)
	}

	monitor := New(db, database.DriverSQLite, fake, logger)
	procRoot := t.TempDir()
	monitor.host = hostCollector{
		procRoot: procRoot,
		statfs: func(path string, buf *syscall.Statfs_t) error {
			if path != "/var/lib/docker" {
				t.Errorf("statfs path = %q, want /var/lib/docker", path)
			}
			*buf = syscall.Statfs_t{Blocks: 100, Bsize: 1024, Bavail: 40}
			return nil
		},
	}
	return monitor, db, procRoot
}

func writeProcFile(t *testing.T, root, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
		t.Fatalf("write proc file %s: %v", name, err)
	}
}

func TestRefreshReconcilesInventoryCapacityAndHostMetrics(t *testing.T) {
	fake := &fakeDocker{
		info: docker.HostInfo{
			CPUCount:         8,
			MemoryTotalBytes: 16 << 30,
			DockerRootDir:    "/var/lib/docker",
		},
		containers: []docker.ManagedContainer{{
			ID:               "c1",
			ServerID:         5,
			Name:             "mc-panel-5",
			State:            "running",
			CPULimitCores:    2,
			MemoryLimitBytes: 4 << 30,
		}},
	}
	monitor, db, procRoot := testMonitor(t, fake)
	writeProcFile(t, procRoot, "stat", "cpu 100 0 100 800 0 0 0 0 0 0\n")
	writeProcFile(t, procRoot, "meminfo", "MemTotal: 16777216 kB\nMemAvailable: 1048576 kB\n")

	events, initial, unsubscribe := monitor.Subscribe()
	defer unsubscribe()
	if len(initial.Servers) != 0 || initial.Capacity.MarginPercent != capacityMarginPercent {
		t.Fatalf("initial snapshot = %+v", initial)
	}

	monitor.refresh(context.Background())

	var name string
	if err := db.Get(&name, "SELECT name FROM servers WHERE id = 5"); err != nil {
		t.Fatalf("query registered server: %v", err)
	}
	if name != "mc-panel-5" {
		t.Errorf("server name = %q, want mc-panel-5", name)
	}

	snapshot := monitor.Snapshot()
	if !snapshot.Docker.Available {
		t.Fatal("Docker.Available = false, want true")
	}
	if len(snapshot.Servers) != 1 {
		t.Fatalf("servers = %+v", snapshot.Servers)
	}
	server := snapshot.Servers[0]
	if server.ID != 5 || server.Name != "mc-panel-5" || server.State != "running" ||
		server.ContainerID == nil || *server.ContainerID != "c1" ||
		server.CPULimitCores == nil || *server.CPULimitCores != 2 ||
		server.MemoryLimitBytes == nil || *server.MemoryLimitBytes != 4<<30 ||
		server.CPUUsageCores != nil || server.MemoryUsageBytes != nil {
		t.Errorf("server = %+v", server)
	}

	if snapshot.Host.CPUCores == nil || *snapshot.Host.CPUCores != 8 ||
		snapshot.Host.MemoryTotalBytes == nil || *snapshot.Host.MemoryTotalBytes != 16<<30 ||
		snapshot.Host.MemoryUsedBytes == nil || *snapshot.Host.MemoryUsedBytes != 15<<30 ||
		snapshot.Host.CPUUsagePercent != nil ||
		snapshot.Host.DiskTotalBytes == nil || *snapshot.Host.DiskTotalBytes != 102400 ||
		snapshot.Host.DiskUsedBytes == nil || *snapshot.Host.DiskUsedBytes != 61440 {
		t.Errorf("host = %+v", snapshot.Host)
	}

	capacity := snapshot.Capacity
	if capacity.MarginPercent != 10 ||
		capacity.CPUTotalCores == nil || *capacity.CPUTotalCores != 8 ||
		capacity.CPUReservedCores == nil || *capacity.CPUReservedCores != 2 ||
		capacity.CPUAvailableCores == nil || *capacity.CPUAvailableCores != 5.2 ||
		capacity.MemoryTotalBytes == nil || *capacity.MemoryTotalBytes != 16<<30 ||
		capacity.MemoryReservedBytes == nil || *capacity.MemoryReservedBytes != 4<<30 ||
		capacity.MemoryAvailableBytes == nil ||
		*capacity.MemoryAvailableBytes != (16<<30)*90/100-4<<30 {
		t.Errorf("capacity = %+v", capacity)
	}

	select {
	case event := <-events:
		snapshotEvent, ok := event.Data.(Snapshot)
		if event.Type != EventSnapshot || !ok || len(snapshotEvent.Servers) != 1 {
			t.Errorf("event = %+v", event)
		}
	default:
		t.Fatal("no snapshot broadcast to subscriber")
	}

	writeProcFile(t, procRoot, "stat", "cpu 200 0 200 1000 0 0 0 0 0 0\n")
	monitor.refresh(context.Background())
	snapshot = monitor.Snapshot()
	if snapshot.Host.CPUUsagePercent == nil || *snapshot.Host.CPUUsagePercent != 50 {
		t.Errorf("CPUUsagePercent = %v, want 50", snapshot.Host.CPUUsagePercent)
	}
}

func TestRefreshMarksMissingAndUnlimitedServers(t *testing.T) {
	fake := &fakeDocker{
		info: docker.HostInfo{CPUCount: 4, MemoryTotalBytes: 8 << 30, DockerRootDir: "/var/lib/docker"},
		containers: []docker.ManagedContainer{
			{ID: "c2-old", ServerID: 2, Name: "mc-panel-2-old", State: "exited"},
			{ID: "c2", ServerID: 2, Name: "mc-panel-2", State: "running"},
			{ID: "c3", ServerID: 3, Name: "mc-panel-3", State: "exited", CPULimitCores: 4, MemoryLimitBytes: 8 << 30},
		},
	}
	monitor, db, _ := testMonitor(t, fake)
	monitor.host.statfs = func(string, *syscall.Statfs_t) error { return errors.New("no disk stats") }
	if _, err := db.Exec("INSERT INTO servers (id, name) VALUES (1, 'survival')"); err != nil {
		t.Fatalf("insert server: %v", err)
	}

	monitor.refresh(context.Background())
	snapshot := monitor.Snapshot()
	if len(snapshot.Servers) != 3 {
		t.Fatalf("servers = %+v", snapshot.Servers)
	}
	missing, unlimited, exited := snapshot.Servers[0], snapshot.Servers[1], snapshot.Servers[2]
	if missing.ID != 1 || missing.Name != "survival" || missing.State != "missing" ||
		missing.ContainerID != nil || missing.CPULimitCores != nil || missing.MemoryLimitBytes != nil {
		t.Errorf("missing server = %+v", missing)
	}
	if unlimited.ID != 2 || unlimited.State != "running" || unlimited.ContainerID == nil ||
		*unlimited.ContainerID != "c2" || unlimited.CPULimitCores != nil || unlimited.MemoryLimitBytes != nil {
		t.Errorf("unlimited server = %+v", unlimited)
	}
	if exited.ID != 3 || exited.State != "exited" ||
		exited.CPULimitCores == nil || *exited.CPULimitCores != 4 ||
		exited.MemoryLimitBytes == nil || *exited.MemoryLimitBytes != 8<<30 {
		t.Errorf("exited server = %+v", exited)
	}
	capacity := snapshot.Capacity
	if capacity.CPUReservedCores == nil || *capacity.CPUReservedCores != 0 ||
		capacity.CPUAvailableCores == nil || *capacity.CPUAvailableCores != 3.6 ||
		capacity.MemoryReservedBytes == nil || *capacity.MemoryReservedBytes != 0 ||
		capacity.MemoryAvailableBytes == nil || *capacity.MemoryAvailableBytes != (8<<30)*90/100 {
		t.Errorf("capacity = %+v", capacity)
	}
	if snapshot.Host.MemoryUsedBytes != nil || snapshot.Host.CPUUsagePercent != nil ||
		snapshot.Host.DiskTotalBytes != nil || snapshot.Host.CPUCores == nil || *snapshot.Host.CPUCores != 4 {
		t.Errorf("host = %+v", snapshot.Host)
	}
}

func TestRefreshDockerUnavailableAndRecovery(t *testing.T) {
	fake := &fakeDocker{
		infoErr: errors.New("daemon unreachable"),
	}
	monitor, db, _ := testMonitor(t, fake)
	if _, err := db.Exec("INSERT INTO servers (id, name) VALUES (1, 'survival')"); err != nil {
		t.Fatalf("insert server: %v", err)
	}

	monitor.refresh(context.Background())
	snapshot := monitor.Snapshot()
	if snapshot.Docker.Available {
		t.Fatal("Docker.Available = true, want false")
	}
	if len(snapshot.Servers) != 1 || snapshot.Servers[0].State != "unknown" ||
		snapshot.Servers[0].Name != "survival" {
		t.Errorf("servers = %+v", snapshot.Servers)
	}
	if snapshot.Host.CPUCores != nil || snapshot.Host.MemoryTotalBytes != nil ||
		snapshot.Capacity.CPUTotalCores != nil || snapshot.Capacity.MemoryTotalBytes != nil ||
		snapshot.Capacity.MarginPercent != 10 {
		t.Errorf("unavailable snapshot = %+v", snapshot)
	}

	fake.mu.Lock()
	fake.infoErr = nil
	fake.info = docker.HostInfo{CPUCount: 2, MemoryTotalBytes: 4 << 30, DockerRootDir: "/var/lib/docker"}
	fake.containers = []docker.ManagedContainer{{
		ID: "c1", ServerID: 1, Name: "mc-panel-1", State: "running", CPULimitCores: 1, MemoryLimitBytes: 1 << 30,
	}}
	fake.mu.Unlock()

	monitor.refresh(context.Background())
	snapshot = monitor.Snapshot()
	if !snapshot.Docker.Available || len(snapshot.Servers) != 1 ||
		snapshot.Servers[0].State != "running" ||
		snapshot.Servers[0].CPULimitCores == nil || *snapshot.Servers[0].CPULimitCores != 1 {
		t.Errorf("recovered snapshot = %+v", snapshot)
	}
}

func TestRefreshWithoutDockerClient(t *testing.T) {
	monitor, _, _ := testMonitor(t, nil)
	monitor.refresh(context.Background())
	snapshot := monitor.Snapshot()
	if snapshot.Docker.Available || snapshot.Capacity.MarginPercent != 10 {
		t.Errorf("snapshot = %+v", snapshot)
	}
}

func TestCollectStatsUpdatesRunningServersAndBroadcastsDeltas(t *testing.T) {
	fake := &fakeDocker{
		info: docker.HostInfo{CPUCount: 4, MemoryTotalBytes: 8 << 30, DockerRootDir: "/var/lib/docker"},
		containers: []docker.ManagedContainer{
			{ID: "c1", ServerID: 1, Name: "mc-panel-1", State: "running", CPULimitCores: 2, MemoryLimitBytes: 2 << 30},
			{ID: "c2", ServerID: 2, Name: "mc-panel-2", State: "exited", CPULimitCores: 2, MemoryLimitBytes: 2 << 30},
		},
		stats: map[string]docker.ContainerStats{
			"c1": {CPUUsageCores: 0.5, MemoryUsageBytes: 512},
		},
		statsErr: map[string]error{},
	}
	monitor, _, _ := testMonitor(t, fake)
	monitor.refresh(context.Background())

	events, _, unsubscribe := monitor.Subscribe()
	defer unsubscribe()
	monitor.collectStats(context.Background())

	fake.mu.Lock()
	calls := append([]string(nil), fake.statsCalls...)
	fake.mu.Unlock()
	if len(calls) != 1 || calls[0] != "c1" {
		t.Fatalf("statsCalls = %v, want [c1]", calls)
	}

	snapshot := monitor.Snapshot()
	running, stopped := snapshot.Servers[0], snapshot.Servers[1]
	if running.CPUUsageCores == nil || *running.CPUUsageCores != 0.5 ||
		running.MemoryUsageBytes == nil || *running.MemoryUsageBytes != 512 {
		t.Errorf("running server = %+v", running)
	}
	if stopped.CPUUsageCores != nil || stopped.MemoryUsageBytes != nil {
		t.Errorf("stopped server = %+v", stopped)
	}

	select {
	case event := <-events:
		delta, ok := event.Data.(ServerStatsDelta)
		if event.Type != EventStats || !ok || delta.ServerID != 1 ||
			delta.CPUUsageCores == nil || *delta.CPUUsageCores != 0.5 ||
			delta.MemoryUsageBytes == nil || *delta.MemoryUsageBytes != 512 {
			t.Errorf("event = %+v", event)
		}
	default:
		t.Fatal("no stats delta broadcast")
	}

	fake.mu.Lock()
	fake.statsErr["c1"] = errors.New("stats failed")
	fake.mu.Unlock()
	monitor.collectStats(context.Background())
	snapshot = monitor.Snapshot()
	if snapshot.Servers[0].CPUUsageCores != nil || snapshot.Servers[0].MemoryUsageBytes != nil {
		t.Errorf("server after stats error = %+v", snapshot.Servers[0])
	}
	select {
	case event := <-events:
		delta, ok := event.Data.(ServerStatsDelta)
		if event.Type != EventStats || !ok || delta.ServerID != 1 ||
			delta.CPUUsageCores != nil || delta.MemoryUsageBytes != nil {
			t.Errorf("error delta = %+v", event)
		}
	default:
		t.Fatal("no stats error delta broadcast")
	}
}

func TestCollectStorageReportsUsageAlertsOnceAndClears(t *testing.T) {
	fake := &fakeDocker{
		info: docker.HostInfo{CPUCount: 4, MemoryTotalBytes: 8 << 30, DockerRootDir: "/var/lib/docker"},
		usage: map[string]int64{
			"mc-panel-data-1": 150,
			"mc-panel-data-3": 12,
		},
	}
	monitor, db, _ := testMonitor(t, fake)
	monitor.host.statfs = func(string, *syscall.Statfs_t) error { return errors.New("no disk stats") }
	var logs bytes.Buffer
	monitor.logger = slog.New(slog.NewTextHandler(&logs, nil))
	if _, err := db.Exec(`INSERT INTO servers (id, name, storage_limit_bytes) VALUES
		(1, 'survival', 100), (2, 'creative', 100), (3, 'unlimited', NULL)`); err != nil {
		t.Fatalf("insert servers: %v", err)
	}
	monitor.refresh(context.Background())

	events, _, unsubscribe := monitor.Subscribe()
	defer unsubscribe()
	monitor.collectStorage(context.Background())

	snapshot := monitor.Snapshot()
	survival, creative, unlimited := snapshot.Servers[0], snapshot.Servers[1], snapshot.Servers[2]
	if survival.StorageUsageBytes == nil || *survival.StorageUsageBytes != 150 ||
		survival.StorageLimitBytes == nil || *survival.StorageLimitBytes != 100 ||
		!survival.StorageExceeded {
		t.Errorf("survival = %+v", survival)
	}
	if creative.StorageUsageBytes != nil || creative.StorageExceeded ||
		creative.StorageLimitBytes == nil || *creative.StorageLimitBytes != 100 {
		t.Errorf("creative = %+v", creative)
	}
	if unlimited.StorageUsageBytes == nil || *unlimited.StorageUsageBytes != 12 ||
		unlimited.StorageLimitBytes != nil || unlimited.StorageExceeded {
		t.Errorf("unlimited = %+v", unlimited)
	}
	if lines := strings.Count(logs.String(), "server storage limit exceeded"); lines != 1 {
		t.Errorf("storage warning lines = %d, want 1; logs = %s", lines, logs.String())
	}
	select {
	case event := <-events:
		stored, ok := event.Data.(Snapshot)
		if event.Type != EventSnapshot || !ok || len(stored.Servers) != 3 {
			t.Errorf("event = %+v", event)
		}
	default:
		t.Fatal("no snapshot broadcast after storage collection")
	}

	monitor.collectStorage(context.Background())
	if lines := strings.Count(logs.String(), "server storage limit exceeded"); lines != 1 {
		t.Errorf("repeated storage warning lines = %d, want 1", lines)
	}

	fake.mu.Lock()
	fake.usage["mc-panel-data-1"] = 100
	fake.mu.Unlock()
	monitor.collectStorage(context.Background())
	snapshot = monitor.Snapshot()
	if snapshot.Servers[0].StorageUsageBytes == nil || *snapshot.Servers[0].StorageUsageBytes != 100 ||
		snapshot.Servers[0].StorageExceeded {
		t.Errorf("survival after shrinking = %+v", snapshot.Servers[0])
	}
	if snapshot.Servers[1].StorageUsageBytes != nil {
		t.Errorf("creative should stay unavailable: %+v", snapshot.Servers[1])
	}

	fake.mu.Lock()
	fake.usage["mc-panel-data-1"] = 101
	fake.mu.Unlock()
	monitor.collectStorage(context.Background())
	if lines := strings.Count(logs.String(), "server storage limit exceeded"); lines != 2 {
		t.Errorf("re-crossed storage warning lines = %d, want 2", lines)
	}

	// A failed Docker query keeps the last known usage instead of clearing it.
	fake.mu.Lock()
	fake.usageErr = errors.New("daemon unreachable")
	fake.mu.Unlock()
	monitor.collectStorage(context.Background())
	snapshot = monitor.Snapshot()
	if snapshot.Servers[0].StorageUsageBytes == nil || *snapshot.Servers[0].StorageUsageBytes != 101 {
		t.Errorf("survival after query failure = %+v", snapshot.Servers[0])
	}
}
