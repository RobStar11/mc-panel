package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"
)

func apiPath(path string) string {
	if rest, ok := strings.CutPrefix(path, "/v"); ok {
		if slash := strings.IndexByte(rest, '/'); slash >= 0 {
			return rest[slash:]
		}
	}
	return path
}

func testLifecycleSpec() ServerContainerSpec {
	cpu := 1.5
	memory := int64(4 << 30)
	return ServerContainerSpec{
		ServerID:         7,
		Type:             "PAPER",
		Version:          "LATEST",
		CPULimitCores:    &cpu,
		MemoryLimitBytes: &memory,
		Ports: []PortMapping{
			{ContainerPort: 25565, Protocol: "tcp", HostPort: 25570},
			{ContainerPort: 25575, Protocol: "tcp", HostPort: 25571},
		},
		Env: map[string]string{"MAX_PLAYERS": "20", "DIFFICULTY": "hard"},
	}
}

func TestContainerConfigHashCoversContainerInputsOnly(t *testing.T) {
	base := testLifecycleSpec()
	hash := ContainerConfigHash(base)
	if hash == "" || len(hash) != 64 {
		t.Fatalf("hash = %q, want 64 hex chars", hash)
	}

	reordered := testLifecycleSpec()
	reordered.Ports = []PortMapping{base.Ports[1], base.Ports[0]}
	if ContainerConfigHash(reordered) != hash {
		t.Error("hash changed when ports were reordered")
	}

	cases := map[string]func(*ServerContainerSpec){
		"type":    func(spec *ServerContainerSpec) { spec.Type = "FABRIC" },
		"version": func(spec *ServerContainerSpec) { spec.Version = "1.21.4" },
		"env": func(spec *ServerContainerSpec) {
			spec.Env = map[string]string{"MAX_PLAYERS": "30", "DIFFICULTY": "hard"}
		},
		"added env": func(spec *ServerContainerSpec) { spec.Env["MOTD"] = "hello" },
		"ports": func(spec *ServerContainerSpec) {
			ports := append([]PortMapping(nil), spec.Ports...)
			ports[0].HostPort = 25580
			spec.Ports = ports
		},
		"cpu": func(spec *ServerContainerSpec) {
			cpu := 2.0
			spec.CPULimitCores = &cpu
		},
		"memory": func(spec *ServerContainerSpec) {
			memory := int64(8 << 30)
			spec.MemoryLimitBytes = &memory
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			changed := testLifecycleSpec()
			mutate(&changed)
			if ContainerConfigHash(changed) == hash {
				t.Errorf("hash did not change for %s", name)
			}
		})
	}
}

