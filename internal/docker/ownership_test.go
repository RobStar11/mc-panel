package docker

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"
)

func newFakeClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	t.Setenv("DOCKER_HOST", strings.Replace(server.URL, "http://", "tcp://", 1))
	t.Setenv("DOCKER_TLS_VERIFY", "")
	t.Setenv("DOCKER_CERT_PATH", "")
	t.Setenv("DOCKER_API_VERSION", "")

	client, err := New("mc-panel-test")
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	t.Cleanup(func() {
		_ = client.Close()
	})
	return client
}

func writePing(w http.ResponseWriter) {
	w.Header().Set("Api-Version", "1.45")
	w.Header().Set("Ostype", "linux")
	w.Header().Set("Builder-Version", "2")
	w.WriteHeader(http.StatusOK)
}

func TestListOwnedContainersFiltersByOwnership(t *testing.T) {
	var filters string
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/containers/json") {
			t.Errorf("unexpected request path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		filters = r.URL.Query().Get("filters")
		if got := r.URL.Query().Get("all"); got != "1" {
			t.Errorf("all = %q, want 1", got)
		}

		items := []container.Summary{
			{
				ID: "owned-1",
				Labels: map[string]string{
					LabelManaged:  "true",
					LabelServerID: "server-1",
				},
			},
			{
				ID:     "missing-server-id",
				Labels: map[string]string{LabelManaged: "true"},
			},
			{
				ID:     "unowned",
				Labels: map[string]string{"other": "value"},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(items)
	})

	items, err := client.ListOwnedContainers(context.Background())
	if err != nil {
		t.Fatalf("ListOwnedContainers() error = %v", err)
	}
	if len(items) != 1 || items[0].ID != "owned-1" {
		t.Fatalf("ListOwnedContainers() = %+v, want only owned-1", items)
	}

	var decoded map[string]map[string]bool
	if err := json.Unmarshal([]byte(filters), &decoded); err != nil {
		t.Fatalf("decode filters %q: %v", filters, err)
	}
	if !decoded["label"][LabelManaged+"=true"] {
		t.Errorf("filters = %q, want label %s=true", filters, LabelManaged)
	}
}

func TestInspectOwnedContainer(t *testing.T) {
	tests := []struct {
		name    string
		labels  map[string]string
		wantErr error
	}{
		{
			name: "owned",
			labels: map[string]string{
				LabelManaged:  "true",
				LabelServerID: "server-1",
			},
		},
		{
			name:    "managed without server id",
			labels:  map[string]string{LabelManaged: "true"},
			wantErr: ErrNotOwned,
		},
		{
			name: "wrong managed value",
			labels: map[string]string{
				LabelManaged:  "false",
				LabelServerID: "server-1",
			},
			wantErr: ErrNotOwned,
		},
		{
			name:    "unlabeled",
			labels:  map[string]string{"other": "value"},
			wantErr: ErrNotOwned,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/_ping") {
					writePing(w)
					return
				}
				if !strings.HasSuffix(r.URL.Path, "/containers/container-1/json") {
					t.Errorf("unexpected request path %q", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(container.InspectResponse{
					ID:     "container-1",
					Config: &container.Config{Labels: tt.labels},
				})
			})

			got, err := client.InspectOwnedContainer(context.Background(), "container-1")
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("InspectOwnedContainer() error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("InspectOwnedContainer() error = %v", err)
			}
			if got.ID != "container-1" {
				t.Errorf("InspectOwnedContainer() ID = %q, want container-1", got.ID)
			}
		})
	}
}
