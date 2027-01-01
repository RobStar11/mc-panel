package servers

import "errors"

var (
	ErrNotFound             = errors.New("server not found")
	ErrNameTaken            = errors.New("server name already exists")
	ErrPortInUse            = errors.New("host port already in use")
	ErrInvalidName          = errors.New("invalid server name")
	ErrInvalidType          = errors.New("invalid server type")
	ErrInvalidVersion       = errors.New("invalid server version")
	ErrInvalidPorts         = errors.New("invalid server ports")
	ErrInvalidLimits        = errors.New("invalid resource limits")
	ErrInvalidEnv           = errors.New("invalid environment variable")
	ErrReservedEnv          = errors.New("reserved environment variable")
	ErrEULARequired         = errors.New("eula acceptance required")
	ErrServerRunning        = errors.New("server is running")
	ErrServerNotRunning     = errors.New("server not running")
	ErrConfigRequired       = errors.New("server configuration is required")
	ErrContainerNotFound    = errors.New("server container not found")
	ErrInsufficientCapacity = errors.New("insufficient capacity")
	ErrDockerUnavailable    = errors.New("docker unavailable")
	ErrDockerOperation      = errors.New("docker operation failed")
	ErrOperationInProgress  = errors.New("operation in progress")
	ErrOperationNotFound    = errors.New("operation not found")
	ErrNameConfirmation     = errors.New("server name confirmation mismatch")
	ErrInvalidLogOptions    = errors.New("invalid log options")
	ErrInvalidCommand       = errors.New("invalid command")
	ErrConsoleUnavailable   = errors.New("console unavailable")
	ErrInvalidModeration    = errors.New("invalid moderation action")
	ErrPlayerUnknown        = errors.New("player could not be resolved")
	ErrInvalidFileRequest   = errors.New("invalid file request")
	ErrFileNotFound         = errors.New("server file not found")
	ErrFileChanged          = errors.New("server file changed")
	ErrFileTooLarge         = errors.New("server file too large")
	ErrBinaryFile           = errors.New("server file is binary")
)

// Port is one distinct host-to-container port mapping.
type Port struct {
	ContainerPort int    `db:"container_port" json:"containerPort"`
	Protocol      string `db:"protocol" json:"protocol"`
	HostPort      int    `db:"host_port" json:"hostPort"`
}

// Input is an untrusted server definition submitted by a client.
type Input struct {
	Name              string
	Type              string
	Version           string
	EULA              bool
	Ports             []Port
	CPULimitCores     *float64
	MemoryLimitBytes  *int64
	StorageLimitBytes *int64
	Env               map[string]string
}

// Config is a validated server definition.
type Config struct {
	Name              string
	Type              string
	Version           string
	Ports             []Port
	CPULimitCores     *float64
	MemoryLimitBytes  *int64
	StorageLimitBytes *int64
	Env               map[string]string
}

// Server is a stored server definition. Configured is false for legacy M2
// rows that only have an id and name.
type Server struct {
	ID                int64             `json:"id"`
	Name              string            `json:"name"`
	Configured        bool              `json:"configured"`
	Type              string            `json:"type"`
	Version           string            `json:"version"`
	EULAAccepted      bool              `json:"eulaAccepted"`
	Ports             []Port            `json:"ports"`
	CPULimitCores     *float64          `json:"cpuLimitCores"`
	MemoryLimitBytes  *int64            `json:"memoryLimitBytes"`
	StorageLimitBytes *int64            `json:"storageLimitBytes"`
	Env               map[string]string `json:"env"`
}