func TestCreateServerContainerBuildsManagedSpec(t *testing.T) {
	spec := testLifecycleSpec()
	var created container.CreateRequest
	var queryName string
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		if r.Method != http.MethodPost || apiPath(r.URL.Path) != "/containers/create" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		queryName = r.URL.Query().Get("name")
		if err := json.NewDecoder(r.Body).Decode(&created); err != nil {
			t.Errorf("decode create request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"Id":"container-123","Warnings":[]}`))
	})

	id, err := client.CreateServerContainer(context.Background(), spec)
	if err != nil {
		t.Fatalf("CreateServerContainer() error = %v", err)
	}
	if id != "container-123" || queryName != "mc-panel-7" {
		t.Fatalf("id = %q, name query = %q", id, queryName)
	}
	if created.Config == nil || created.HostConfig == nil || created.NetworkingConfig == nil {
		t.Fatalf("created request is missing sections: %+v", created)
	}

	wantEnv := []string{
		"EULA=TRUE",
		"TYPE=PAPER",
		"VERSION=LATEST",
		"MEMORY=3276M",
		"SERVER_PORT=25565",
		"CREATE_CONSOLE_IN_PIPE=true",
		"DIFFICULTY=hard",
		"MAX_PLAYERS=20",
	}
	if !slices.Equal(created.Config.Env, wantEnv) {
		t.Errorf("Env = %v, want %v", created.Config.Env, wantEnv)
	}
	if created.Config.Image != MinecraftImage {
		t.Errorf("Image = %q, want %q", created.Config.Image, MinecraftImage)
	}
	wantLabels := map[string]string{
		LabelManaged:    "true",
		LabelServerID:   "7",
		LabelConfigHash: ContainerConfigHash(spec),
	}
	for key, want := range wantLabels {
		if got := created.Config.Labels[key]; got != want {
			t.Errorf("label %s = %q, want %q", key, got, want)
		}
	}
	if created.Config.StopTimeout == nil || *created.Config.StopTimeout != StopTimeoutSeconds {
		t.Errorf("StopTimeout = %v, want %d", created.Config.StopTimeout, StopTimeoutSeconds)
	}

	primaryPort := network.MustParsePort("25575/tcp")
	if _, ok := created.Config.ExposedPorts[primaryPort]; !ok {
		t.Errorf("ExposedPorts = %v, missing secondary port", created.Config.ExposedPorts)
	}
	bindings := created.HostConfig.PortBindings[primaryPort]
	if len(bindings) != 1 || bindings[0].HostPort != "25571" {
		t.Errorf("25575/tcp bindings = %+v", bindings)
	}
	gamePort := network.MustParsePort("25565/tcp")
	bindings = created.HostConfig.PortBindings[gamePort]
	if len(bindings) != 1 || bindings[0].HostPort != "25570" {
		t.Errorf("25565/tcp bindings = %+v", bindings)
	}
	if created.HostConfig.NetworkMode != container.NetworkMode(MinecraftNetwork) {
		t.Errorf("NetworkMode = %q", created.HostConfig.NetworkMode)
	}
	if !slices.Equal(created.HostConfig.Binds, []string{"mc-panel-data-7:/data"}) {
		t.Errorf("Binds = %v", created.HostConfig.Binds)
	}
	if created.HostConfig.NanoCPUs != 1_500_000_000 ||
		created.HostConfig.Memory != 4<<30 || created.HostConfig.MemorySwap != 4<<30 {
		t.Errorf("resources = %+v", created.HostConfig.Resources)
	}
	if _, ok := created.NetworkingConfig.EndpointsConfig[MinecraftNetwork]; !ok {
		t.Errorf("endpoints = %+v", created.NetworkingConfig.EndpointsConfig)
	}
}

