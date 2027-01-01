package servers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/RobStar11/mc-panel/internal/docker"
)

const (
	capacityMarginPercent = 10
	cleanupTimeout        = 15 * time.Second
)

// Docker is the Docker Engine surface the server service needs.
type Docker interface {
	EnsureImage(ctx context.Context, image string) error
	EnsureNetwork(ctx context.Context, name string) error
	EnsureVolume(ctx context.Context, serverID int64) (created bool, err error)
	RemoveServerVolume(ctx context.Context, serverID int64) error
	InspectServerContainer(ctx context.Context, serverID int64) (docker.ServerContainer, error)
	CreateServerContainer(ctx context.Context, spec docker.ServerContainerSpec) (string, error)
	StartServerContainer(ctx context.Context, serverID int64) error
	StopServerContainer(ctx context.Context, serverID int64) error
	RemoveServerContainer(ctx context.Context, serverID int64) error
	HostInfo(ctx context.Context) (docker.HostInfo, error)
	ListManagedContainers(ctx context.Context) ([]docker.ManagedContainer, error)
	OpenServerLogs(ctx context.Context, serverID int64, opts docker.LogOptions) (docker.LogStream, error)
	SendServerCommand(ctx context.Context, serverID int64, command string) error
	ReadServerFile(ctx context.Context, serverID int64, path string) ([]byte, error)
	WriteServerFile(ctx context.Context, serverID int64, path string, content []byte) error
	ListServerDir(ctx context.Context, serverID int64, relPath string) (docker.ServerDirListing, error)
	ReadServerFileAt(ctx context.Context, serverID int64, relPath string, maxBytes int64) ([]byte, error)
	WriteServerFileAt(ctx context.Context, serverID int64, relPath string, content []byte, maxBytes int64) error
}

// Refresher asks the dashboard monitor to reconcile after a mutation.
type Refresher interface {
	RequestRefresh()
}

// Service validates and applies server changes and runs async lifecycle
// operations against Docker.
type Service struct {
	store     *Store
	docker    Docker
	refresher Refresher
	logger    *slog.Logger
	ctx       context.Context

	playerDBBaseURL string

	capacityMu sync.Mutex

	mu       sync.Mutex
	ops      map[int64]Operation
	active   map[int64]int64
	nextOpID int64
}

// NewService builds a server service bound to the application context for
// background operations.
func NewService(ctx context.Context, store *Store, dockerClient Docker, refresher Refresher, logger *slog.Logger) *Service {
	if ctx == nil {
		ctx = context.Background()
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		store:     store,
		docker:    dockerClient,
		refresher: refresher,
		logger:    logger,
		ctx:       ctx,
		ops:       make(map[int64]Operation),
		active:    make(map[int64]int64),
	}
}

// ListServers returns all stored server definitions.
func (s *Service) ListServers(ctx context.Context) ([]Server, error) {
	return s.store.List(ctx)
}

// GetServer returns one stored server definition.
func (s *Service) GetServer(ctx context.Context, id int64) (Server, error) {
	return s.store.Get(ctx, id)
}

// Create validates a new server, reserves capacity, stores its definition,
// and starts the container provisioning operation.
func (s *Service) Create(ctx context.Context, input Input) (Operation, error) {
	cfg, err := ValidateInput(input)
	if err != nil {
		return Operation{}, err
	}
	if s.docker == nil {
		return Operation{}, ErrDockerUnavailable
	}
	s.capacityMu.Lock()
	err = s.checkCapacityLocked(ctx, cfg.CPULimitCores, cfg.MemoryLimitBytes, 0)
	s.capacityMu.Unlock()
	if err != nil {
		return Operation{}, err
	}

	server, err := s.store.Create(ctx, cfg)
	if err != nil {
		return Operation{}, err
	}
	if err := s.reserveServer(server.ID); err != nil {
		_ = s.store.Delete(ctx, server.ID)
		return Operation{}, err
	}
	op := s.startReservedOperation(server.ID, OperationCreate)
	go func() {
		err := s.createServer(s.ctx, op.ID, server)
		s.completeOperation(op.ID, server.ID, err)
	}()
	return op, nil
}

