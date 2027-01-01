package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/client"
)

// MaxServerFileBytes caps a single server data file read or written through
// the Docker copy API (whitelist/ops/ban JSON files are a few kilobytes).
const MaxServerFileBytes = 1 << 20

var (
	// ErrServerFileNotFound is returned when the container has no such file.
	ErrServerFileNotFound = errors.New("server file not found")
	// ErrInvalidServerFilePath is returned for paths outside /data.
	ErrInvalidServerFilePath = errors.New("invalid server file path")
	// ErrServerFileTooLarge is returned when a file exceeds MaxServerFileBytes.
	ErrServerFileTooLarge = errors.New("server file too large")
)

// ReadServerFile reads one regular file directly under /data from the server
// container filesystem. It works for running and stopped containers.
func (c *Client) ReadServerFile(ctx context.Context, serverID int64, filePath string) ([]byte, error) {
	if err := validateServerFilePath(filePath); err != nil {
		return nil, err
	}
	inspect, err := c.inspectServerContainer(ctx, serverID)
	if err != nil {
		return nil, err
	}
	result, err := c.api.CopyFromContainer(ctx, inspect.ID, client.CopyFromContainerOptions{
		SourcePath: filePath,
	})
	if err != nil {
		if isServerFileNotFound(err) {
			return nil, ErrServerFileNotFound
		}
		return nil, fmt.Errorf("read server file for server %d: %w", serverID, err)
	}
	defer result.Content.Close()

	base := path.Base(filePath)
	tarReader := tar.NewReader(result.Content)
	for {
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read server file archive for server %d: %w", serverID, err)
		}
		if strings.TrimPrefix(header.Name, "./") != base {
			continue
		}
		if !header.FileInfo().Mode().IsRegular() {
			return nil, ErrServerFileNotFound
		}
		content, err := io.ReadAll(io.LimitReader(tarReader, MaxServerFileBytes+1))
		if err != nil {
			return nil, fmt.Errorf("read server file content for server %d: %w", serverID, err)
		}
		if len(content) > MaxServerFileBytes {
			return nil, fmt.Errorf("%w: %s", ErrServerFileTooLarge, filePath)
		}
		return content, nil
	}
	return nil, ErrServerFileNotFound
}

// WriteServerFile replaces one regular file directly under /data in the
// server container filesystem. shortcut: single-put write with no
// temp-and-rename (the copy API cannot rename inside a stopped container);
// callers marshal complete valid content first, so upgrade only if a partial
// write ever becomes a real problem.
func (c *Client) WriteServerFile(ctx context.Context, serverID int64, filePath string, content []byte) error {
	if err := validateServerFilePath(filePath); err != nil {
		return err
	}
	if len(content) > MaxServerFileBytes {
		return fmt.Errorf("%w: %s", ErrServerFileTooLarge, filePath)
	}
	inspect, err := c.inspectServerContainer(ctx, serverID)
	if err != nil {
		return err
	}

	uid, gid := serverFileUIDGID(inspectEnv(inspect))
	var buf bytes.Buffer
	tarWriter := tar.NewWriter(&buf)
	err = tarWriter.WriteHeader(&tar.Header{
		Name: path.Base(filePath),
		Mode: 0o644,
		Size: int64(len(content)),
		Uid:  uid,
		Gid:  gid,
	})
	if err == nil {
		_, err = tarWriter.Write(content)
	}
	if err == nil {
		err = tarWriter.Close()
	}
	if err != nil {
		return fmt.Errorf("build server file archive for server %d: %w", serverID, err)
	}

	if _, err := c.api.CopyToContainer(ctx, inspect.ID, client.CopyToContainerOptions{
		DestinationPath: "/data",
		Content:         &buf,
		CopyUIDGID:      true,
	}); err != nil {
		return fmt.Errorf("write server file for server %d: %w", serverID, err)
	}
	return nil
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
