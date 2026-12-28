package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RobStar11/mc-panel/internal/database"
	"github.com/RobStar11/mc-panel/internal/monitor"
	"github.com/jmoiron/sqlx"
)

type fakeDashboard struct {
	mu            sync.Mutex
	snapshot      monitor.Snapshot
	events        chan monitor.Event
	unsubscribeCh chan struct{}
}

func (f *fakeDashboard) Snapshot() monitor.Snapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snapshot
}

func (f *fakeDashboard) Subscribe() (<-chan monitor.Event, monitor.Snapshot, func()) {
	snapshot := f.Snapshot()
	unsubscribe := func() {
		select {
		case f.unsubscribeCh <- struct{}{}:
		default:
		}
	}
	return f.events, snapshot, unsubscribe
}

func newDashboardRouter(t *testing.T, dashboard Dashboard, shutdown <-chan struct{}) (http.Handler, *sqlx.DB) {
	t.Helper()
	db := testDB(t)
	handler := NewRouter(Deps{
		DB:        db,
		DBDriver:  database.DriverSQLite,
		Docker:    fakePinger{},
		Dashboard: dashboard,
		Frontend:  testFrontend(),
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Shutdown:  shutdown,
	})
	return handler, db
}

func setupAdminSession(t *testing.T, handler http.Handler) []*http.Cookie {
	t.Helper()
	rec := authRequest(t, handler, http.MethodPost, "/api/v1/auth/setup",
		credentialsBody(t, "admin", testAdminPassword), nil, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup status = %d: %s", rec.Code, rec.Body.String())
	}
	return []*http.Cookie{findCookie(t, rec, sessionCookieName)}
}

func testSnapshot() monitor.Snapshot {
	cpuCores := 8
	cpuUsage := 25.5
	memoryTotal := int64(16 << 30)
	memoryUsed := int64(4 << 30)
	diskTotal := int64(100 << 30)
	diskUsed := int64(20 << 30)
	cpuTotal := 8.0
	cpuReserved := 2.0
	cpuAvailable := 5.2
	memoryReserved := int64(4 << 30)
	memoryAvailable := memoryTotal*90/100 - memoryReserved
	containerID := "c1"
	cpuLimit := 2.0
	memoryLimit := int64(4 << 30)
	cpuServerUsage := 0.5
	memoryServerUsage := uint64(1 << 30)
	return monitor.Snapshot{
		Docker: monitor.DockerState{Available: true},
		Host: monitor.HostMetrics{
			CPUCores:         &cpuCores,
			CPUUsagePercent:  &cpuUsage,
			MemoryTotalBytes: &memoryTotal,
			MemoryUsedBytes:  &memoryUsed,
			DiskTotalBytes:   &diskTotal,
			DiskUsedBytes:    &diskUsed,
		},
		Capacity: monitor.Capacity{
			MarginPercent:        10,
			CPUTotalCores:        &cpuTotal,
			CPUReservedCores:     &cpuReserved,
			CPUAvailableCores:    &cpuAvailable,
			MemoryTotalBytes:     &memoryTotal,
			MemoryReservedBytes:  &memoryReserved,
			MemoryAvailableBytes: &memoryAvailable,
		},
		Servers: []monitor.Server{{
			ID:               1,
			Name:             "mc-panel-1",
			ContainerID:      &containerID,
			State:            "running",
			CPULimitCores:    &cpuLimit,
			MemoryLimitBytes: &memoryLimit,
			CPUUsageCores:    &cpuServerUsage,
			MemoryUsageBytes: &memoryServerUsage,
		}},
	}
}

func TestDashboardEndpointsRequireAuth(t *testing.T) {
	dashboard := &fakeDashboard{
		events:        make(chan monitor.Event),
		unsubscribeCh: make(chan struct{}, 1),
	}
	handler, _ := newDashboardRouter(t, dashboard, nil)

	for _, target := range []string{"/api/v1/dashboard", "/api/v1/dashboard/stream"} {
		rec := authRequest(t, handler, http.MethodGet, target, "", nil, "")
		if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "unauthenticated" {
			t.Errorf("%s status = %d %q, want 401 unauthenticated", target, rec.Code, rec.Body.String())
		}
	}
}