// Update validates and stores a server definition. Container-affecting
// changes require the server container to be stopped.
func (s *Service) Update(ctx context.Context, id int64, input Input) (Server, error) {
	cfg, err := ValidateInput(input)
	if err != nil {
		return Server{}, err
	}
	if err := s.reserveServer(id); err != nil {
		return Server{}, err
	}
	defer s.releaseServer(id)

	existing, err := s.store.Get(ctx, id)
	if err != nil {
		return Server{}, err
	}
	if containerConfigChanged(existing, cfg) {
		if s.docker == nil {
			return Server{}, ErrDockerUnavailable
		}
		info, err := s.docker.InspectServerContainer(ctx, id)
		switch {
		case err == nil:
			if containerActive(info.State) {
				return Server{}, ErrServerRunning
			}
		case errors.Is(err, docker.ErrContainerNotFound):
		default:
			return Server{}, dockerOpError(err)
		}
	}

	updated, err := s.store.Update(ctx, id, cfg)
	if err != nil {
		return Server{}, err
	}
	if s.refresher != nil {
		s.refresher.RequestRefresh()
	}
	return updated, nil
}

// Delete removes a server container, optionally its data volume, and its row.
func (s *Service) Delete(ctx context.Context, id int64, deleteVolume bool, confirm string) (Operation, error) {
	if err := s.reserveServer(id); err != nil {
		return Operation{}, err
	}
	server, err := s.store.Get(ctx, id)
	if err != nil {
		s.releaseServer(id)
		return Operation{}, err
	}
	if confirm != server.Name {
		s.releaseServer(id)
		return Operation{}, ErrNameConfirmation
	}
	if s.docker == nil {
		s.releaseServer(id)
		return Operation{}, ErrDockerUnavailable
	}
	op := s.startReservedOperation(id, OperationDelete)
	go func() {
		err := s.deleteServer(s.ctx, op.ID, server.ID, deleteVolume)
		s.completeOperation(op.ID, server.ID, err)
	}()
	return op, nil
}

// Start starts the server, recreating a missing or outdated container for
// configured servers.
func (s *Service) Start(ctx context.Context, id int64) (Operation, error) {
	op, server, err := s.beginServerOperation(ctx, id, OperationStart)
	if err != nil {
		return Operation{}, err
	}
	go func() {
		err := s.startServer(s.ctx, op.ID, server)
		s.completeOperation(op.ID, server.ID, err)
	}()
	return op, nil
}

// Stop stops the server container.
func (s *Service) Stop(ctx context.Context, id int64) (Operation, error) {
	op, server, err := s.beginServerOperation(ctx, id, OperationStop)
	if err != nil {
		return Operation{}, err
	}
	go func() {
		err := s.stopServer(s.ctx, op.ID, server)
		s.completeOperation(op.ID, server.ID, err)
	}()
	return op, nil
}

// Restart stops then starts the server container.
func (s *Service) Restart(ctx context.Context, id int64) (Operation, error) {
	op, server, err := s.beginServerOperation(ctx, id, OperationRestart)
	if err != nil {
		return Operation{}, err
	}
	go func() {
		err := s.restartServer(s.ctx, op.ID, server)
		s.completeOperation(op.ID, server.ID, err)
	}()
	return op, nil
}

func (s *Service) beginServerOperation(ctx context.Context, id int64, opType string) (Operation, Server, error) {
	if err := s.reserveServer(id); err != nil {
		return Operation{}, Server{}, err
	}
	server, err := s.store.Get(ctx, id)
	if err != nil {
		s.releaseServer(id)
		return Operation{}, Server{}, err
	}
	if s.docker == nil {
		s.releaseServer(id)
		return Operation{}, Server{}, ErrDockerUnavailable
	}
	op := s.startReservedOperation(id, opType)
	return op, server, nil
}

func (s *Service) createServer(ctx context.Context, opID int64, server Server) error {
	volumeCreated := false
	cleanup := func(cause error) error {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
		defer cancel()
		if volumeCreated {
			if err := s.docker.RemoveServerVolume(cleanupCtx, server.ID); err != nil {
				s.logger.Warn("create cleanup: remove server volume failed",
					"operation_id", opID, "server_id", server.ID, "error", err)
			}
		}
		if err := s.store.Delete(cleanupCtx, server.ID); err != nil && !errors.Is(err, ErrNotFound) {
			s.logger.Warn("create cleanup: delete server row failed",
				"operation_id", opID, "server_id", server.ID, "error", err)
		}
		return cause
	}

	s.setPhase(opID, PhasePullingImage)
	if err := s.docker.EnsureImage(ctx, docker.MinecraftImage); err != nil {
		return cleanup(dockerOpError(err))
	}
	s.setPhase(opID, PhaseEnsuringNetwork)
	if err := s.docker.EnsureNetwork(ctx, docker.MinecraftNetwork); err != nil {
		return cleanup(dockerOpError(err))
	}
	s.setPhase(opID, PhaseCreatingVolume)
	created, err := s.docker.EnsureVolume(ctx, server.ID)
	if err != nil {
		return cleanup(dockerOpError(err))
	}
	volumeCreated = created
	s.setPhase(opID, PhaseCreatingContainer)
	if _, err := s.docker.CreateServerContainer(ctx, containerSpec(server)); err != nil {
		return cleanup(dockerOpError(err))
	}
	return nil
}

