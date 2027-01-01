package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/moby/moby/api/types/container"
)

func writeArchiveStatHeader(t *testing.T, w http.ResponseWriter, name string, size int) {
	t.Helper()
	encoded, err := json.Marshal(container.PathStat{Name: name, Size: int64(size), Mode: 0o644})
	if err != nil {
		t.Fatalf("marshal path stat: %v", err)
	}
	w.Header().Set("X-Docker-Container-Path-Stat", base64.StdEncoding.EncodeToString(encoded))
}

func tarWithFile(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content))}); err != nil {
		t.Fatalf("write tar header: %v", err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatalf("write tar content: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	return buf.Bytes()
}

func TestReadServerFileReturnsTarEntryContent(t *testing.T) {
	content := []byte(`[{"uuid":"u1","name":"Steve"}]`)
	var mu sync.Mutex
	var gotPath string
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		path := apiPath(r.URL.Path)
		switch {
		case r.Method == http.MethodGet && path == "/containers/mc-panel-7/json":
			writeInspect(w, 7, container.StateExited, []string{"UID=1001"})
		case r.Method == http.MethodHead && path == "/containers/container-7/archive":
			statResponse(w, r, nil)
		case r.Method == http.MethodGet && path == "/containers/container-7/archive":
			mu.Lock()
			gotPath = r.URL.Query().Get("path")
			mu.Unlock()
			w.Header().Set("Content-Type", "application/x-tar")
			writeArchiveStatHeader(t, w, "whitelist.json", len(content))
			_, _ = w.Write(tarWithFile(t, "whitelist.json", content))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	got, err := client.ReadServerFile(context.Background(), 7, "/data/whitelist.json")
	if err != nil {
		t.Fatalf("ReadServerFile() error = %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Errorf("content = %q, want %q", got, content)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotPath != "/data/whitelist.json" {
		t.Errorf("archive path query = %q, want /data/whitelist.json", gotPath)
	}
}

func TestReadServerFileMissingReturnsNotFound(t *testing.T) {
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		switch path := apiPath(r.URL.Path); {
		case r.Method == http.MethodGet && path == "/containers/mc-panel-7/json":
			writeInspect(w, 7, container.StateExited, []string{"UID=1001"})
		case r.Method == http.MethodHead && path == "/containers/container-7/archive":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"path does not exist"}`))
		case r.Method == http.MethodGet && path == "/containers/container-7/archive":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"path /data/ops.json does not exist"}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	_, err := client.ReadServerFile(context.Background(), 7, "/data/ops.json")
	if !errors.Is(err, ErrServerFileNotFound) {
		t.Fatalf("error = %v, want ErrServerFileNotFound", err)
	}
}

func TestServerFileRejectsPathsOutsideDataDir(t *testing.T) {
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	})

	for _, path := range []string{"/etc/passwd", "/data/../server.properties", "data/whitelist.json", "/data/sub/dir/file.json", ""} {
		if _, err := client.ReadServerFile(context.Background(), 7, path); !errors.Is(err, ErrInvalidServerFilePath) {
			t.Errorf("ReadServerFile(%q) error = %v, want ErrInvalidServerFilePath", path, err)
		}
		if err := client.WriteServerFile(context.Background(), 7, path, []byte("{}")); !errors.Is(err, ErrInvalidServerFilePath) {
			t.Errorf("WriteServerFile(%q) error = %v, want ErrInvalidServerFilePath", path, err)
		}
	}
}

func TestWriteServerFileUploadsTarWithContainerUID(t *testing.T) {
	content := []byte(`[{"uuid":"u1","name":"Steve"}]`)
	var mu sync.Mutex
	var body []byte
	var gotPath string
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		path := apiPath(r.URL.Path)
		switch {
		case r.Method == http.MethodGet && path == "/containers/mc-panel-7/json":
			writeInspect(w, 7, container.StateExited, []string{"UID=1001"})
		case r.Method == http.MethodHead && path == "/containers/container-7/archive":
			statResponse(w, r, nil)
		case r.Method == http.MethodPut && path == "/containers/container-7/archive":
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read archive body: %v", err)
			}
			mu.Lock()
			body = data
			gotPath = r.URL.Query().Get("path")
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	if err := client.WriteServerFile(context.Background(), 7, "/data/whitelist.json", content); err != nil {
		t.Fatalf("WriteServerFile() error = %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if gotPath != "/data" {
		t.Errorf("archive destination = %q, want /data", gotPath)
	}
	tr := tar.NewReader(bytes.NewReader(body))
	header, err := tr.Next()
	if err != nil {
		t.Fatalf("read uploaded tar: %v", err)
	}
	if header.Name != "whitelist.json" {
		t.Errorf("tar entry name = %q, want whitelist.json", header.Name)
	}
	if header.Uid != 1001 || header.Gid != 1001 {
		t.Errorf("tar entry uid/gid = %d/%d, want 1001/1001", header.Uid, header.Gid)
	}
	got, err := io.ReadAll(tr)
	if err != nil {
		t.Fatalf("read uploaded content: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Errorf("uploaded content = %q, want %q", got, content)
	}
}

func TestWriteServerFileRejectsOversizedContent(t *testing.T) {
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	})

	big := bytes.Repeat([]byte("x"), MaxServerFileBytes+1)
	if err := client.WriteServerFile(context.Background(), 7, "/data/whitelist.json", big); !errors.Is(err, ErrServerFileTooLarge) {
		t.Fatalf("error = %v, want ErrServerFileTooLarge", err)
	}
}
