package servers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/RobStar11/mc-panel/internal/docker"
)

const (
	// MaxTextFileBytes caps editable text files.
	MaxTextFileBytes = 1 << 20
	// MaxUploadBytes caps downloads and uploads.
	MaxUploadBytes = 64 << 20
)

// FileEntry is one entry of a server data directory listing.
type FileEntry struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Dir     bool   `json:"dir"`
	Size    int64  `json:"size"`
	Symlink bool   `json:"symlink"`
}

// FileListing is one directory level under /data.
type FileListing struct {
	Path      string      `json:"path"`
	Entries   []FileEntry `json:"entries"`
	Truncated bool        `json:"truncated"`
}

// TextFile is an editable text file with the hash a save must match.
type TextFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
}

// ListFiles lists one directory level under /data (empty path lists the root).
func (s *Service) ListFiles(ctx context.Context, id int64, relPath string) (FileListing, error) {
	listing := FileListing{Entries: []FileEntry{}}
	clean, err := validateRelFilePath(relPath, true)
	if err != nil {
		return listing, err
	}
	if _, err := s.store.Get(ctx, id); err != nil {
		return listing, err
	}
	if s.docker == nil {
		return listing, ErrDockerUnavailable
	}
	result, err := s.docker.ListServerDir(ctx, id, clean)
	if err != nil {
		return listing, mapFileError(err)
	}
	listing.Path = result.Path
	listing.Truncated = result.Truncated
	for _, entry := range result.Entries {
		listing.Entries = append(listing.Entries, FileEntry(entry))
	}
	sort.Slice(listing.Entries, func(i, j int) bool {
		if listing.Entries[i].Dir != listing.Entries[j].Dir {
			return listing.Entries[i].Dir
		}
		return listing.Entries[i].Name < listing.Entries[j].Name
	})
	return listing, nil
}

// ReadTextFile reads a text file and its current SHA-256.
func (s *Service) ReadTextFile(ctx context.Context, id int64, relPath string) (TextFile, error) {
	clean, err := validateRelFilePath(relPath, false)
	if err != nil {
		return TextFile{}, err
	}
	if _, err := s.store.Get(ctx, id); err != nil {
		return TextFile{}, err
	}
	if s.docker == nil {
		return TextFile{}, ErrDockerUnavailable
	}
	content, err := s.docker.ReadServerFileAt(ctx, id, clean, MaxTextFileBytes)
	if err != nil {
		return TextFile{}, mapFileError(err)
	}
	if !isTextContent(content) {
		return TextFile{}, ErrBinaryFile
	}
	return TextFile{
		Path: clean, Content: string(content),
		SHA256: sha256Hex(content), Size: int64(len(content)),
	}, nil
}

// WriteTextFile replaces a text file only when its current hash still
// matches expectedSHA256. An expected hash of the empty content creates a
// new file; any other mismatch is a conflict.
func (s *Service) WriteTextFile(ctx context.Context, id int64, relPath, content, expectedSHA256 string) error {
	clean, err := validateRelFilePath(relPath, false)
	if err != nil {
		return err
	}
	if _, err := s.store.Get(ctx, id); err != nil {
		return err
	}
	if s.docker == nil {
		return ErrDockerUnavailable
	}
	contentBytes := []byte(content)
	if int64(len(contentBytes)) > MaxTextFileBytes {
		return ErrFileTooLarge
	}
	if !isTextContent(contentBytes) {
		return ErrBinaryFile
	}
	expected := strings.ToLower(strings.TrimSpace(expectedSHA256))
	if !validSHA256Hex(expected) {
		return ErrInvalidFileRequest
	}
	current, err := s.docker.ReadServerFileAt(ctx, id, clean, MaxTextFileBytes)
	switch {
	case errors.Is(err, docker.ErrServerFileNotFound):
		if expected != sha256Hex(nil) {
			return ErrFileChanged
		}
	case err != nil:
		return mapFileError(err)
	default:
		if !isTextContent(current) {
			return ErrBinaryFile
		}
		if sha256Hex(current) != expected {
			return ErrFileChanged
		}
	}
	if err := s.docker.WriteServerFileAt(ctx, id, clean, contentBytes, MaxTextFileBytes); err != nil {
		return mapFileError(err)
	}
	return nil
}

// DownloadFile reads any file (including binary) up to MaxUploadBytes and
// returns its base name for the download disposition.
func (s *Service) DownloadFile(ctx context.Context, id int64, relPath string) ([]byte, string, error) {
	clean, err := validateRelFilePath(relPath, false)
	if err != nil {
		return nil, "", err
	}
	if _, err := s.store.Get(ctx, id); err != nil {
		return nil, "", err
	}
	if s.docker == nil {
		return nil, "", ErrDockerUnavailable
	}
	content, err := s.docker.ReadServerFileAt(ctx, id, clean, MaxUploadBytes)
	if err != nil {
		return nil, "", mapFileError(err)
	}
	return content, path.Base(clean), nil
}

// UploadFile writes content as dirPath/filename under /data, creating parent
// directories. Existing files are overwritten.
func (s *Service) UploadFile(ctx context.Context, id int64, dirPath, filename string, content []byte) error {
	dir, err := validateRelFilePath(dirPath, true)
	if err != nil {
		return err
	}
	if strings.ContainsAny(filename, "/\\") || !validFileSegment(filename) {
		return ErrInvalidFileRequest
	}
	if _, err := s.store.Get(ctx, id); err != nil {
		return err
	}
	if s.docker == nil {
		return ErrDockerUnavailable
	}
	if int64(len(content)) > MaxUploadBytes {
		return ErrFileTooLarge
	}
	target := filename
	if dir != "" {
		target = dir + "/" + filename
	}
	if err := s.docker.WriteServerFileAt(ctx, id, target, content, MaxUploadBytes); err != nil {
		return mapFileError(err)
	}
	return nil
}

func mapFileError(err error) error {
	switch {
	case errors.Is(err, docker.ErrServerFileNotFound):
		return ErrFileNotFound
	case errors.Is(err, docker.ErrServerFileTooLarge):
		return ErrFileTooLarge
	case errors.Is(err, docker.ErrInvalidServerFilePath):
		return ErrInvalidFileRequest
	case errors.Is(err, docker.ErrServerSymlink):
		return err
	default:
		return dockerOpError(err)
	}
}

func validateRelFilePath(relPath string, allowEmpty bool) (string, error) {
	if relPath == "" {
		if allowEmpty {
			return "", nil
		}
		return "", ErrInvalidFileRequest
	}
	if strings.Contains(relPath, "\\") || strings.HasPrefix(relPath, "/") {
		return "", ErrInvalidFileRequest
	}
	for _, segment := range strings.Split(relPath, "/") {
		if !validFileSegment(segment) {
			return "", ErrInvalidFileRequest
		}
	}
	return relPath, nil
}

func validFileSegment(segment string) bool {
	if segment == "" || segment == "." || segment == ".." {
		return false
	}
	for _, r := range segment {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func isTextContent(content []byte) bool {
	return utf8.Valid(content) && !bytes.Contains(content, []byte{0})
}

func sha256Hex(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func validSHA256Hex(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, r := range value {
		valid := r >= '0' && r <= '9' || r >= 'a' && r <= 'f'
		if !valid {
			return false
		}
	}
	return true
}