func TestEnsureImagePullsWhenMissing(t *testing.T) {
	var mu sync.Mutex
	var requests []string
	imagePresent := false
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		mu.Lock()
		requests = append(requests, r.Method+" "+apiPath(r.URL.Path))
		present := imagePresent
		mu.Unlock()
		switch {
		case r.Method == http.MethodGet && apiPath(r.URL.Path) == "/images/"+MinecraftImage+"/json":
			if !present {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"message":"No such image"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"Id":"sha256:abc"}`))
		case r.Method == http.MethodPost && apiPath(r.URL.Path) == "/images/create":
			if got := r.URL.Query().Get("fromImage"); got != "docker.io/itzg/minecraft-server" {
				t.Errorf("fromImage = %q", got)
			}
			if got := r.URL.Query().Get("tag"); got != "latest" {
				t.Errorf("tag = %q", got)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("{\"status\":\"Done\"}\n"))
			mu.Lock()
			imagePresent = true
			mu.Unlock()
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	if err := client.EnsureImage(context.Background(), MinecraftImage); err != nil {
		t.Fatalf("EnsureImage() error = %v", err)
	}
	if err := client.EnsureImage(context.Background(), MinecraftImage); err != nil {
		t.Fatalf("EnsureImage() second error = %v", err)
	}

	mu.Lock()
	got := append([]string(nil), requests...)
	mu.Unlock()
	want := []string{
		"GET /images/" + MinecraftImage + "/json",
		"POST /images/create",
		"GET /images/" + MinecraftImage + "/json",
	}
	if !slices.Equal(got, want) {
		t.Errorf("requests = %v, want %v", got, want)
	}
}

func TestEnsureNetworkAndVolume(t *testing.T) {
	var mu sync.Mutex
	networkExists := false
	networkCreates := 0
	volumeExists := false
	volumeCreates := 0
	volumeLabels := map[string]string{}
	volumeRemoved := false
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		path := apiPath(r.URL.Path)
		switch {
		case r.Method == http.MethodGet && path == "/networks/"+MinecraftNetwork:
			if !networkExists {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"message":"network not found"}`))
				return
			}
			_, _ = w.Write([]byte(`{"Name":"mc-panel","Driver":"bridge"}`))
		case r.Method == http.MethodPost && path == "/networks/create":
			var body struct {
				Name   string
				Driver string
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Name != MinecraftNetwork || body.Driver != "bridge" {
				t.Errorf("network create = %+v", body)
			}
			networkCreates++
			networkExists = true
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"net-1"}`))
		case r.Method == http.MethodGet && path == "/volumes/mc-panel-data-3":
			if !volumeExists {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"message":"volume not found"}`))
				return
			}
			_, _ = w.Write([]byte(`{"Name":"mc-panel-data-3","Driver":"local","Labels":{"mc-panel.managed":"true","mc-panel.server-id":"3"}}`))
		case r.Method == http.MethodPost && path == "/volumes/create":
			var body volume.CreateRequest
			_ = json.NewDecoder(r.Body).Decode(&body)
			volumeCreates++
			volumeExists = true
			volumeLabels = body.Labels
			_, _ = w.Write([]byte(`{"Name":"mc-panel-data-3","Driver":"local"}`))
		case r.Method == http.MethodGet && path == "/volumes/mc-panel-data-8":
			// Unowned volume must not be removed.
			_, _ = w.Write([]byte(`{"Name":"mc-panel-data-8","Driver":"local","Labels":{"mc-panel.managed":"false","mc-panel.server-id":"8"}}`))
		case r.Method == http.MethodDelete && path == "/volumes/mc-panel-data-3":
			volumeRemoved = true
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	ctx := context.Background()
	if err := client.EnsureNetwork(ctx, MinecraftNetwork); err != nil {
		t.Fatalf("EnsureNetwork() error = %v", err)
	}
	if err := client.EnsureNetwork(ctx, MinecraftNetwork); err != nil {
		t.Fatalf("EnsureNetwork() second error = %v", err)
	}
	created, err := client.EnsureVolume(ctx, 3)
	if err != nil || !created {
		t.Fatalf("EnsureVolume() = %v, %v; want true, nil", created, err)
	}
	created, err = client.EnsureVolume(ctx, 3)
	if err != nil || created {
		t.Fatalf("EnsureVolume() second = %v, %v; want false, nil", created, err)
	}
	if err := client.RemoveServerVolume(ctx, 8); !errors.Is(err, ErrNotOwned) {
		t.Errorf("RemoveServerVolume(unowned) error = %v, want ErrNotOwned", err)
	}
	if err := client.RemoveServerVolume(ctx, 3); err != nil {
		t.Fatalf("RemoveServerVolume() error = %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if networkCreates != 1 || volumeCreates != 1 {
		t.Errorf("creates = network %d volume %d, want 1 each", networkCreates, volumeCreates)
	}
	if volumeLabels[LabelManaged] != "true" || volumeLabels[LabelServerID] != "3" {
		t.Errorf("volume labels = %v", volumeLabels)
	}
	if !volumeRemoved {
		t.Error("owned volume was not removed")
	}
}

func TestInspectServerContainerChecksOwnershipAndLimits(t *testing.T) {
	var serverID string
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		path := apiPath(r.URL.Path)
		if path == "/containers/missing/json" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"No such container"}`))
			return
		}
		if path != "/containers/mc-panel-7/json" {
			t.Errorf("unexpected path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		inspect := container.InspectResponse{
			ID: "container-7",
			Config: &container.Config{Labels: map[string]string{
				LabelManaged:    "true",
				LabelServerID:   serverID,
				LabelConfigHash: "hash-7",
			}},
			State: &container.State{Status: container.StateRunning},
			HostConfig: &container.HostConfig{Resources: container.Resources{
				NanoCPUs: 2_000_000_000,
				Memory:   3 << 30,
			}},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(inspect)
	})

	serverID = "7"
	info, err := client.InspectServerContainer(context.Background(), 7)
	if err != nil {
		t.Fatalf("InspectServerContainer() error = %v", err)
	}
	if info.ID != "container-7" || info.State != "running" || info.ConfigHash != "hash-7" ||
		info.CPULimitCores != 2 || info.MemoryLimitBytes != 3<<30 {
		t.Errorf("container = %+v", info)
	}

	serverID = "8"
	if _, err := client.InspectServerContainer(context.Background(), 7); !errors.Is(err, ErrNotOwned) {
		t.Errorf("mismatched server id error = %v, want ErrNotOwned", err)
	}

	// Missing container id inspection via a deterministic name.
	serverID = "7"
	client2 := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"No such container"}`))
	})
	if _, err := client2.InspectServerContainer(context.Background(), 99); !errors.Is(err, ErrContainerNotFound) {
		t.Errorf("missing container error = %v, want ErrContainerNotFound", err)
	}
}

