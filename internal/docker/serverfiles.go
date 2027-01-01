package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// Listing caps: a directory listing runs `find -maxdepth 1` in a throwaway
// read-only helper container over the server volume, so the panel only ever
// receives one directory level of metadata. Output stays bounded anyway.
const (
	MaxListingEntries     = 1000
	MaxListingOutputBytes = 4 << 20
	listingTimeout        = 30 * time.Second
)

// ErrServerSymlink is returned when any component of a server file path is a
// symbolic link. Links are never followed: the Docker copy API would happily
// traverse them out of /data.
var ErrServerSymlink = errors.New("server file path contains a symlink")

// ErrDockerOperation marks a failed Docker engine operation without details.
var ErrDockerOperation = errors.New("docker operation failed")

var errStatNotFound = errors.New("stat path not found")

// ServerFileEntry describes one entry of a server data directory listing.
// Path is relative to /data.
type ServerFileEntry struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Dir     bool   `json:"dir"`
	Size    int64  `json:"size"`
	Symlink bool   `json:"symlink"`
}

// ServerDirListing is one directory level of a server data directory.
type ServerDirListing struct {
	Path      string            `json:"path"`
	Entries   []ServerFileEntry `json:"entries"`
	Truncated bool              `json:"truncated"`
}

// ListServerDir lists one directory level under /data (empty relPath lists
// the root) without starting the server: a throwaway helper container from
// the server image mounts the data volume read-only and runs
// `find -maxdepth 1`. The copy tar of a directory is recursive and would
// stream whole subtrees (libraries, world) to list a single level.
func (c *Client) ListServerDir(ctx context.Context, serverID int64, relPath string) (ServerDirListing, error) {
	listing := ServerDirListing{Entries: []ServerFileEntry{}}
	relClean, err := cleanRelPath(relPath, true)
	if err != nil {
		return listing, err
	}
	listing.Path = relClean
	inspect, err := c.inspectServerContainer(ctx, serverID)
	if err != nil {
		return listing, err
	}
	if inspect.Config == nil || inspect.Config.Image == "" {
		return listing, fmt.Errorf("%w: server container has no image", ErrDockerOperation)
	}
	if err := c.statGuard(ctx, inspect.ID, relClean); err != nil {
		return listing, err
	}

	target := "/data"
	if relClean != "" {
		target += "/" + relClean
	}
	runCtx, cancel := context.WithTimeout(ctx, listingTimeout)
	defer cancel()

	var randomBytes [4]byte
	if _, err := rand.Read(randomBytes[:]); err != nil {
		return listing, fmt.Errorf("list server directory for server %d: %w", serverID, err)
	}
	helperName := fmt.Sprintf("mc-panel-list-%d-%s", serverID, hex.EncodeToString(randomBytes[:]))
	created, err := c.api.ContainerCreate(runCtx, client.ContainerCreateOptions{
		Name: helperName,
		Config: &container.Config{
			Image:      inspect.Config.Image,
			Entrypoint: []string{"find"},
			Cmd:        []string{target, "-maxdepth", "1", "-printf", "%y\t%s\t%p\\0"},
		},
		HostConfig: &container.HostConfig{
			Binds:       []string{ServerVolumeName(serverID) + ":" + MinecraftDataTarget + ":ro"},
			AutoRemove:  true,
			NetworkMode: "none",
		},
	})
	if err != nil {
		return listing, fmt.Errorf("create listing helper for server %d: %w", serverID, err)
	}
	defer func() {
		removeCtx, removeCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer removeCancel()
		_, _ = c.api.ContainerRemove(removeCtx, created.ID, client.ContainerRemoveOptions{Force: true})
	}()

	if _, err := c.api.ContainerStart(runCtx, created.ID, client.ContainerStartOptions{}); err != nil {
		return listing, fmt.Errorf("start listing helper for server %d: %w", serverID, err)
	}
	logs, err := c.api.ContainerLogs(runCtx, created.ID, client.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Follow:     true,
	})
	if err != nil {
		return listing, fmt.Errorf("read listing helper logs for server %d: %w", serverID, err)
	}
	var stdout, stderr bytes.Buffer
	_, _ = stdcopy.StdCopy(&stdout, &stderr, io.LimitReader(logs, MaxListingOutputBytes+1))
	_ = logs.Close()

	wait := c.api.ContainerWait(runCtx, created.ID, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})
	select {
	case result := <-wait.Result:
		if result.StatusCode != 0 {
			if isServerFileNotFound(errors.New(stderr.String())) {
				return listing, ErrServerFileNotFound
			}
			return listing, fmt.Errorf("%w: listing helper exited with code %d", ErrDockerOperation, result.StatusCode)
		}
	case waitErr := <-wait.Error:
		if waitErr != nil {
			return listing, fmt.Errorf("wait listing helper for server %d: %w", serverID, waitErr)
		}
	case <-runCtx.Done():
		return listing, runCtx.Err()
	}

	if stdout.Len() > MaxListingOutputBytes {
		listing.Truncated = true
	}
	for _, record := range strings.Split(stdout.String(), "\x00") {
		if record == "" {
			continue
		}
		fields := strings.SplitN(record, "\t", 3)
		if len(fields) != 3 {
			continue
		}
		if fields[2] == target {
			// The target directory itself.
			continue
		}
		entryPath := strings.TrimPrefix(fields[2], "/data/")
		if entryPath == fields[2] || entryPath == "" {
			continue
		}
		if len(listing.Entries) >= MaxListingEntries {
			listing.Truncated = true
			break
		}
		size, _ := strconv.ParseInt(fields[1], 10, 64)
		listing.Entries = append(listing.Entries, ServerFileEntry{
			Path:    entryPath,
			Name:    path.Base(entryPath),
			Dir:     fields[0] == "d",
			Size:    size,
			Symlink: fields[0] == "l",
		})
	}
	return listing, nil
}

