package servers

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RobStar11/mc-panel/internal/docker"
)

type fakeDocker struct {
	mu sync.Mutex

	calls          []string
	specs          []docker.ServerContainerSpec
	containers     map[int64]docker.ServerContainer
	volumes        map[int64]bool
	removedVolumes []int64

	hostInfo   docker.HostInfo
	managed    []docker.ManagedContainer
	managedSet bool

	imageErr           error
	networkErr         error
	volumeErr          error
	volumeRemoveErr    error
	inspectErr         error
	createErr          error
	startErr           error
	stopErr            error
	removeContainerErr error
	hostErr            error
	listErr            error

	volumePreexisting bool

	imageStarted chan struct{}
	imageGate    <-chan struct{}
	startOnce    sync.Once

	logOpenErr    error
	logLines      []docker.LogLine
	logWaitErr    error
	lastLogOpts   docker.LogOptions
	lastLogID     int64
	sendErr       error
	sentCommands  []string
	lastSendID    int64
	logStreamOpen bool

	files        map[int64]map[string][]byte
	writtenFiles []string

	nestedFiles   map[int64]map[string][]byte
	symlinkPaths  map[int64]map[string]bool
	writtenNested []string
}

type fakeLogStream struct {
	lines   chan docker.LogLine
	waitErr error
}

func (f *fakeLogStream) Lines() <-chan docker.LogLine { return f.lines }
func (f *fakeLogStream) Wait() error                  { return f.waitErr }
func (f *fakeLogStream) Close() error                 { return nil }

func newFakeDocker() *fakeDocker {
	return &fakeDocker{
		containers:   make(map[int64]docker.ServerContainer),
		volumes:      make(map[int64]bool),
		files:        make(map[int64]map[string][]byte),
		nestedFiles:  make(map[int64]map[string][]byte),
		symlinkPaths: make(map[int64]map[string]bool),
		hostInfo: docker.HostInfo{
			CPUCount:         4,
			MemoryTotalBytes: 8 << 30,
		},
	}
}

func (f *fakeDocker) record(method string) {
	f.calls = append(f.calls, method)
}

func (f *fakeDocker) EnsureImage(ctx context.Context, image string) error {
	f.mu.Lock()
	f.record("ensure_image")
	started := f.imageStarted
	gate := f.imageGate
	f.mu.Unlock()
	if started != nil {
		f.startOnce.Do(func() { close(started) })
	}
	if gate != nil {
		<-gate
	}
	f.mu.Lock()
	err := f.imageErr
	f.mu.Unlock()
	return err
}

func (f *fakeDocker) EnsureNetwork(ctx context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("ensure_network")
	return f.networkErr
}

func (f *fakeDocker) EnsureVolume(ctx context.Context, serverID int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record(fmt.Sprintf("ensure_volume:%d", serverID))
	if f.volumeErr != nil {
		return false, f.volumeErr
	}
	if f.volumePreexisting {
		f.volumes[serverID] = true
		return false, nil
	}
	if f.volumes[serverID] {
		return false, nil
	}
	f.volumes[serverID] = true
	return true, nil
}

func (f *fakeDocker) RemoveServerVolume(ctx context.Context, serverID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record(fmt.Sprintf("remove_volume:%d", serverID))
	if f.volumeRemoveErr != nil {
		return f.volumeRemoveErr
	}
	delete(f.volumes, serverID)
	f.removedVolumes = append(f.removedVolumes, serverID)
	return nil
}

func (f *fakeDocker) InspectServerContainer(ctx context.Context, serverID int64) (docker.ServerContainer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record(fmt.Sprintf("inspect:%d", serverID))
	if f.inspectErr != nil {
		return docker.ServerContainer{}, f.inspectErr
	}
	container, ok := f.containers[serverID]
	if !ok {
		return docker.ServerContainer{}, docker.ErrContainerNotFound
	}
	return container, nil
}

func (f *fakeDocker) CreateServerContainer(ctx context.Context, spec docker.ServerContainerSpec) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record(fmt.Sprintf("create_container:%d", spec.ServerID))
	f.specs = append(f.specs, spec)
	if f.createErr != nil {
		return "", f.createErr
	}
	if _, exists := f.containers[spec.ServerID]; exists {
		return "", errors.New("container already exists")
	}
	var cpu float64
	if spec.CPULimitCores != nil {
		cpu = *spec.CPULimitCores
	}
	var memory int64
	if spec.MemoryLimitBytes != nil {
		memory = *spec.MemoryLimitBytes
	}
	f.containers[spec.ServerID] = docker.ServerContainer{
		ID:               fmt.Sprintf("container-%d", spec.ServerID),
		State:            "created",
		ConfigHash:       docker.ContainerConfigHash(spec),
		CPULimitCores:    cpu,
		MemoryLimitBytes: memory,
	}
	return fmt.Sprintf("container-%d", spec.ServerID), nil
}

func (f *fakeDocker) StartServerContainer(ctx context.Context, serverID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record(fmt.Sprintf("start:%d", serverID))
	if f.startErr != nil {
		return f.startErr
	}
	container, ok := f.containers[serverID]
	if !ok {
		return docker.ErrContainerNotFound
	}
	container.State = "running"
	f.containers[serverID] = container
	return nil
}

func (f *fakeDocker) StopServerContainer(ctx context.Context, serverID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record(fmt.Sprintf("stop:%d", serverID))
	if f.stopErr != nil {
		return f.stopErr
	}
	container, ok := f.containers[serverID]
	if !ok {
		return docker.ErrContainerNotFound
	}
	container.State = "exited"
	f.containers[serverID] = container
	return nil
}

