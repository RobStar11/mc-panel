package docker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"
	"github.com/moby/moby/client"
)

const (
	MinecraftImage      = "itzg/minecraft-server:latest"
	MinecraftNetwork    = "mc-panel"
	MinecraftDataTarget = "/data"
	StopTimeoutSeconds  = 75
	LabelConfigHash     = "mc-panel.config-hash"
	ConsolePipeEnv      = "CREATE_CONSOLE_IN_PIPE"
	ConsoleCommandPath  = "/usr/local/bin/mc-send-to-console"
	serverNamePrefix    = "mc-panel-"
	serverVolumePrefix  = "mc-panel-data-"
	memoryPercent       = 80
	mebibyte            = int64(1024 * 1024)
)

var (
	// ErrContainerNotFound is returned when a server has no managed container.
	ErrContainerNotFound = errors.New("server container not found")
)

// PortMapping is one container-to-host port mapping.
type PortMapping struct {
	ContainerPort int    `json:"containerPort"`
	Protocol      string `json:"protocol"`
	HostPort      int    `json:"hostPort"`
}

// ServerContainerSpec is the container-affecting server configuration.
type ServerContainerSpec struct {
	ServerID         int64
	Type             string
	Version          string
	Ports            []PortMapping
	CPULimitCores    *float64
	MemoryLimitBytes *int64
	Env              map[string]string
}

// ServerContainer describes an inspected panel-owned server container.
type ServerContainer struct {
	ID               string
	State            string
	ConfigHash       string
	CPULimitCores    float64
	MemoryLimitBytes int64
}

// ServerContainerName returns the deterministic container name for a server.
func ServerContainerName(serverID int64) string {
	return serverNamePrefix + strconv.FormatInt(serverID, 10)
}

// ServerVolumeName returns the deterministic data volume name for a server.
func ServerVolumeName(serverID int64) string {
	return serverVolumePrefix + strconv.FormatInt(serverID, 10)
}