// ReadServerFileAt reads one regular file at a /data-relative path, capped
// at maxBytes. Symlink components are rejected before copying.
func (c *Client) ReadServerFileAt(ctx context.Context, serverID int64, relPath string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = MaxServerFileBytes
	}
	relClean, err := cleanRelPath(relPath, false)
	if err != nil {
		return nil, err
	}
	inspect, err := c.inspectServerContainer(ctx, serverID)
	if err != nil {
		return nil, err
	}
	if err := c.statGuard(ctx, inspect.ID, relClean); err != nil {
		return nil, err
	}

	result, err := c.api.CopyFromContainer(ctx, inspect.ID, client.CopyFromContainerOptions{
		SourcePath: "/data/" + relClean,
	})
	if err != nil {
		if isServerFileNotFound(err) {
			return nil, ErrServerFileNotFound
		}
		return nil, fmt.Errorf("read server file for server %d: %w", serverID, err)
	}
	defer result.Content.Close()

	base := path.Base(relClean)
	tarReader := tar.NewReader(result.Content)
	for {
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read server file archive for server %d: %w", serverID, err)
		}
		entryName := strings.TrimSuffix(strings.TrimPrefix(header.Name, "./"), "/")
		if path.Base(entryName) != base {
			continue
		}
		if header.Typeflag == tar.TypeSymlink || header.Typeflag == tar.TypeLink {
			return nil, fmt.Errorf("%w: %s", ErrServerSymlink, relClean)
		}
		if !header.FileInfo().Mode().IsRegular() {
			return nil, ErrServerFileNotFound
		}
		content, err := io.ReadAll(io.LimitReader(tarReader, maxBytes+1))
		if err != nil {
			return nil, fmt.Errorf("read server file content for server %d: %w", serverID, err)
		}
		if int64(len(content)) > maxBytes {
			return nil, fmt.Errorf("%w: %s", ErrServerFileTooLarge, relClean)
		}
		return content, nil
	}
	return nil, ErrServerFileNotFound
}