func (f *fakeDocker) RemoveServerContainer(ctx context.Context, serverID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record(fmt.Sprintf("remove_container:%d", serverID))
	if f.removeContainerErr != nil {
		return f.removeContainerErr
	}
	if _, ok := f.containers[serverID]; !ok {
		return docker.ErrContainerNotFound
	}
	delete(f.containers, serverID)
	return nil
}

func (f *fakeDocker) HostInfo(ctx context.Context) (docker.HostInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("host_info")
	if f.hostErr != nil {
		return docker.HostInfo{}, f.hostErr
	}
	return f.hostInfo, nil
}

func (f *fakeDocker) ListManagedContainers(ctx context.Context) ([]docker.ManagedContainer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("list_managed")
	if f.listErr != nil {
		return nil, f.listErr
	}
	if f.managedSet {
		return append([]docker.ManagedContainer(nil), f.managed...), nil
	}
	result := make([]docker.ManagedContainer, 0, len(f.containers))
	for serverID, container := range f.containers {
		result = append(result, docker.ManagedContainer{
			ID:               container.ID,
			ServerID:         serverID,
			State:            container.State,
			CPULimitCores:    container.CPULimitCores,
			MemoryLimitBytes: container.MemoryLimitBytes,
		})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ServerID < result[j].ServerID })
	return result, nil
}

func (f *fakeDocker) OpenServerLogs(ctx context.Context, serverID int64, opts docker.LogOptions) (docker.LogStream, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record(fmt.Sprintf("open_logs:%d", serverID))
	f.lastLogID = serverID
	f.lastLogOpts = opts
	if f.logOpenErr != nil {
		return nil, f.logOpenErr
	}
	f.logStreamOpen = true
	lines := make(chan docker.LogLine, len(f.logLines))
	for _, line := range f.logLines {
		lines <- line
	}
	close(lines)
	return &fakeLogStream{lines: lines, waitErr: f.logWaitErr}, nil
}

func (f *fakeDocker) SendServerCommand(ctx context.Context, serverID int64, command string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record(fmt.Sprintf("send_command:%d", serverID))
	f.lastSendID = serverID
	if f.sendErr != nil {
		return f.sendErr
	}
	f.sentCommands = append(f.sentCommands, command)
	return nil
}

func (f *fakeDocker) ReadServerFile(ctx context.Context, serverID int64, path string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record(fmt.Sprintf("read_file:%d:%s", serverID, path))
	if byPath, ok := f.files[serverID]; ok {
		if content, ok := byPath[path]; ok {
			return append([]byte(nil), content...), nil
		}
	}
	return nil, docker.ErrServerFileNotFound
}

func (f *fakeDocker) WriteServerFile(ctx context.Context, serverID int64, path string, content []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record(fmt.Sprintf("write_file:%d:%s", serverID, path))
	if f.files[serverID] == nil {
		f.files[serverID] = make(map[string][]byte)
	}
	f.files[serverID][path] = append([]byte(nil), content...)
	f.writtenFiles = append(f.writtenFiles, path)
	return nil
}

func (f *fakeDocker) seedFile(serverID int64, path string, content []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.files[serverID] == nil {
		f.files[serverID] = make(map[string][]byte)
	}
	f.files[serverID][path] = append([]byte(nil), content...)
}

func (f *fakeDocker) snapshotFile(serverID int64, path string) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]byte(nil), f.files[serverID][path]...)
}

func (f *fakeDocker) hasSymlinkPrefix(serverID int64, rel string) bool {
	for link := range f.symlinkPaths[serverID] {
		if rel == link || strings.HasPrefix(rel, link+"/") {
			return true
		}
	}
	return false
}

func (f *fakeDocker) ListServerDir(ctx context.Context, serverID int64, relPath string) (docker.ServerDirListing, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record(fmt.Sprintf("list_dir:%d:%s", serverID, relPath))
	listing := docker.ServerDirListing{Path: relPath, Entries: []docker.ServerFileEntry{}}
	prefix := ""
	if relPath != "" {
		prefix = relPath + "/"
	}
	children := make(map[string]docker.ServerFileEntry)
	consider := func(full string, size int64, symlink bool) {
		if prefix != "" && !strings.HasPrefix(full, prefix) {
			return
		}
		rest := strings.TrimPrefix(full, prefix)
		if rest == "" {
			return
		}
		name := rest
		isDir := false
		if i := strings.Index(rest, "/"); i >= 0 {
			name = rest[:i]
			isDir = true
		}
		childPath := name
		if prefix != "" {
			childPath = prefix + name
		}
		if existing, ok := children[childPath]; ok && existing.Dir && !isDir {
			return
		}
		children[childPath] = docker.ServerFileEntry{
			Path: childPath, Name: name, Dir: isDir,
			Size: size, Symlink: symlink && !isDir,
		}
	}
	for path, content := range f.nestedFiles[serverID] {
		consider(path, int64(len(content)), false)
	}
	for path := range f.symlinkPaths[serverID] {
		consider(path, 0, true)
	}
	found := relPath == ""
	for _, entry := range children {
		listing.Entries = append(listing.Entries, entry)
		found = true
	}
	if !found {
		return listing, docker.ErrServerFileNotFound
	}
	return listing, nil
}

func (f *fakeDocker) ReadServerFileAt(ctx context.Context, serverID int64, relPath string, maxBytes int64) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record(fmt.Sprintf("read_file_at:%d:%s", serverID, relPath))
	if f.hasSymlinkPrefix(serverID, relPath) {
		return nil, docker.ErrServerSymlink
	}
	content, ok := f.nestedFiles[serverID][relPath]
	if !ok {
		return nil, docker.ErrServerFileNotFound
	}
	if int64(len(content)) > maxBytes {
		return nil, docker.ErrServerFileTooLarge
	}
	return append([]byte(nil), content...), nil
}