func TestRemoveServerContainerStopsRunningThenRemoves(t *testing.T) {
	state := container.StateRunning
	var mu sync.Mutex
	var calls []string
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		path := apiPath(r.URL.Path)
		if r.Method == http.MethodGet && path == "/containers/mc-panel-7/json" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(container.InspectResponse{
				ID: "container-7",
				Config: &container.Config{Labels: map[string]string{
					LabelManaged:  "true",
					LabelServerID: "7",
				}},
				State: &container.State{Status: state},
			})
			return
		}
		if r.Method == http.MethodPost && path == "/containers/container-7/stop" {
			if got := r.URL.Query().Get("t"); got != "75" {
				t.Errorf("stop timeout = %q, want 75", got)
			}
			calls = append(calls, "stop")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodDelete && path == "/containers/container-7" {
			if force := r.URL.Query().Get("force"); force != "" {
				t.Errorf("force = %q, want empty", force)
			}
			calls = append(calls, "remove")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodPost && path == "/containers/container-7/start" {
			calls = append(calls, "start")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	})

	ctx := context.Background()
	if err := client.StartServerContainer(ctx, 7); err != nil {
		t.Fatalf("StartServerContainer() error = %v", err)
	}
	if err := client.RemoveServerContainer(ctx, 7); err != nil {
		t.Fatalf("RemoveServerContainer() error = %v", err)
	}

	state = container.StateExited
	if err := client.RemoveServerContainer(ctx, 7); err != nil {
		t.Fatalf("RemoveServerContainer(exited) error = %v", err)
	}

	mu.Lock()
	got := append([]string(nil), calls...)
	mu.Unlock()
	want := []string{"start", "stop", "remove", "remove"}
	if !slices.Equal(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
}

func TestVolumeUsageFiltersPanelLocalVolumes(t *testing.T) {
	var query string
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		if r.Method != http.MethodGet || apiPath(r.URL.Path) != "/system/df" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		query = r.URL.RawQuery
		response := map[string]any{
			"Volumes": []volume.Volume{
				{Name: "mc-panel-data-1", Driver: "local", UsageData: &volume.UsageData{RefCount: 1, Size: 123}},
				{Name: "mc-panel-data-2", Driver: "nfs", UsageData: &volume.UsageData{RefCount: 1, Size: 456}},
				{Name: "mc-panel-data-3", Driver: "local", UsageData: nil},
				{Name: "mc-panel-data-4", Driver: "local", UsageData: &volume.UsageData{RefCount: 1, Size: -1}},
				{Name: "other-volume", Driver: "local", UsageData: &volume.UsageData{RefCount: 1, Size: 999}},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(response)
	})

	usage, err := client.VolumeUsage(context.Background())
	if err != nil {
		t.Fatalf("VolumeUsage() error = %v", err)
	}
	if len(usage) != 1 || usage["mc-panel-data-1"] != 123 {
		t.Errorf("usage = %v, want only mc-panel-data-1=123", usage)
	}
	if !strings.Contains(query, "type=volume") || !strings.Contains(query, "verbose=1") {
		t.Errorf("query = %q, want type=volume and verbose=1", query)
	}
}

func TestStopServerContainerMissingReturnsNotFound(t *testing.T) {
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"No such container"}`))
	})
	if err := client.StopServerContainer(context.Background(), 7); !errors.Is(err, ErrContainerNotFound) {
		t.Errorf("StopServerContainer() error = %v, want ErrContainerNotFound", err)
	}
}

func TestEnsureImageErrorIncludesStatus(t *testing.T) {
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/json") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"No such image"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"registry unavailable"}`))
	})
	err := client.EnsureImage(context.Background(), MinecraftImage)
	if err == nil || !strings.Contains(fmt.Sprint(err), "pull image") {
		t.Errorf("EnsureImage() error = %v, want pull failure", err)
	}
}
