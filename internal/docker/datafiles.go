package docker

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/containerd/errdefs"
)

// MaxServerFileBytes caps a single server data file read or written through
// the Docker copy API (whitelist/ops/ban JSON files are a few kilobytes).
const MaxServerFileBytes = 1 << 20

var (
	// ErrServerFileNotFound is returned when the container has no such file.
	ErrServerFileNotFound = errors.New("server file not found")
	// ErrInvalidServerFilePath is returned for paths outside /data.
	ErrInvalidServerFilePath = errors.New("invalid server file path")
	// ErrServerFileTooLarge is returned when a file exceeds the size cap.
	ErrServerFileTooLarge = errors.New("server file too large")
)

// ReadServerFile reads one regular file directly under /data from the server
// container filesystem. It works for running and stopped containers.
func (c *Client) ReadServerFile(ctx context.Context, serverID int64, filePath string) ([]byte, error) {
	if err := validateServerFilePath(filePath); err != nil {
		return nil, err
	}
	return c.ReadServerFileAt(ctx, serverID, strings.TrimPrefix(filePath, "/data/"), MaxServerFileBytes)
}

// WriteServerFile replaces one regular file directly under /data in the
// server container filesystem, owned by the container UID/GID.
func (c *Client) WriteServerFile(ctx context.Context, serverID int64, filePath string, content []byte) error {
	if err := validateServerFilePath(filePath); err != nil {
		return err
	}
	if len(content) > MaxServerFileBytes {
		return fmt.Errorf("%w: %s", ErrServerFileTooLarge, filePath)
	}
	return c.WriteServerFileAt(ctx, serverID, strings.TrimPrefix(filePath, "/data/"), content, MaxServerFileBytes)
}

func validateServerFilePath(filePath string) error {
	rest, ok := strings.CutPrefix(filePath, "/data/")
	if !ok || rest == "" || strings.Contains(rest, "/") {
		return fmt.Errorf("%w: %s", ErrInvalidServerFilePath, filePath)
	}
	for _, r := range rest {
		valid := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			r == '.' || r == '_' || r == '-'
		if !valid || rest == "." || rest == ".." {
			return fmt.Errorf("%w: %s", ErrInvalidServerFilePath, filePath)
		}
	}
	return nil
}

func isServerFileNotFound(err error) bool {
	if errdefs.IsNotFound(err) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "does not exist") || strings.Contains(msg, "no such file")
}

func serverFileUIDGID(env map[string]string) (int, int) {
	uid, err := strconv.Atoi(env["UID"])
	if err != nil || uid < 0 {
		uid = 1000
	}
	gid, err := strconv.Atoi(env["GID"])
	if err != nil || gid < 0 {
		gid = uid
	}
	return uid, gid
}