func (f *fakeDocker) WriteServerFileAt(ctx context.Context, serverID int64, relPath string, content []byte, maxBytes int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record(fmt.Sprintf("write_file_at:%d:%s", serverID, relPath))
	if f.hasSymlinkPrefix(serverID, relPath) {
		return docker.ErrServerSymlink
	}
	if int64(len(content)) > maxBytes {
		return docker.ErrServerFileTooLarge
	}
	if f.nestedFiles[serverID] == nil {
		f.nestedFiles[serverID] = make(map[string][]byte)
	}
	f.nestedFiles[serverID][relPath] = append([]byte(nil), content...)
	f.writtenNested = append(f.writtenNested, relPath)
	return nil
}

func (f *fakeDocker) seedNestedFile(serverID int64, rel string, content []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.nestedFiles[serverID] == nil {
		f.nestedFiles[serverID] = make(map[string][]byte)
	}
	f.nestedFiles[serverID][rel] = append([]byte(nil), content...)
}

func (f *fakeDocker) seedSymlink(serverID int64, rel string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.symlinkPaths[serverID] == nil {
		f.symlinkPaths[serverID] = make(map[string]bool)
	}
	f.symlinkPaths[serverID][rel] = true
}

func (f *fakeDocker) snapshotCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *fakeDocker) snapshotSpecs() []docker.ServerContainerSpec {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]docker.ServerContainerSpec(nil), f.specs...)
}

func (f *fakeDocker) container(serverID int64) (docker.ServerContainer, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	container, ok := f.containers[serverID]
	return container, ok
}

func (f *fakeDocker) seedContainer(serverID int64, container docker.ServerContainer) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.containers[serverID] = container
}

func (f *fakeDocker) snapshotRemovedVolumes() []int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int64(nil), f.removedVolumes...)
}

func (f *fakeDocker) setManaged(containers ...docker.ManagedContainer) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.managed = containers
	f.managedSet = true
}

func hasCall(calls []string, want string) bool {
	return callIndex(calls, want) >= 0
}

func callIndex(calls []string, want string) int {
	for i, call := range calls {
		if call == want {
			return i
		}
	}
	return -1
}

func callCount(calls []string, want string) int {
	count := 0
	for _, call := range calls {
		if call == want {
			count++
		}
	}
	return count
}

type fakeRefresher struct {
	mu    sync.Mutex
	count int
}

func (f *fakeRefresher) RequestRefresh() {
	f.mu.Lock()
	f.count++
	f.mu.Unlock()
}

func (f *fakeRefresher) requests() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.count
}

func inputFromConfig(cfg Config) Input {
	return Input{
		Name:              cfg.Name,
		Type:              cfg.Type,
		Version:           cfg.Version,
		EULA:              true,
		Ports:             append([]Port(nil), cfg.Ports...),
		CPULimitCores:     cfg.CPULimitCores,
		MemoryLimitBytes:  cfg.MemoryLimitBytes,
		StorageLimitBytes: cfg.StorageLimitBytes,
		Env:               cfg.Env,
	}
}

func waitOperation(t *testing.T, svc *Service, id int64) Operation {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		op, err := svc.GetOperation(id)
		if err != nil {
			t.Fatalf("GetOperation(%d) error = %v", id, err)
		}
		if op.Phase == PhaseDone || op.Phase == PhaseFailed {
			return op
		}
		time.Sleep(5 * time.Millisecond)
	}
	op, _ := svc.GetOperation(id)
	t.Fatalf("operation %d did not finish: %+v", id, op)
	return Operation{}
}

func seedMatchingContainer(f *fakeDocker, server Server, state string) {
	f.seedContainer(server.ID, docker.ServerContainer{
		ID:               fmt.Sprintf("container-%d", server.ID),
		State:            state,
		ConfigHash:       docker.ContainerConfigHash(containerSpec(server)),
		CPULimitCores:    floatPtrValue(server.CPULimitCores),
		MemoryLimitBytes: int64PtrValue(server.MemoryLimitBytes),
	})
}

func floatPtrValue(value *float64) float64 {
	if value == nil {
		return 0
	}
	return *value
}