// WriteServerFileAt replaces one file at a /data-relative path, creating
// parent directories inside the tar. shortcut: single-put write with no
// temp-and-rename (the copy API cannot rename inside a stopped container);
// callers validate complete content first, so upgrade only if a partial
// write ever becomes a real problem.
func (c *Client) WriteServerFileAt(ctx context.Context, serverID int64, relPath string, content []byte, maxBytes int64) error {
	if maxBytes <= 0 {
		maxBytes = MaxServerFileBytes
	}
	relClean, err := cleanRelPath(relPath, false)
	if err != nil {
		return err
	}
	if int64(len(content)) > maxBytes {
		return fmt.Errorf("%w: %s", ErrServerFileTooLarge, relClean)
	}
	inspect, err := c.inspectServerContainer(ctx, serverID)
	if err != nil {
		return err
	}
	if err := c.statGuard(ctx, inspect.ID, relClean); err != nil {
		return err
	}

	uid, gid := serverFileUIDGID(inspectEnv(inspect))
	var buf bytes.Buffer
	tarWriter := tar.NewWriter(&buf)
	segments := strings.Split(relClean, "/")
	for i := 1; i < len(segments); i++ {
		dirName := strings.Join(segments[:i], "/") + "/"
		if err := tarWriter.WriteHeader(&tar.Header{Name: dirName, Mode: 0o755, Typeflag: tar.TypeDir, Uid: uid, Gid: gid}); err != nil {
			return fmt.Errorf("build server file archive for server %d: %w", serverID, err)
		}
	}
	err = tarWriter.WriteHeader(&tar.Header{
		Name: relClean,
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
		if isServerFileNotFound(err) {
			return ErrServerFileNotFound
		}
		return fmt.Errorf("write server file for server %d: %w", serverID, err)
	}
	return nil
}

// cleanRelPath validates and normalizes a /data-relative path. Empty
// segments, dot segments, traversal, absolute paths, backslashes, and
// control characters are rejected outright rather than cleaned away, so the
// accepted form is exactly the form that will be used.
func cleanRelPath(relPath string, allowEmpty bool) (string, error) {
	if relPath == "" {
		if allowEmpty {
			return "", nil
		}
		return "", fmt.Errorf("%w: %s", ErrInvalidServerFilePath, relPath)
	}
	if strings.Contains(relPath, "\\") || strings.HasPrefix(relPath, "/") {
		return "", fmt.Errorf("%w: %s", ErrInvalidServerFilePath, relPath)
	}
	for _, segment := range strings.Split(relPath, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return "", fmt.Errorf("%w: %s", ErrInvalidServerFilePath, relPath)
		}
		for _, r := range segment {
			if r < 0x20 || r == 0x7f {
				return "", fmt.Errorf("%w: %s", ErrInvalidServerFilePath, relPath)
			}
		}
	}
	return relPath, nil
}

// statGuard rejects when /data or any existing component of relPath is a
// symlink. Missing components stop the walk: deeper paths cannot exist yet.
func (c *Client) statGuard(ctx context.Context, containerID, relPath string) error {
	if err := c.statRejectSymlink(ctx, containerID, "/data"); err != nil {
		if errors.Is(err, errStatNotFound) {
			return nil
		}
		return err
	}
	if relPath == "" {
		return nil
	}
	current := "/data"
	for _, segment := range strings.Split(relPath, "/") {
		current += "/" + segment
		err := c.statRejectSymlink(ctx, containerID, current)
		if errors.Is(err, errStatNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) statRejectSymlink(ctx context.Context, containerID, absPath string) error {
	result, err := c.api.ContainerStatPath(ctx, containerID, client.ContainerStatPathOptions{Path: absPath})
	if err != nil {
		if errdefs.IsNotFound(err) || isServerFileNotFound(err) {
			return errStatNotFound
		}
		return fmt.Errorf("stat server path %s: %w", absPath, err)
	}
	if result.Stat.LinkTarget != "" || result.Stat.Mode&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: %s", ErrServerSymlink, absPath)
	}
	return nil
}