func TestDashboardSnapshotReturnsCurrentState(t *testing.T) {
	want := testSnapshot()
	dashboard := &fakeDashboard{
		snapshot:      want,
		events:        make(chan monitor.Event),
		unsubscribeCh: make(chan struct{}, 1),
	}
	handler, _ := newDashboardRouter(t, dashboard, nil)
	cookies := setupAdminSession(t, handler)

	rec := authRequest(t, handler, http.MethodGet, "/api/v1/dashboard", "", cookies, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	var got monitor.Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("snapshot = %+v, want %+v", got, want)
	}
}

func TestDashboardStreamSendsSnapshotAndStatsDeltas(t *testing.T) {
	want := testSnapshot()
	dashboard := &fakeDashboard{
		snapshot:      want,
		events:        make(chan monitor.Event, 4),
		unsubscribeCh: make(chan struct{}, 1),
	}
	shutdown := make(chan struct{})
	handler, _ := newDashboardRouter(t, dashboard, shutdown)
	cookies := setupAdminSession(t, handler)

	server := httptest.NewServer(handler)
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/v1/dashboard/stream", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("stream request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if contentType := resp.Header.Get("Content-Type"); !strings.HasPrefix(contentType, "text/event-stream") {
		t.Errorf("Content-Type = %q, want text/event-stream", contentType)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", cc)
	}

	reader := bufio.NewReader(resp.Body)
	var snapshotEnvelope struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(readSSEData(t, reader), &snapshotEnvelope); err != nil {
		t.Fatalf("decode snapshot envelope: %v", err)
	}
	if snapshotEnvelope.Type != monitor.EventSnapshot {
		t.Errorf("first event type = %q, want snapshot", snapshotEnvelope.Type)
	}
	var gotSnapshot monitor.Snapshot
	if err := json.Unmarshal(snapshotEnvelope.Data, &gotSnapshot); err != nil {
		t.Fatalf("decode snapshot event: %v", err)
	}
	if !reflect.DeepEqual(gotSnapshot, want) {
		t.Errorf("snapshot event = %+v, want %+v", gotSnapshot, want)
	}

	cpuUsage := 0.75
	memoryUsage := uint64(2 << 30)
	dashboard.events <- monitor.Event{
		Type: monitor.EventStats,
		Data: monitor.ServerStatsDelta{
			ServerID:         1,
			CPUUsageCores:    &cpuUsage,
			MemoryUsageBytes: &memoryUsage,
		},
	}
	var statsEnvelope struct {
		Type string                   `json:"type"`
		Data monitor.ServerStatsDelta `json:"data"`
	}
	if err := json.Unmarshal(readSSEData(t, reader), &statsEnvelope); err != nil {
		t.Fatalf("decode stats envelope: %v", err)
	}
	if statsEnvelope.Type != monitor.EventStats || statsEnvelope.Data.ServerID != 1 ||
		statsEnvelope.Data.CPUUsageCores == nil || *statsEnvelope.Data.CPUUsageCores != 0.75 ||
		statsEnvelope.Data.MemoryUsageBytes == nil || *statsEnvelope.Data.MemoryUsageBytes != memoryUsage {
		t.Errorf("stats event = %+v", statsEnvelope)
	}

	close(shutdown)
	select {
	case <-dashboard.unsubscribeCh:
	case <-time.After(2 * time.Second):
		t.Fatal("stream handler did not unsubscribe after shutdown")
	}
}

func readSSEData(t *testing.T, reader *bufio.Reader) []byte {
	t.Helper()
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read SSE stream: %v", err)
		}
		line = strings.TrimRight(line, "\r\n")
		if strings.HasPrefix(line, "data: ") {
			return []byte(strings.TrimPrefix(line, "data: "))
		}
	}
}