func int64PtrValue(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

func TestCreateRunsProvisioningOperation(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	fake := newFakeDocker()
	refresher := &fakeRefresher{}
	svc := NewService(ctx, store, fake, refresher, nil)

	op, err := svc.Create(ctx, validInput())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if op.Type != OperationCreate || op.ServerID <= 0 {
		t.Fatalf("Create() operation = %+v", op)
	}
	done := waitOperation(t, svc, op.ID)
	if done.Phase != PhaseDone || done.Error != "" {
		t.Fatalf("operation = %+v, want done", done)
	}

	server, err := store.Get(ctx, op.ServerID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if !server.Configured || server.Name != "Survival" || server.Type != "PAPER" || server.Version != "LATEST" {
		t.Errorf("stored server = %+v", server)
	}

	calls := fake.snapshotCalls()
	sequence := []string{
		"ensure_image",
		"ensure_network",
		fmt.Sprintf("ensure_volume:%d", server.ID),
		fmt.Sprintf("create_container:%d", server.ID),
	}
	last := -1
	for _, call := range sequence {
		index := callIndex(calls, call)
		if index < 0 || index <= last {
			t.Fatalf("calls = %v, want ordered %v", calls, sequence)
		}
		last = index
	}
	if callCount(calls, fmt.Sprintf("start:%d", server.ID)) != 0 {
		t.Errorf("create must leave the container stopped, calls = %v", calls)
	}

	specs := fake.snapshotSpecs()
	if len(specs) != 1 {
		t.Fatalf("created specs = %+v, want 1", specs)
	}
	wantSpec := containerSpec(server)
	if !reflect.DeepEqual(specs[0], wantSpec) {
		t.Errorf("created spec = %+v, want %+v", specs[0], wantSpec)
	}
	container, ok := fake.container(server.ID)
	if !ok || container.State != "created" {
		t.Errorf("container = %+v, exists %v", container, ok)
	}
	if refresher.requests() == 0 {
		t.Error("operation completion did not request a dashboard refresh")
	}
}

func TestCreateValidationAndCapacityFailuresCreateNothing(t *testing.T) {
	ctx := context.Background()

	t.Run("validation", func(t *testing.T) {
		store := testStore(t)
		fake := newFakeDocker()
		svc := NewService(ctx, store, fake, nil, nil)
		input := validInput()
		input.EULA = false
		if _, err := svc.Create(ctx, input); !errors.Is(err, ErrEULARequired) {
			t.Fatalf("Create() error = %v, want ErrEULARequired", err)
		}
		list, err := store.List(ctx)
		if err != nil || len(list) != 0 {
			t.Errorf("servers after rejected create = %+v, %v", list, err)
		}
		if len(fake.snapshotCalls()) != 0 {
			t.Errorf("docker calls = %v, want none", fake.snapshotCalls())
		}
	})

	t.Run("cpu capacity", func(t *testing.T) {
		store := testStore(t)
		fake := newFakeDocker()
		fake.hostInfo = docker.HostInfo{CPUCount: 1}
		fake.setManaged(docker.ManagedContainer{
			ServerID: 99, State: "running", CPULimitCores: 0.5,
		})
		svc := NewService(ctx, store, fake, nil, nil)
		input := validInput()
		cpu := 0.5
		input.CPULimitCores = &cpu
		input.MemoryLimitBytes = nil
		if _, err := svc.Create(ctx, input); !errors.Is(err, ErrInsufficientCapacity) {
			t.Fatalf("Create() error = %v, want ErrInsufficientCapacity", err)
		}
		list, _ := store.List(ctx)
		if len(list) != 0 || hasCall(fake.snapshotCalls(), "ensure_image") {
			t.Errorf("rejected create left servers %+v calls %v", list, fake.snapshotCalls())
		}
	})

	t.Run("memory capacity", func(t *testing.T) {
		store := testStore(t)
		fake := newFakeDocker()
		fake.hostInfo = docker.HostInfo{MemoryTotalBytes: 1 << 30}
		fake.setManaged(docker.ManagedContainer{
			ServerID: 99, State: "running", MemoryLimitBytes: 600 << 20,
		})
		svc := NewService(ctx, store, fake, nil, nil)
		input := validInput()
		memory := int64(600 << 20)
		input.CPULimitCores = nil
		input.MemoryLimitBytes = &memory
		if _, err := svc.Create(ctx, input); !errors.Is(err, ErrInsufficientCapacity) {
			t.Fatalf("Create() error = %v, want ErrInsufficientCapacity", err)
		}
		list, _ := store.List(ctx)
		if len(list) != 0 {
			t.Errorf("servers after rejected create = %+v", list)
		}
	})
}

func TestCreateCleansUpOnProvisioningFailure(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name           string
		configure      func(*fakeDocker)
		wantRemoved    bool
		wantVolumeLeft bool
	}{
		{
			name:        "image pull fails",
			configure:   func(f *fakeDocker) { f.imageErr = errors.New("pull failed") },
			wantRemoved: false,
		},
		{
			name:        "volume ensure fails",
			configure:   func(f *fakeDocker) { f.volumeErr = errors.New("volume failed") },
			wantRemoved: false,
		},
		{
			name:        "container create fails removes new volume",
			configure:   func(f *fakeDocker) { f.createErr = errors.New("create failed") },
			wantRemoved: true,
		},
		{
			name: "container create fails keeps pre-existing volume",
			configure: func(f *fakeDocker) {
				f.volumePreexisting = true
				f.createErr = errors.New("create failed")
			},
			wantRemoved:    false,
			wantVolumeLeft: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := testStore(t)
			fake := newFakeDocker()
			tc.configure(fake)
			refresher := &fakeRefresher{}
			svc := NewService(ctx, store, fake, refresher, nil)

			op, err := svc.Create(ctx, validInput())
			if err != nil {
				t.Fatalf("Create() error = %v", err)
			}
			done := waitOperation(t, svc, op.ID)
			if done.Phase != PhaseFailed || done.Error != "docker_error" {
				t.Fatalf("operation = %+v, want failed docker_error", done)
			}
			if _, err := store.Get(ctx, op.ServerID); !errors.Is(err, ErrNotFound) {
				t.Errorf("Get() after cleanup error = %v, want ErrNotFound", err)
			}
			removed := fake.snapshotRemovedVolumes()
			if tc.wantRemoved {
				if len(removed) != 1 || removed[0] != op.ServerID {
					t.Errorf("removed volumes = %v, want [%d]", removed, op.ServerID)
				}
			} else if len(removed) != 0 {
				t.Errorf("removed volumes = %v, want none", removed)
			}
			if tc.wantVolumeLeft {
				fake.mu.Lock()
				_, exists := fake.volumes[op.ServerID]
				fake.mu.Unlock()
				if !exists {
					t.Error("pre-existing volume was removed")
				}
			}
			if refresher.requests() == 0 {
				t.Error("failed operation did not request a dashboard refresh")
			}
		})
	}
}

func TestUpdateNameOnlyAllowedWhileRunning(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	cfg := testConfig("Survival", 25570)
	created, err := store.Create(ctx, cfg)
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	fake := newFakeDocker()
	seedMatchingContainer(fake, created, "running")
	refresher := &fakeRefresher{}
	svc := NewService(ctx, store, fake, refresher, nil)

	input := inputFromConfig(cfg)
	input.Name = "Renamed"
	updated, err := svc.Update(ctx, created.ID, input)
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.Name != "Renamed" {
		t.Errorf("updated name = %q, want Renamed", updated.Name)
	}
	if hasCall(fake.snapshotCalls(), fmt.Sprintf("inspect:%d", created.ID)) {
		t.Errorf("name-only update inspected the container: %v", fake.snapshotCalls())
	}
	if refresher.requests() == 0 {
		t.Error("Update() did not request a refresh")
	}
}