func (s *Service) deleteServer(ctx context.Context, opID int64, serverID int64, deleteVolume bool) error {
	s.setPhase(opID, PhaseRemovingContainer)
	if err := s.docker.RemoveServerContainer(ctx, serverID); err != nil &&
		!errors.Is(err, docker.ErrContainerNotFound) {
		return dockerOpError(err)
	}
	if deleteVolume {
		s.setPhase(opID, PhaseRemovingVolume)
		if err := s.docker.RemoveServerVolume(ctx, serverID); err != nil {
			return dockerOpError(err)
		}
	}
	return s.store.Delete(ctx, serverID)
}

func (s *Service) stopServer(ctx context.Context, opID int64, server Server) error {
	info, err := s.docker.InspectServerContainer(ctx, server.ID)
	if err != nil {
		if errors.Is(err, docker.ErrContainerNotFound) {
			return ErrContainerNotFound
		}
		return dockerOpError(err)
	}
	if !containerActive(info.State) {
		return nil
	}
	s.setPhase(opID, PhaseStopping)
	if err := s.docker.StopServerContainer(ctx, server.ID); err != nil {
		if errors.Is(err, docker.ErrContainerNotFound) {
			return ErrContainerNotFound
		}
		return dockerOpError(err)
	}
	return nil
}

func (s *Service) restartServer(ctx context.Context, opID int64, server Server) error {
	info, err := s.docker.InspectServerContainer(ctx, server.ID)
	if err != nil && !errors.Is(err, docker.ErrContainerNotFound) {
		return dockerOpError(err)
	}
	if err == nil && containerActive(info.State) {
		s.setPhase(opID, PhaseStopping)
		if err := s.docker.StopServerContainer(ctx, server.ID); err != nil &&
			!errors.Is(err, docker.ErrContainerNotFound) {
			return dockerOpError(err)
		}
	}
	return s.startServer(ctx, opID, server)
}

func (s *Service) startServer(ctx context.Context, opID int64, server Server) error {
	if !server.Configured {
		return s.startLegacyServer(ctx, opID, server)
	}

	spec := containerSpec(server)
	desiredHash := docker.ContainerConfigHash(spec)
	info, err := s.docker.InspectServerContainer(ctx, server.ID)
	exists := err == nil
	if err != nil && !errors.Is(err, docker.ErrContainerNotFound) {
		return dockerOpError(err)
	}

	if exists && info.ConfigHash == desiredHash {
		if info.State == "running" {
			return nil
		}
		return s.startWithCapacityLock(ctx, opID, server.ID, server.CPULimitCores, server.MemoryLimitBytes, func() error {
			s.setPhase(opID, PhaseStarting)
			if err := s.docker.StartServerContainer(ctx, server.ID); err != nil {
				return dockerOpError(err)
			}
			return nil
		})
	}

	// Fail before pulling when capacity is already insufficient; recheck under
	// the capacity lock before replacing the container.
	s.capacityMu.Lock()
	err = s.checkCapacityLocked(ctx, server.CPULimitCores, server.MemoryLimitBytes, server.ID)
	s.capacityMu.Unlock()
	if err != nil {
		return err
	}

	s.setPhase(opID, PhasePullingImage)
	if err := s.docker.EnsureImage(ctx, docker.MinecraftImage); err != nil {
		return dockerOpError(err)
	}
	s.setPhase(opID, PhaseEnsuringNetwork)
	if err := s.docker.EnsureNetwork(ctx, docker.MinecraftNetwork); err != nil {
		return dockerOpError(err)
	}
	s.setPhase(opID, PhaseCreatingVolume)
	if _, err := s.docker.EnsureVolume(ctx, server.ID); err != nil {
		return dockerOpError(err)
	}

	return s.startWithCapacityLock(ctx, opID, server.ID, server.CPULimitCores, server.MemoryLimitBytes, func() error {
		if exists {
			if err := s.docker.RemoveServerContainer(ctx, server.ID); err != nil &&
				!errors.Is(err, docker.ErrContainerNotFound) {
				return dockerOpError(err)
			}
		}
		s.setPhase(opID, PhaseCreatingContainer)
		if _, err := s.docker.CreateServerContainer(ctx, spec); err != nil {
			return dockerOpError(err)
		}
		s.setPhase(opID, PhaseStarting)
		if err := s.docker.StartServerContainer(ctx, server.ID); err != nil {
			return dockerOpError(err)
		}
		return nil
	})
}

