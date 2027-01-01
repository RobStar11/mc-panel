package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"
)

func writeStatFull(w http.ResponseWriter, name string, size int64, mode os.FileMode, linkTarget string) {
	encoded, err := json.Marshal(container.PathStat{Name: name, Size: size, Mode: mode, LinkTarget: linkTarget})
	if err != nil {
		panic(err)
	}
	w.Header().Set("X-Docker-Container-Path-Stat", base64.StdEncoding.EncodeToString(encoded))
	w.WriteHeader(http.StatusOK)
}

type tarEntrySpec struct {
	name     string
	body     []byte
	typeFlag byte
	linkname string
	mode     int64
}

func buildTar(t *testing.T, entries []tarEntrySpec) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		mode := e.mode
		if mode == 0 {
			mode = 0o644
		}
		size := int64(len(e.body))
		if e.typeFlag == tar.TypeDir {
			size = 0
		}
		if err := tw.WriteHeader(&tar.Header{Name: e.name, Mode: mode, Size: size, Typeflag: e.typeFlag, Linkname: e.linkname}); err != nil {
			t.Fatalf("tar header %s: %v", e.name, err)
		}
		if size > 0 {
			if _, err := tw.Write(e.body); err != nil {
				t.Fatalf("tar body %s: %v", e.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	return buf.Bytes()
}

// statResponse answers HEAD archive stat requests: paths in links map
// (full /data/... path) to a symlink target; everything else is a regular
// file or directory.
func statResponse(w http.ResponseWriter, r *http.Request, links map[string]string) {
	p := r.URL.Query().Get("path")
	if target, ok := links[p]; ok {
		writeStatFull(w, p[strings.LastIndex(p, "/")+1:], 0, os.ModeSymlink|0o777, target)
		return
	}
	mode := os.FileMode(0o644)
	if strings.HasSuffix(p, "/") || p == "/data" || !strings.Contains(p[strings.LastIndex(p, "/")+1:], ".") {
		mode = os.ModeDir | 0o755
	}
	writeStatFull(w, p[strings.LastIndex(p, "/")+1:], 0, mode, "")
}

type listFakeCapture struct {
	createBody container.CreateRequest
	stdout     string
	stderr     string
	exitCode   int64
}

func newListFakeClient(t *testing.T, capture *listFakeCapture) *Client {
	t.Helper()
	return newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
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
		case r.Method == http.MethodPost && path == "/containers/create":
			if err := json.NewDecoder(r.Body).Decode(&capture.createBody); err != nil {
				t.Errorf("decode helper create: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"helper-1","Warnings":[]}`))
		case r.Method == http.MethodPost && path == "/containers/helper-1/start":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && path == "/containers/helper-1/logs":
			w.Header().Set("Content-Type", "application/vnd.docker.raw-stream")
			if capture.stdout != "" {
				writeLogFrame(w, 1, capture.stdout)
			}
			if capture.stderr != "" {
				writeLogFrame(w, 2, capture.stderr)
			}
		case r.Method == http.MethodPost && path == "/containers/helper-1/wait":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(container.WaitResponse{StatusCode: capture.exitCode})
		case r.Method == http.MethodDelete && path == "/containers/helper-1":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func TestListServerDirRootCollectsTopLevelOnly(t *testing.T) {
	capture := &listFakeCapture{stdout: "d\t4096\t/data\x00" +
		"f\t68\t/data/server.properties\x00" +
		"l\t0\t/data/evil-link\x00" +
		"d\t4096\t/data/logs\x00" +
		"f\t2\t/data/whitelist.json\x00"}
	client := newListFakeClient(t, capture)

	listing, err := client.ListServerDir(context.Background(), 7, "")
	if err != nil {
		t.Fatalf("ListServerDir() error = %v", err)
	}
	if listing.Truncated {
		t.Error("truncated = true, want false")
	}
	var names []string
	for _, e := range listing.Entries {
		names = append(names, e.Path)
		if e.Path == "evil-link" && !e.Symlink {
			t.Errorf("evil-link entry = %+v, want symlink flagged", e)
		}
		if e.Path == "logs" && !e.Dir {
			t.Errorf("logs entry = %+v, want dir", e)
		}
		if e.Path == "server.properties" && e.Size != 68 {
			t.Errorf("server.properties entry = %+v, want size 68", e)
		}
	}
	want := []string{"server.properties", "evil-link", "logs", "whitelist.json"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Errorf("entries = %v, want %v", names, want)
	}

	// Helper container must be read-only, networkless, and auto-removed.
	if capture.createBody.Config == nil || capture.createBody.Config.Image != "itzg/minecraft-server:latest" {
		t.Errorf("helper config = %+v, want server image", capture.createBody.Config)
	}
	if got := strings.Join(capture.createBody.Config.Entrypoint, " "); got != "find" {
		t.Errorf("helper entrypoint = %q, want find", got)
	}
	cmd := strings.Join(capture.createBody.Config.Cmd, " ")
	if !strings.Contains(cmd, "-maxdepth 1") || !strings.Contains(cmd, "/data") {
		t.Errorf("helper cmd = %q, want find /data -maxdepth 1 ...", cmd)
	}
	host := capture.createBody.HostConfig
	if host == nil || !host.AutoRemove || string(host.NetworkMode) != "none" {
		t.Errorf("helper host config = %+v, want autoRemove + network none", host)
	}
	if host != nil && (len(host.Binds) != 1 || host.Binds[0] != "mc-panel-data-7:/data:ro") {
		t.Errorf("helper binds = %v, want read-only server volume", host.Binds)
	}
}

func TestListServerDirSubdir(t *testing.T) {
	capture := &listFakeCapture{stdout: "d\t4096\t/data/logs\x00" +
		"f\t3\t/data/logs/latest.log\x00" +
		"d\t4096\t/data/logs/old\x00"}
	client := newListFakeClient(t, capture)

	listing, err := client.ListServerDir(context.Background(), 7, "logs")
	if err != nil {
		t.Fatalf("ListServerDir() error = %v", err)
	}
	if len(listing.Entries) != 2 || listing.Entries[0].Path != "logs/latest.log" || listing.Entries[1].Path != "logs/old" {
		t.Errorf("entries = %+v, want logs/latest.log and logs/old", listing.Entries)
	}
	if got := strings.Join(capture.createBody.Config.Cmd, " "); !strings.Contains(got, "/data/logs") {
		t.Errorf("helper cmd = %q, want target /data/logs", got)
	}
}

func TestListServerDirTruncatesOnEntryCap(t *testing.T) {
	var out strings.Builder
	out.WriteString("d\t4096\t/data\x00")
	for i := 0; i < MaxListingEntries+10; i++ {
		fmt.Fprintf(&out, "f\t1\t/data/f%04d.txt\x00", i)
	}
	capture := &listFakeCapture{stdout: out.String()}
	client := newListFakeClient(t, capture)

	listing, err := client.ListServerDir(context.Background(), 7, "")
	if err != nil {
		t.Fatalf("ListServerDir() error = %v", err)
	}
	if !listing.Truncated {
		t.Error("truncated = false, want true past entry cap")
	}
	if len(listing.Entries) != MaxListingEntries {
		t.Errorf("entries = %d, want %d", len(listing.Entries), MaxListingEntries)
	}
}

func TestListServerDirMissingDirReturnsNotFound(t *testing.T) {
	capture := &listFakeCapture{
		stderr:   "find: '/data/nope': No such file or directory\n",
		exitCode: 1,
	}
	client := newListFakeClient(t, capture)

	_, err := client.ListServerDir(context.Background(), 7, "nope")
	if !errors.Is(err, ErrServerFileNotFound) {
		t.Fatalf("error = %v, want ErrServerFileNotFound", err)
	}
}

func TestReadServerFileAtNestedAndSymlinkGuard(t *testing.T) {
	content := []byte("level-data")
	archiveHits := 0
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		switch path := apiPath(r.URL.Path); {
		case r.Method == http.MethodGet && path == "/containers/mc-panel-7/json":
			writeInspect(w, 7, container.StateExited, []string{"UID=1001"})
		case r.Method == http.MethodHead && path == "/containers/container-7/archive":
			statResponse(w, r, map[string]string{
				"/data/evil-link": "/etc/passwd",
				"/data/linkdir":   "/etc",
			})
		case r.Method == http.MethodGet && path == "/containers/container-7/archive":
			archiveHits++
			if got := r.URL.Query().Get("path"); got != "/data/world/level.dat" {
				t.Errorf("archive path = %q, want /data/world/level.dat", got)
			}
			writeArchiveStatHeader(t, w, "level.dat", len(content))
			_, _ = w.Write(buildTar(t, []tarEntrySpec{{name: "level.dat", body: content}}))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	got, err := client.ReadServerFileAt(context.Background(), 7, "world/level.dat", 1024)
	if err != nil {
		t.Fatalf("ReadServerFileAt() error = %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Errorf("content = %q, want %q", got, content)
	}

	for _, rel := range []string{"evil-link", "linkdir/passwd", "linkdir"} {
		before := archiveHits
		if _, err := client.ReadServerFileAt(context.Background(), 7, rel, 1024); !errors.Is(err, ErrServerSymlink) {
			t.Errorf("ReadServerFileAt(%q) error = %v, want ErrServerSymlink", rel, err)
		}
		if archiveHits != before {
			t.Errorf("ReadServerFileAt(%q) fetched archive despite symlink guard", rel)
		}
	}
}

func TestWriteServerFileAtCreatesParentDirsInTar(t *testing.T) {
	var body []byte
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
			_, _ = w.Write([]byte(`{"message":"No such file"}`))
		case r.Method == http.MethodPut && path == "/containers/container-7/archive":
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read body: %v", err)
			}
			body = data
			if got := r.URL.Query().Get("path"); got != "/data" {
				t.Errorf("destination = %q, want /data", got)
			}
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	err := client.WriteServerFileAt(context.Background(), 7, "mods/newmod/config.toml", []byte("x=1"), 1024)
	if err != nil {
		t.Fatalf("WriteServerFileAt() error = %v", err)
	}
	tr := tar.NewReader(bytes.NewReader(body))
	var names []string
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("tar next: %v", err)
		}
		names = append(names, h.Name)
	}
	want := "mods/,mods/newmod/,mods/newmod/config.toml"
	if strings.Join(names, ",") != want {
		t.Errorf("tar entries = %v, want %s", names, want)
	}
}

func TestServerFileAtRejectsEscapingPaths(t *testing.T) {
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	})
	for _, rel := range []string{"../etc/passwd", "a/../../b", "/etc/passwd", "a\\b", "", "a//b", "a/./b"} {
		if _, err := client.ReadServerFileAt(context.Background(), 7, rel, 1024); !errors.Is(err, ErrInvalidServerFilePath) {
			t.Errorf("ReadServerFileAt(%q) error = %v, want ErrInvalidServerFilePath", rel, err)
		}
	}
	if _, err := client.ListServerDir(context.Background(), 7, "../x"); !errors.Is(err, ErrInvalidServerFilePath) {
		t.Errorf("ListServerDir(../x) error = %v, want ErrInvalidServerFilePath", err)
	}
}