func TestUpdateConfigChangeRequiresStoppedServer(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	cfg := testConfig("Survival", 25570)
	created, err := store.Create(ctx, cfg)
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	fake := newFakeDocker()
	seedMatchingContainer(fake, created, "running")
	svc := NewService(ctx, store, fake, nil, nil)

	input := inputFromConfig(cfg)
	input.Type = "FABRIC"
	if _, err := svc.Update(ctx, created.ID, input); !errors.Is(err, ErrServerRunning) {
		t.Fatalf("Update() running error = %v, want ErrServerRunning", err)
	}
	stored, err := store.Get(ctx, created.ID)
	if err != nil || stored.Type != "PAPER" {
		t.Fatalf("stored after rejected update = %+v, %v", stored, err)
	}

	container, _ := fake.container(created.ID)
	container.State = "exited"
	fake.seedContainer(created.ID, container)
	updated, err := svc.Update(ctx, created.ID, input)
	if err != nil {
		t.Fatalf("Update() stopped error = %v", err)
	}
	if updated.Type != "FABRIC" {
		t.Errorf("updated type = %q, want FABRIC", updated.Type)
	}
}

func TestUpdateRejectsWhileOperationActive(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	cfg := testConfig("Survival", 25570)
	created, err := store.Create(ctx, cfg)
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	svc := NewService(ctx, store, newFakeDocker(), nil, nil)
	if err := svc.reserveServer(created.ID); err != nil {
		t.Fatalf("reserveServer() error = %v", err)
	}
	defer svc.releaseServer(created.ID)

	input := inputFromConfig(cfg)
	input.Name = "Renamed"
	if _, err := svc.Update(ctx, created.ID, input); !errors.Is(err, ErrOperationInProgress) {
		t.Errorf("Update() error = %v, want ErrOperationInProgress", err)
	}
	if _, err := svc.Delete(ctx, created.ID, false, "Survival"); !errors.Is(err, ErrOperationInProgress) {
		t.Errorf("Delete() error = %v, want ErrOperationInProgress", err)
	}
	if _, err := svc.Start(ctx, created.ID); !errors.Is(err, ErrOperationInProgress) {
		t.Errorf("Start() error = %v, want ErrOperationInProgress", err)
	}
}

func TestDeleteConfirmsNameAndHandlesVolume(t *testing.T) {
	ctx := context.Background()

	t.Run("confirmation and volume deletion", func(t *testing.T) {
		store := testStore(t)
		cfg := testConfig("Survival", 25570)
		created, err := store.Create(ctx, cfg)
		if err != nil {
			t.Fatalf("store.Create() error = %v", err)
		}
		fake := newFakeDocker()
		seedMatchingContainer(fake, created, "running")
		fake.mu.Lock()
		fake.volumes[created.ID] = true
		fake.mu.Unlock()
		refresher := &fakeRefresher{}
		svc := NewService(ctx, store, fake, refresher, nil)

		if _, err := svc.Delete(ctx, created.ID, true, "wrong"); !errors.Is(err, ErrNameConfirmation) {
			t.Fatalf("Delete() wrong confirm error = %v, want ErrNameConfirmation", err)
		}
		if _, err := store.Get(ctx, created.ID); err != nil {
			t.Fatalf("server removed after rejected confirmation: %v", err)
		}
		if len(fake.snapshotCalls()) != 0 {
			t.Errorf("docker calls after rejected confirmation = %v", fake.snapshotCalls())
		}

		op, err := svc.Delete(ctx, created.ID, true, "Survival")
		if err != nil {
			t.Fatalf("Delete() error = %v", err)
		}
		done := waitOperation(t, svc, op.ID)
		if done.Type != OperationDelete || done.Phase != PhaseDone {
			t.Fatalf("delete operation = %+v", done)
		}
		calls := fake.snapshotCalls()
		removeContainer := callIndex(calls, fmt.Sprintf("remove_container:%d", created.ID))
		removeVolume := callIndex(calls, fmt.Sprintf("remove_volume:%d", created.ID))
		if removeContainer < 0 || removeVolume <= removeContainer {
			t.Errorf("calls = %v, want container removal before volume removal", calls)
		}
		if _, err := store.Get(ctx, created.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get() after delete error = %v, want ErrNotFound", err)
		}
		if refresher.requests() == 0 {
			t.Error("delete did not request refresh")
		}
	})

	t.Run("keep volume", func(t *testing.T) {
		store := testStore(t)
		created, err := store.Create(ctx, testConfig("Creative", 25570))
		if err != nil {
			t.Fatalf("store.Create() error = %v", err)
		}
		fake := newFakeDocker()
		seedMatchingContainer(fake, created, "running")
		fake.mu.Lock()
		fake.volumes[created.ID] = true
		fake.mu.Unlock()
		svc := NewService(ctx, store, fake, nil, nil)

		op, err := svc.Delete(ctx, created.ID, false, "Creative")
		if err != nil {
			t.Fatalf("Delete() error = %v", err)
		}
		if done := waitOperation(t, svc, op.ID); done.Phase != PhaseDone {
			t.Fatalf("operation = %+v", done)
		}
		if len(fake.snapshotRemovedVolumes()) != 0 {
			t.Errorf("removed volumes = %v, want none", fake.snapshotRemovedVolumes())
		}
		if hasCall(fake.snapshotCalls(), fmt.Sprintf("remove_volume:%d", created.ID)) {
			t.Errorf("calls = %v, want no volume removal", fake.snapshotCalls())
		}
		fake.mu.Lock()
		exists := fake.volumes[created.ID]
		fake.mu.Unlock()
		if !exists {
			t.Error("data volume was removed when deleteVolume=false")
		}
	})

	t.Run("missing container still deletes row and volume", func(t *testing.T) {
		store := testStore(t)
		created, err := store.Create(ctx, testConfig("Missing", 25570))
		if err != nil {
			t.Fatalf("store.Create() error = %v", err)
		}
		fake := newFakeDocker()
		fake.mu.Lock()
		fake.volumes[created.ID] = true
		fake.mu.Unlock()
		svc := NewService(ctx, store, fake, nil, nil)

		op, err := svc.Delete(ctx, created.ID, true, "Missing")
		if err != nil {
			t.Fatalf("Delete() error = %v", err)
		}
		if done := waitOperation(t, svc, op.ID); done.Phase != PhaseDone {
			t.Fatalf("operation = %+v", done)
		}
		if _, err := store.Get(ctx, created.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get() error = %v, want ErrNotFound", err)
		}
	})

	t.Run("volume removal failure keeps row for retry", func(t *testing.T) {
		store := testStore(t)
		created, err := store.Create(ctx, testConfig("Retry", 25570))
		if err != nil {
			t.Fatalf("store.Create() error = %v", err)
		}
		fake := newFakeDocker()
		seedMatchingContainer(fake, created, "running")
		fake.volumeRemoveErr = errors.New("volume busy")
		svc := NewService(ctx, store, fake, nil, nil)

		op, err := svc.Delete(ctx, created.ID, true, "Retry")
		if err != nil {
			t.Fatalf("Delete() error = %v", err)
		}
		done := waitOperation(t, svc, op.ID)
		if done.Phase != PhaseFailed || done.Error != "docker_error" {
			t.Fatalf("operation = %+v, want failed docker_error", done)
		}
		if _, err := store.Get(ctx, created.ID); err != nil {
			t.Errorf("server row should remain for retry: %v", err)
		}
	})
}