func (s *Service) startLegacyServer(ctx context.Context, opID int64, server Server) error {
	info, err := s.docker.InspectServerContainer(ctx, server.ID)
	if err != nil {
		if errors.Is(err, docker.ErrContainerNotFound) {
			return ErrContainerNotFound
		}
		return dockerOpError(err)
	}
	if info.State == "running" {
		return nil
	}
	var cpu *float64
	if info.CPULimitCores > 0 {
		value := info.CPULimitCores
		cpu = &value
	}
	var memory *int64
	if info.MemoryLimitBytes > 0 {
		value := info.MemoryLimitBytes
		memory = &value
	}
	return s.startWithCapacityLock(ctx, opID, server.ID, cpu, memory, func() error {
		s.setPhase(opID, PhaseStarting)
		if err := s.docker.StartServerContainer(ctx, server.ID); err != nil {
			if errors.Is(err, docker.ErrContainerNotFound) {
				return ErrContainerNotFound
			}
			return dockerOpError(err)
		}
		return nil
	})
}

func (s *Service) startWithCapacityLock(
	ctx context.Context,
	opID int64,
	serverID int64,
	cpu *float64,
	memory *int64,
	action func() error,
) error {
	s.capacityMu.Lock()
	defer s.capacityMu.Unlock()
	if err := s.checkCapacityLocked(ctx, cpu, memory, serverID); err != nil {
		return err
	}
	return action()
}

func (s *Service) checkCapacityLocked(ctx context.Context, cpu *float64, memory *int64, excludeServerID int64) error {
	if s.docker == nil {
		return ErrDockerUnavailable
	}
	info, err := s.docker.HostInfo(ctx)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrDockerUnavailable, err)
	}
	containers, err := s.docker.ListManagedContainers(ctx)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrDockerUnavailable, err)
	}

	if info.CPUCount > 0 {
		usable := float64(info.CPUCount) * float64(100-capacityMarginPercent) / 100
		var reserved float64
		for _, container := range containers {
			if container.ServerID == excludeServerID || container.State != "running" {
				continue
			}
			if container.CPULimitCores > 0 {
				reserved += container.CPULimitCores
			}
		}
		if cpu != nil && reserved+*cpu > usable+1e-9 {
			return ErrInsufficientCapacity
		}
	}
	if info.MemoryTotalBytes > 0 {
		usable := info.MemoryTotalBytes * (100 - capacityMarginPercent) / 100
		var reserved int64
		for _, container := range containers {
			if container.ServerID == excludeServerID || container.State != "running" {
				continue
			}
			if container.MemoryLimitBytes > 0 {
				reserved += container.MemoryLimitBytes
			}
		}
		if memory != nil && reserved+*memory > usable {
			return ErrInsufficientCapacity
		}
	}
	return nil
}

func containerConfigChanged(existing Server, cfg Config) bool {
	if !existing.Configured {
		return true
	}
	oldHash := docker.ContainerConfigHash(containerSpec(existing))
	newHash := docker.ContainerConfigHash(docker.ServerContainerSpec{
		ServerID:         existing.ID,
		Type:             cfg.Type,
		Version:          cfg.Version,
		Ports:            portMappings(cfg.Ports),
		CPULimitCores:    cfg.CPULimitCores,
		MemoryLimitBytes: cfg.MemoryLimitBytes,
		Env:              cfg.Env,
	})
	return oldHash != newHash
}

func containerSpec(server Server) docker.ServerContainerSpec {
	return docker.ServerContainerSpec{
		ServerID:         server.ID,
		Type:             server.Type,
		Version:          server.Version,
		Ports:            portMappings(server.Ports),
		CPULimitCores:    server.CPULimitCores,
		MemoryLimitBytes: server.MemoryLimitBytes,
		Env:              server.Env,
	}
}

func portMappings(ports []Port) []docker.PortMapping {
	mappings := make([]docker.PortMapping, len(ports))
	for i, port := range ports {
		mappings[i] = docker.PortMapping{
			ContainerPort: port.ContainerPort,
			Protocol:      port.Protocol,
			HostPort:      port.HostPort,
		}
	}
	return mappings
}

func containerActive(state string) bool {
	switch state {
	case "running", "restarting", "paused", "removing":
		return true
	default:
		return false
	}
}

func dockerOpError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, docker.ErrContainerNotFound) {
		return fmt.Errorf("%w: %w", ErrContainerNotFound, err)
	}
	if errors.Is(err, docker.ErrNotOwned) {
		return fmt.Errorf("%w: %w", docker.ErrNotOwned, err)
	}
	return fmt.Errorf("%w: %w", ErrDockerOperation, err)
}