// ContainerConfigHash hashes the image, environment, ports, and container
// limits. Display name and storage limit are intentionally excluded.
func ContainerConfigHash(spec ServerContainerSpec) string {
	ports := sortedPorts(spec.Ports)
	nanoCPUs, memory := resourceLimits(spec)
	payload := struct {
		Image      string        `json:"image"`
		Env        []string      `json:"env"`
		Ports      []PortMapping `json:"ports"`
		NanoCPUs   int64         `json:"nanoCpus"`
		Memory     int64         `json:"memory"`
		MemorySwap int64         `json:"memorySwap"`
	}{
		Image:      MinecraftImage,
		Env:        containerEnv(spec),
		Ports:      ports,
		NanoCPUs:   nanoCPUs,
		Memory:     memory,
		MemorySwap: memory,
	}
	data, _ := json.Marshal(payload)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// EnsureImage inspects the image and pulls it when it is not present locally.
func (c *Client) EnsureImage(ctx context.Context, image string) error {
	if image == "" {
		image = MinecraftImage
	}
	if _, err := c.api.ImageInspect(ctx, image); err == nil {
		return nil
	} else if !errdefs.IsNotFound(err) {
		return fmt.Errorf("inspect image %q: %w", image, err)
	}

	response, err := c.api.ImagePull(ctx, image, client.ImagePullOptions{})
	if err != nil {
		return fmt.Errorf("pull image %q: %w", image, err)
	}
	if err := response.Wait(ctx); err != nil {
		return fmt.Errorf("wait for image %q: %w", image, err)
	}
	return nil
}

// EnsureNetwork creates the shared bridge network when it is missing.
func (c *Client) EnsureNetwork(ctx context.Context, name string) error {
	if name == "" {
		name = MinecraftNetwork
	}
	if _, err := c.api.NetworkInspect(ctx, name, client.NetworkInspectOptions{}); err == nil {
		return nil
	} else if !errdefs.IsNotFound(err) {
		return fmt.Errorf("inspect network %q: %w", name, err)
	}

	if _, err := c.api.NetworkCreate(ctx, name, client.NetworkCreateOptions{Driver: "bridge"}); err != nil {
		if _, inspectErr := c.api.NetworkInspect(ctx, name, client.NetworkInspectOptions{}); inspectErr != nil {
			return fmt.Errorf("create network %q: %w", name, err)
		}
	}
	return nil
}

// EnsureVolume verifies or creates the deterministic data volume for a server.
// created is true only when this call created the volume.
func (c *Client) EnsureVolume(ctx context.Context, serverID int64) (created bool, err error) {
	name := ServerVolumeName(serverID)
	result, err := c.api.VolumeInspect(ctx, name, client.VolumeInspectOptions{})
	if err == nil {
		if err := verifyVolumeOwnership(result.Volume, serverID); err != nil {
			return false, err
		}
		return false, nil
	}
	if !errdefs.IsNotFound(err) {
		return false, fmt.Errorf("inspect volume %q: %w", name, err)
	}

	_, createErr := c.api.VolumeCreate(ctx, client.VolumeCreateOptions{
		Name: name,
		Labels: map[string]string{
			LabelManaged:  managedLabelValue,
			LabelServerID: strconv.FormatInt(serverID, 10),
		},
	})
	if createErr == nil {
		return true, nil
	}
	result, inspectErr := c.api.VolumeInspect(ctx, name, client.VolumeInspectOptions{})
	if inspectErr == nil {
		if err := verifyVolumeOwnership(result.Volume, serverID); err != nil {
			return false, err
		}
		return false, nil
	}
	return false, fmt.Errorf("create volume %q: %w", name, createErr)
}

// RemoveServerVolume removes the server's data volume when present. It is
// idempotent for a missing volume and rejects unowned or mismatched volumes.
func (c *Client) RemoveServerVolume(ctx context.Context, serverID int64) error {
	name := ServerVolumeName(serverID)
	result, err := c.api.VolumeInspect(ctx, name, client.VolumeInspectOptions{})
	if err != nil {
		if errdefs.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("inspect volume %q: %w", name, err)
	}
	if err := verifyVolumeOwnership(result.Volume, serverID); err != nil {
		return err
	}
	if _, err := c.api.VolumeRemove(ctx, name, client.VolumeRemoveOptions{}); err != nil && !errdefs.IsNotFound(err) {
		return fmt.Errorf("remove volume %q: %w", name, err)
	}
	return nil
}

// VolumeUsage returns usable local-volume sizes for panel volumes.
func (c *Client) VolumeUsage(ctx context.Context) (map[string]int64, error) {
	result, err := c.api.DiskUsage(ctx, client.DiskUsageOptions{Volumes: true, Verbose: true})
	if err != nil {
		return nil, fmt.Errorf("docker volume usage: %w", err)
	}
	usage := make(map[string]int64)
	for _, item := range result.Volumes.Items {
		if !strings.HasPrefix(item.Name, serverVolumePrefix) || item.Driver != "local" ||
			item.UsageData == nil || item.UsageData.Size < 0 {
			continue
		}
		usage[item.Name] = item.UsageData.Size
	}
	return usage, nil
}

// InspectServerContainer inspects the deterministic container and verifies
// both panel ownership labels and the server ID match.
func (c *Client) InspectServerContainer(ctx context.Context, serverID int64) (ServerContainer, error) {
	inspect, err := c.inspectServerContainer(ctx, serverID)
	if err != nil {
		return ServerContainer{}, err
	}

	state := ""
	if inspect.State != nil {
		state = string(inspect.State.Status)
	}
	var cpuLimit float64
	var memoryLimit int64
	if inspect.HostConfig != nil {
		if inspect.HostConfig.Resources.NanoCPUs > 0 {
			cpuLimit = float64(inspect.HostConfig.Resources.NanoCPUs) / 1e9
		}
		if inspect.HostConfig.Resources.Memory > 0 {
			memoryLimit = inspect.HostConfig.Resources.Memory
		}
	}
	return ServerContainer{
		ID:               inspect.ID,
		State:            state,
		ConfigHash:       inspect.Config.Labels[LabelConfigHash],
		CPULimitCores:    cpuLimit,
		MemoryLimitBytes: memoryLimit,
	}, nil
}

func (c *Client) inspectServerContainer(ctx context.Context, serverID int64) (container.InspectResponse, error) {
	inspect, err := c.InspectOwnedContainer(ctx, ServerContainerName(serverID))
	if err != nil {
		if errors.Is(err, ErrNotOwned) {
			return container.InspectResponse{}, err
		}
		if errdefs.IsNotFound(err) {
			return container.InspectResponse{}, ErrContainerNotFound
		}
		return container.InspectResponse{}, fmt.Errorf("inspect server %d container: %w", serverID, err)
	}
	if inspect.Config == nil || inspect.Config.Labels == nil ||
		inspect.Config.Labels[LabelServerID] != strconv.FormatInt(serverID, 10) {
		return container.InspectResponse{}, fmt.Errorf("%w: container %s has a different server id", ErrNotOwned, inspect.ID)
	}
	return inspect, nil
}

// CreateServerContainer creates the stopped managed container for a server.
func (c *Client) CreateServerContainer(ctx context.Context, spec ServerContainerSpec) (string, error) {
	config, hostConfig, networkConfig, err := containerConfiguration(spec)
	if err != nil {
		return "", err
	}
	result, err := c.api.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name:             ServerContainerName(spec.ServerID),
		Config:           config,
		HostConfig:       hostConfig,
		NetworkingConfig: networkConfig,
	})
	if err != nil {
		return "", fmt.Errorf("create container for server %d: %w", spec.ServerID, err)
	}
	return result.ID, nil
}