func TestStartConfiguredServers(t *testing.T) {
	ctx := context.Background()

	t.Run("recreates missing container", func(t *testing.T) {
		store := testStore(t)
		cfg := testConfig("Survival", 25570)
		created, err := store.Create(ctx, cfg)
		if err != nil {
			t.Fatalf("store.Create() error = %v", err)
		}
		fake := newFakeDocker()
		svc := NewService(ctx, store, fake, nil, nil)

		op, err := svc.Start(ctx, created.ID)
		if err != nil {
			t.Fatalf("Start() error = %v", err)
		}
		done := waitOperation(t, svc, op.ID)
		if done.Type != OperationStart || done.Phase != PhaseDone {
			t.Fatalf("operation = %+v", done)
		}
		calls := fake.snapshotCalls()
		sequence := []string{
			"ensure_image",
			"ensure_network",
			fmt.Sprintf("ensure_volume:%d", created.ID),
			fmt.Sprintf("create_container:%d", created.ID),
			fmt.Sprintf("start:%d", created.ID),
		}
		last := -1
		for _, call := range sequence {
			index := callIndex(calls, call)
			if index < 0 || index <= last {
				t.Fatalf("calls = %v, want ordered %v", calls, sequence)
			}
			last = index
		}
		container, ok := fake.container(created.ID)
		if !ok || container.State != "running" {
			t.Errorf("container = %+v, exists %v", container, ok)
		}
		specs := fake.snapshotSpecs()
		if len(specs) != 1 || !reflect.DeepEqual(specs[0], containerSpec(created)) {
			t.Errorf("created spec = %+v, want %+v", specs, containerSpec(created))
		}
	})

	t.Run("starts matching container without recreating", func(t *testing.T) {
		store := testStore(t)
		created, err := store.Create(ctx, testConfig("Survival", 25570))
		if err != nil {
			t.Fatalf("store.Create() error = %v", err)
		}
		fake := newFakeDocker()
		seedMatchingContainer(fake, created, "exited")
		svc := NewService(ctx, store, fake, nil, nil)

		op, err := svc.Start(ctx, created.ID)
		if err != nil {
			t.Fatalf("Start() error = %v", err)
		}
		if done := waitOperation(t, svc, op.ID); done.Phase != PhaseDone {
			t.Fatalf("operation = %+v", done)
		}
		calls := fake.snapshotCalls()
		if hasCall(calls, "ensure_image") || hasCall(calls, fmt.Sprintf("create_container:%d", created.ID)) ||
			hasCall(calls, fmt.Sprintf("remove_container:%d", created.ID)) {
			t.Errorf("matching container should only start, calls = %v", calls)
		}
		if !hasCall(calls, fmt.Sprintf("start:%d", created.ID)) {
			t.Errorf("calls = %v, want start", calls)
		}
		container, _ := fake.container(created.ID)
		if container.State != "running" {
			t.Errorf("container state = %q, want running", container.State)
		}

		// Starting a running server with matching config is a no-op.
		before := len(calls)
		op, err = svc.Start(ctx, created.ID)
		if err != nil {
			t.Fatalf("second Start() error = %v", err)
		}
		if done := waitOperation(t, svc, op.ID); done.Phase != PhaseDone {
			t.Fatalf("second operation = %+v", done)
		}
		if after := fake.snapshotCalls(); len(after) > before+2 {
			t.Errorf("running start made unexpected calls: before %v after %v", calls, after)
		}
	})

	t.Run("recreates when config hash mismatches", func(t *testing.T) {
		store := testStore(t)
		created, err := store.Create(ctx, testConfig("Survival", 25570))
		if err != nil {
			t.Fatalf("store.Create() error = %v", err)
		}
		fake := newFakeDocker()
		fake.seedContainer(created.ID, docker.ServerContainer{
			ID: "old-container", State: "exited", ConfigHash: "stale",
		})
		svc := NewService(ctx, store, fake, nil, nil)

		op, err := svc.Start(ctx, created.ID)
		if err != nil {
			t.Fatalf("Start() error = %v", err)
		}
		if done := waitOperation(t, svc, op.ID); done.Phase != PhaseDone {
			t.Fatalf("operation = %+v", done)
		}
		calls := fake.snapshotCalls()
		removeIndex := callIndex(calls, fmt.Sprintf("remove_container:%d", created.ID))
		createIndex := callIndex(calls, fmt.Sprintf("create_container:%d", created.ID))
		startIndex := callIndex(calls, fmt.Sprintf("start:%d", created.ID))
		if removeIndex < 0 || createIndex <= removeIndex || startIndex <= createIndex {
			t.Errorf("calls = %v, want remove, create, start order", calls)
		}
		container, _ := fake.container(created.ID)
		if container.State != "running" ||
			container.ConfigHash != docker.ContainerConfigHash(containerSpec(created)) {
			t.Errorf("container = %+v", container)
		}
	})
}

