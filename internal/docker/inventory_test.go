package docker

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
)

func TestHostInfo(t *testing.T) {
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/info") {
			t.Errorf("unexpected request path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"NCPU":8,"MemTotal":17179869184,"DockerRootDir":"/var/lib/docker"}`))
	})

	info, err := client.HostInfo(context.Background())
	if err != nil {
		t.Fatalf("HostInfo() error = %v", err)
	}
	if info.CPUCount != 8 || info.MemoryTotalBytes != 17179869184 || info.DockerRootDir != "/var/lib/docker" {
		t.Errorf("HostInfo() = %+v", info)
	}
}

func TestListManagedContainers(t *testing.T) {
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			items := []container.Summary{
				{
					ID:     "container-1",
					Names:  []string{"/fallback-name"},
					State:  container.StateExited,
					Labels: map[string]string{LabelManaged: "true", LabelServerID: "7"},
				},
				{
					ID:     "bad-label",
					Labels: map[string]string{LabelManaged: "true", LabelServerID: "not-a-number"},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(items)
		case strings.HasSuffix(r.URL.Path, "/containers/container-1/json"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(container.InspectResponse{
				ID:     "container-1",
				Name:   "/mc-panel-7",
				State:  &container.State{Status: container.StateRunning},
				Config: &container.Config{Labels: map[string]string{LabelManaged: "true", LabelServerID: "7"}},
				HostConfig: &container.HostConfig{
					Resources: container.Resources{
						NanoCPUs: 2_000_000_000,
						Memory:   4 << 30,
					},
				},
			})
		default:
			t.Errorf("unexpected request path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	containers, err := client.ListManagedContainers(context.Background())
	if err != nil {
		t.Fatalf("ListManagedContainers() error = %v", err)
	}
	if len(containers) != 1 {
		t.Fatalf("ListManagedContainers() len = %d, want 1: %+v", len(containers), containers)
	}
	got := containers[0]
	if got.ID != "container-1" || got.ServerID != 7 || got.Name != "mc-panel-7" ||
		got.State != "running" || got.CPULimitCores != 2 || got.MemoryLimitBytes != 4<<30 {
		t.Errorf("ListManagedContainers()[0] = %+v", got)
	}
}

func TestContainerStats(t *testing.T) {
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/containers/container-1/stats") {
			t.Errorf("unexpected request path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if got := r.URL.Query().Get("stream"); got != "false" {
			t.Errorf("stream = %q, want false", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"cpu_stats": {
				"cpu_usage": {"total_usage": 3000000000},
				"system_cpu_usage": 20000000000,
				"online_cpus": 4
			},
			"precpu_stats": {
				"cpu_usage": {"total_usage": 2000000000},
				"system_cpu_usage": 16000000000
			},
			"memory_stats": {
				"usage": 1000,
				"stats": {"inactive_file": 200}
			}
		}`))
	})

	stats, err := client.ContainerStats(context.Background(), "container-1")
	if err != nil {
		t.Fatalf("ContainerStats() error = %v", err)
	}
	if stats.CPUUsageCores != 1 {
		t.Errorf("CPUUsageCores = %v, want 1", stats.CPUUsageCores)
	}
	if stats.MemoryUsageBytes != 800 {
		t.Errorf("MemoryUsageBytes = %d, want 800", stats.MemoryUsageBytes)
	}
}

func TestEventsSignalsManagedContainerChanges(t *testing.T) {
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/events") {
			t.Errorf("unexpected request path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var filters map[string]map[string]bool
		if err := json.Unmarshal([]byte(r.URL.Query().Get("filters")), &filters); err != nil {
			t.Errorf("decode filters: %v", err)
		}
		if !filters["type"]["container"] || !filters["label"][LabelManaged+"=true"] {
			t.Errorf("filters = %+v", filters)
		}
		w.Header().Set("Content-Type", "application/json")
		flusher := w.(http.Flusher)
		_, _ = w.Write([]byte(`{"Type":"container","Action":"start","Actor":{"ID":"container-1","Attributes":{"mc-panel.managed":"true","mc-panel.server-id":"1"}}}` + "\n"))
		flusher.Flush()
		<-r.Context().Done()
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := client.Events(ctx)

	select {
	case _, ok := <-events:
		if !ok {
			t.Fatal("Events channel closed before an event arrived")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Docker event")
	}
}
