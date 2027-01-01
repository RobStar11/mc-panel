package servers

import (
	"errors"

	"github.com/RobStar11/mc-panel/internal/docker"
)

// ErrorCode maps an error to a stable machine-readable code for the API.
func ErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrInvalidName):
		return "invalid_name"
	case errors.Is(err, ErrInvalidType):
		return "invalid_type"
	case errors.Is(err, ErrInvalidVersion):
		return "invalid_version"
	case errors.Is(err, ErrInvalidPorts):
		return "invalid_ports"
	case errors.Is(err, ErrInvalidLimits):
		return "invalid_limits"
	case errors.Is(err, ErrInvalidEnv):
		return "invalid_env"
	case errors.Is(err, ErrReservedEnv):
		return "reserved_env"
	case errors.Is(err, ErrEULARequired):
		return "eula_required"
	case errors.Is(err, ErrNameTaken):
		return "name_taken"
	case errors.Is(err, ErrPortInUse):
		return "port_in_use"
	case errors.Is(err, ErrServerRunning):
		return "server_running"
	case errors.Is(err, ErrServerNotRunning):
		return "server_not_running"
	case errors.Is(err, ErrConfigRequired):
		return "config_required"
	case errors.Is(err, ErrInsufficientCapacity):
		return "insufficient_capacity"
	case errors.Is(err, ErrDockerUnavailable):
		return "docker_unavailable"
	case errors.Is(err, ErrOperationInProgress):
		return "operation_in_progress"
	case errors.Is(err, ErrOperationNotFound):
		return "operation_not_found"
	case errors.Is(err, ErrNameConfirmation):
		return "name_confirmation_mismatch"
	case errors.Is(err, ErrInvalidLogOptions):
		return "invalid_request"
	case errors.Is(err, ErrInvalidCommand):
		return "invalid_command"
	case errors.Is(err, ErrConsoleUnavailable):
		return "console_unavailable"
	case errors.Is(err, ErrInvalidModeration):
		return "invalid_moderation"
	case errors.Is(err, ErrPlayerUnknown):
		return "player_unknown"
	case errors.Is(err, ErrInvalidFileRequest), errors.Is(err, docker.ErrInvalidServerFilePath):
		return "invalid_file_request"
	case errors.Is(err, ErrFileNotFound), errors.Is(err, docker.ErrServerFileNotFound):
		return "file_not_found"
	case errors.Is(err, ErrFileChanged):
		return "file_changed"
	case errors.Is(err, ErrFileTooLarge), errors.Is(err, docker.ErrServerFileTooLarge):
		return "file_too_large"
	case errors.Is(err, ErrBinaryFile):
		return "binary_file"
	case errors.Is(err, docker.ErrServerSymlink):
		return "symlink_not_allowed"
	case errors.Is(err, ErrContainerNotFound), errors.Is(err, docker.ErrContainerNotFound):
		return "container_not_found"
	case errors.Is(err, docker.ErrNotOwned):
		return "not_owned"
	case errors.Is(err, ErrDockerOperation):
		return "docker_error"
	case errors.Is(err, ErrNotFound):
		return "not_found"
	default:
		return "internal_error"
	}
}