func TestLegacyServerNeverRecreatesMissingContainer(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	if _, err := store.db.Exec("INSERT INTO servers (id, name) VALUES (7, 'legacy')"); err != nil {
		t.Fatalf("insert legacy row: %v", err)
	}
	fake := newFakeDocker()
	svc := NewService(ctx, store, fake, nil, nil)

	op, err := svc.Start(ctx, 7)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	done := waitOperation(t, svc, op.ID)
	if done.Phase != PhaseFailed || done.Error != "container_not_found" {
		t.Fatalf("operation = %+v, want failed container_not_found", done)
	}
	calls := fake.snapshotCalls()
	if hasCall(calls, "ensure_image") || hasCall(calls, "ensure_network") ||
		hasCall(calls, "ensure_volume:7") || hasCall(calls, "create_container:7") {
		t.Errorf("legacy start recreated a container, calls = %v", calls)
	}

	fake.seedContainer(7, docker.ServerContainer{
		ID: "legacy-container", State: "exited", ConfigHash: "legacy",
		CPULimitCores: 1, MemoryLimitBytes: 512 << 20,
	})
	op, err = svc.Start(ctx, 7)
	if err != nil {
		t.Fatalf("Start() with existing legacy container error = %v", err)
	}
	if done := waitOperation(t, svc, op.ID); done.Phase != PhaseDone {
		t.Fatalf("operation = %+v", done)
	}
	container, _ := fake.container(7)
	if container.State != "running" {
		t.Errorf("legacy container state = %q, want running", container.State)
	}
	if hasCall(fake.snapshotCalls(), "create_container:7") {
		t.Error("legacy start created a container")
	}
}

func TestStartRejectsInsufficientCapacity(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	cfg := testConfig("Big", 25570)
	cpu := 3.6
	cfg.CPULimitCores = &cpu
	cfg.MemoryLimitBytes = nil
	created, err := store.Create(ctx, cfg)
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	fake := newFakeDocker()
	fake.hostInfo = docker.HostInfo{CPUCount: 4}
	fake.setManaged(docker.ManagedContainer{
		ServerID: 99, State: "running", CPULimitCores: 0.5,
	})
	svc := NewService(ctx, store, fake, nil, nil)

	op, err := svc.Start(ctx, created.ID)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	done := waitOperation(t, svc, op.ID)
	if done.Phase != PhaseFailed || done.Error != "insufficient_capacity" {
		t.Fatalf("operation = %+v, want failed insufficient_capacity", done)
	}
	if hasCall(fake.snapshotCalls(), "ensure_image") {
		t.Errorf("start pulled image despite insufficient capacity: %v", fake.snapshotCalls())
	}
	if _, ok := fake.container(created.ID); ok {
		t.Error("start created a container despite insufficient capacity")
	}
}

func TestRestartExcludesOwnReservation(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	cfg := testConfig("Big", 25570)
	cpu := 3.6
	cfg.CPULimitCores = &cpu
	cfg.MemoryLimitBytes = nil
	created, err := store.Create(ctx, cfg)
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	fake := newFakeDocker()
	fake.hostInfo = docker.HostInfo{CPUCount: 4}
	seedMatchingContainer(fake, created, "running")
	// Keep reporting the target's own running reservation to verify exclusion.
	fake.setManaged(docker.ManagedContainer{
		ServerID: created.ID, State: "running", CPULimitCores: cpu,
	})
	svc := NewService(ctx, store, fake, nil, nil)

	op, err := svc.Restart(ctx, created.ID)
	if err != nil {
		t.Fatalf("Restart() error = %v", err)
	}
	done := waitOperation(t, svc, op.ID)
	if done.Type != OperationRestart || done.Phase != PhaseDone {
		t.Fatalf("operation = %+v, want done restart", done)
	}
	calls := fake.snapshotCalls()
	stopIndex := callIndex(calls, fmt.Sprintf("stop:%d", created.ID))
	startIndex := callIndex(calls, fmt.Sprintf("start:%d", created.ID))
	if stopIndex < 0 || startIndex <= stopIndex {
		t.Errorf("calls = %v, want stop before start", calls)
	}
	container, _ := fake.container(created.ID)
	if container.State != "running" {
		t.Errorf("container state = %q, want running", container.State)
	}
}