// StartServerContainer starts a managed server container.
func (c *Client) StartServerContainer(ctx context.Context, serverID int64) error {
	info, err := c.InspectServerContainer(ctx, serverID)
	if err != nil {
		return err
	}
	if _, err := c.api.ContainerStart(ctx, info.ID, client.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("start container for server %d: %w", serverID, err)
	}
	return nil
}

// StopServerContainer stops a managed server container with the 75-second timeout.
func (c *Client) StopServerContainer(ctx context.Context, serverID int64) error {
	info, err := c.InspectServerContainer(ctx, serverID)
	if err != nil {
		return err
	}
	timeout := StopTimeoutSeconds
	if _, err := c.api.ContainerStop(ctx, info.ID, client.ContainerStopOptions{Timeout: &timeout}); err != nil {
		if errdefs.IsNotFound(err) {
			return ErrContainerNotFound
		}
		return fmt.Errorf("stop container for server %d: %w", serverID, err)
	}
	return nil
}

// RemoveServerContainer stops a running container gracefully and removes it
// without removing its data volume.
func (c *Client) RemoveServerContainer(ctx context.Context, serverID int64) error {
	info, err := c.InspectServerContainer(ctx, serverID)
	if err != nil {
		return err
	}
	if info.State == string(container.StateRunning) || info.State == string(container.StateRestarting) {
		timeout := StopTimeoutSeconds
		if _, err := c.api.ContainerStop(ctx, info.ID, client.ContainerStopOptions{Timeout: &timeout}); err != nil && !errdefs.IsNotFound(err) {
			return fmt.Errorf("stop container for server %d before removal: %w", serverID, err)
		}
	}
	force := info.State == string(container.StatePaused)
	if _, err := c.api.ContainerRemove(ctx, info.ID, client.ContainerRemoveOptions{Force: force}); err != nil && !errdefs.IsNotFound(err) {
		return fmt.Errorf("remove container for server %d: %w", serverID, err)
	}
	return nil
}