func TestStopAndRestart(t *testing.T) {
	ctx := context.Background()

	t.Run("stop running and already stopped", func(t *testing.T) {
		store := testStore(t)
		created, err := store.Create(ctx, testConfig("Survival", 25570))
		if err != nil {
			t.Fatalf("store.Create() error = %v", err)
		}
		fake := newFakeDocker()
		seedMatchingContainer(fake, created, "running")
		svc := NewService(ctx, store, fake, nil, nil)

		op, err := svc.Stop(ctx, created.ID)
		if err != nil {
			t.Fatalf("Stop() error = %v", err)
		}
		if done := waitOperation(t, svc, op.ID); done.Type != OperationStop || done.Phase != PhaseDone {
			t.Fatalf("operation = %+v", done)
		}
		container, _ := fake.container(created.ID)
		if container.State != "exited" {
			t.Errorf("state = %q, want exited", container.State)
		}
		op, err = svc.Stop(ctx, created.ID)
		if err != nil {
			t.Fatalf("second Stop() error = %v", err)
		}
		if done := waitOperation(t, svc, op.ID); done.Phase != PhaseDone {
			t.Fatalf("second operation = %+v", done)
		}
		if count := callCount(fake.snapshotCalls(), fmt.Sprintf("stop:%d", created.ID)); count != 1 {
			t.Errorf("stop calls = %d, want 1", count)
		}
	})

	t.Run("stop missing container fails", func(t *testing.T) {
		store := testStore(t)
		created, err := store.Create(ctx, testConfig("Missing", 25570))
		if err != nil {
			t.Fatalf("store.Create() error = %v", err)
		}
		svc := NewService(ctx, store, newFakeDocker(), nil, nil)
		op, err := svc.Stop(ctx, created.ID)
		if err != nil {
			t.Fatalf("Stop() error = %v", err)
		}
		done := waitOperation(t, svc, op.ID)
		if done.Phase != PhaseFailed || done.Error != "container_not_found" {
			t.Fatalf("operation = %+v, want failed container_not_found", done)
		}
	})

	t.Run("restart recreates missing configured container", func(t *testing.T) {
		store := testStore(t)
		created, err := store.Create(ctx, testConfig("Restart", 25570))
		if err != nil {
			t.Fatalf("store.Create() error = %v", err)
		}
		fake := newFakeDocker()
		svc := NewService(ctx, store, fake, nil, nil)
		op, err := svc.Restart(ctx, created.ID)
		if err != nil {
			t.Fatalf("Restart() error = %v", err)
		}
		if done := waitOperation(t, svc, op.ID); done.Phase != PhaseDone {
			t.Fatalf("operation = %+v", done)
		}
		calls := fake.snapshotCalls()
		if !hasCall(calls, fmt.Sprintf("create_container:%d", created.ID)) ||
			!hasCall(calls, fmt.Sprintf("start:%d", created.ID)) {
			t.Errorf("calls = %v, want create and start", calls)
		}
	})
}

func TestOperationPhasesAndSingleFlight(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	created, err := store.Create(ctx, testConfig("Survival", 25570))
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	fake := newFakeDocker()
	gate := make(chan struct{})
	fake.imageStarted = make(chan struct{})
	fake.imageGate = gate
	var once sync.Once
	closeGate := func() { once.Do(func() { close(gate) }) }
	defer closeGate()
	svc := NewService(ctx, store, fake, nil, nil)

	op, err := svc.Start(ctx, created.ID)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	select {
	case <-fake.imageStarted:
	case <-time.After(time.Second):
		t.Fatal("operation did not reach image pull")
	}
	current, err := svc.GetOperation(op.ID)
	if err != nil {
		t.Fatalf("GetOperation() error = %v", err)
	}
	if current.Phase != PhasePullingImage {
		t.Fatalf("phase = %q, want %q", current.Phase, PhasePullingImage)
	}

	if _, err := svc.Start(ctx, created.ID); !errors.Is(err, ErrOperationInProgress) {
		t.Errorf("second Start() error = %v, want ErrOperationInProgress", err)
	}
	if _, err := svc.Update(ctx, created.ID, inputFromConfig(testConfig("Survival", 25570))); !errors.Is(err, ErrOperationInProgress) {
		t.Errorf("Update() error = %v, want ErrOperationInProgress", err)
	}
	if _, err := svc.Delete(ctx, created.ID, false, "Survival"); !errors.Is(err, ErrOperationInProgress) {
		t.Errorf("Delete() error = %v, want ErrOperationInProgress", err)
	}
	if _, err := svc.Stop(ctx, created.ID); !errors.Is(err, ErrOperationInProgress) {
		t.Errorf("Stop() error = %v, want ErrOperationInProgress", err)
	}

	closeGate()
	if done := waitOperation(t, svc, op.ID); done.Phase != PhaseDone {
		t.Fatalf("operation = %+v, want done", done)
	}
	if _, err := svc.GetOperation(99999); !errors.Is(err, ErrOperationNotFound) {
		t.Errorf("GetOperation(unknown) error = %v, want ErrOperationNotFound", err)
	}
}

func TestOperationRetentionPrunesOldTerminalOperations(t *testing.T) {
	svc := NewService(context.Background(), nil, nil, nil, nil)
	for id := int64(1); id <= maxRetainedOperations; id++ {
		svc.ops[id] = Operation{ID: id, Type: OperationStart, ServerID: id, Phase: PhaseDone}
	}
	svc.nextOpID = maxRetainedOperations
	op := svc.startReservedOperation(maxRetainedOperations+1, OperationStart)
	if _, err := svc.GetOperation(1); !errors.Is(err, ErrOperationNotFound) {
		t.Errorf("oldest operation error = %v, want ErrOperationNotFound", err)
	}
	if _, err := svc.GetOperation(op.ID); err != nil {
		t.Errorf("new operation error = %v", err)
	}
	if len(svc.ops) != maxRetainedOperations {
		t.Errorf("retained operations = %d, want %d", len(svc.ops), maxRetainedOperations)
	}
}