func containerConfiguration(spec ServerContainerSpec) (*container.Config, *container.HostConfig, *network.NetworkingConfig, error) {
	ports := sortedPorts(spec.Ports)
	exposed := make(network.PortSet, len(ports))
	bindings := make(network.PortMap, len(ports))
	for _, mapping := range ports {
		port, err := network.ParsePort(strconv.Itoa(mapping.ContainerPort) + "/" + mapping.Protocol)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("parse container port %d/%s: %w", mapping.ContainerPort, mapping.Protocol, err)
		}
		exposed[port] = struct{}{}
		bindings[port] = []network.PortBinding{{HostPort: strconv.Itoa(mapping.HostPort)}}
	}

	nanoCPUs, memory := resourceLimits(spec)
	stopTimeout := StopTimeoutSeconds
	config := &container.Config{
		Image:        MinecraftImage,
		Env:          containerEnv(spec),
		ExposedPorts: exposed,
		Labels: map[string]string{
			LabelManaged:    managedLabelValue,
			LabelServerID:   strconv.FormatInt(spec.ServerID, 10),
			LabelConfigHash: ContainerConfigHash(spec),
		},
		StopTimeout: &stopTimeout,
	}
	hostConfig := &container.HostConfig{
		NetworkMode:  container.NetworkMode(MinecraftNetwork),
		PortBindings: bindings,
		Binds:        []string{ServerVolumeName(spec.ServerID) + ":" + MinecraftDataTarget},
		Resources: container.Resources{
			NanoCPUs:   nanoCPUs,
			Memory:     memory,
			MemorySwap: memory,
		},
	}
	networkConfig := &network.NetworkingConfig{
		EndpointsConfig: map[string]*network.EndpointSettings{
			MinecraftNetwork: {},
		},
	}
	return config, hostConfig, networkConfig, nil
}

func containerEnv(spec ServerContainerSpec) []string {
	env := []string{
		"EULA=TRUE",
		"TYPE=" + spec.Type,
		"VERSION=" + spec.Version,
	}
	if spec.MemoryLimitBytes != nil && *spec.MemoryLimitBytes > 0 {
		memoryMiB := (*spec.MemoryLimitBytes * memoryPercent / 100) / mebibyte
		if memoryMiB < 1 {
			memoryMiB = 1
		}
		env = append(env, "MEMORY="+strconv.FormatInt(memoryMiB, 10)+"M")
	}
	env = append(env, "SERVER_PORT=25565", ConsolePipeEnv+"=true")

	keys := make([]string, 0, len(spec.Env))
	for key := range spec.Env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		env = append(env, key+"="+spec.Env[key])
	}
	return env
}

func resourceLimits(spec ServerContainerSpec) (nanoCPUs int64, memory int64) {
	if spec.CPULimitCores != nil && *spec.CPULimitCores > 0 {
		nanoCPUs = int64(math.Round(*spec.CPULimitCores * 1e9))
	}
	if spec.MemoryLimitBytes != nil && *spec.MemoryLimitBytes > 0 {
		memory = *spec.MemoryLimitBytes
	}
	return nanoCPUs, memory
}

func sortedPorts(ports []PortMapping) []PortMapping {
	sorted := make([]PortMapping, len(ports))
	copy(sorted, ports)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].ContainerPort != sorted[j].ContainerPort {
			return sorted[i].ContainerPort < sorted[j].ContainerPort
		}
		if sorted[i].Protocol != sorted[j].Protocol {
			return sorted[i].Protocol < sorted[j].Protocol
		}
		return sorted[i].HostPort < sorted[j].HostPort
	})
	return sorted
}

func verifyVolumeOwnership(item volume.Volume, serverID int64) error {
	expectedName := ServerVolumeName(serverID)
	if item.Name != expectedName {
		return fmt.Errorf("%w: volume %q does not match server %d", ErrNotOwned, item.Name, serverID)
	}
	managed, hasManaged := item.Labels[LabelManaged]
	labelServerID, hasServerID := item.Labels[LabelServerID]
	if !hasManaged && !hasServerID {
		// Legacy auto-created volumes may predate panel labels; the exact
		// panel-owned name is still required.
		return nil
	}
	if managed != managedLabelValue || labelServerID != strconv.FormatInt(serverID, 10) {
		return fmt.Errorf("%w: volume %q has mismatched ownership labels", ErrNotOwned, item.Name)
	}
	return nil
}
