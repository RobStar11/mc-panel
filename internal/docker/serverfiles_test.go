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

// statHandler answers HEAD archive stat requests: paths in links map
// (full /data/... path) to a symlink target; everything else is a regular
// file or directory with mode from isDir prefixes.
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

func TestListServerDirRootCollectsTopLevelOnly(t *testing.T) {
	payload := buildTar(t, []tarEntrySpec{
		{name: "data/", typeFlag: tar.TypeDir, mode: 0o755},
		{name: "data/server.properties", body: []byte("x")},
		{name: "data/evil-link", typeFlag: tar.TypeSymlink, linkname: "/etc/passwd"},
		{name: "data/logs/", typeFlag: tar.TypeDir, mode: 0o755},
		{name: "data/logs/latest.log", body: []byte("log")},
		{name: "data/whitelist.json", body: []byte("[]")},
	})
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
			if got := r.URL.Query().Get("path"); got != "/data" {
				t.Errorf("archive path = %q, want /data", got)
			}
			writeArchiveStatHeader(t, w, "data", len(payload))
			_, _ = w.Write(payload)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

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
	}
	want := []string{"server.properties", "evil-link", "logs", "whitelist.json"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Errorf("entries = %v, want %v", names, want)
	}
}

func TestListServerDirSubdir(t *testing.T) {
	payload := buildTar(t, []tarEntrySpec{
		{name: "logs/", typeFlag: tar.TypeDir, mode: 0o755},
		{name: "logs/latest.log", body: []byte("log")},
		{name: "logs/old/", typeFlag: tar.TypeDir, mode: 0o755},
		{name: "logs/old/x.log", body: []byte("x")},
	})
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
			if got := r.URL.Query().Get("path"); got != "/data/logs" {
				t.Errorf("archive path = %q, want /data/logs", got)
			}
			writeArchiveStatHeader(t, w, "logs", len(payload))
			_, _ = w.Write(payload)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	listing, err := client.ListServerDir(context.Background(), 7, "logs")
	if err != nil {
		t.Fatalf("ListServerDir() error = %v", err)
	}
	if len(listing.Entries) != 2 || listing.Entries[0].Path != "logs/latest.log" || listing.Entries[1].Path != "logs/old" {
		t.Errorf("entries = %+v, want logs/latest.log and logs/old", listing.Entries)
	}
}

func TestListServerDirTruncatesOnEntryCap(t *testing.T) {
	var specs []tarEntrySpec
	specs = append(specs, tarEntrySpec{name: "data/", typeFlag: tar.TypeDir, mode: 0o755})
	for i := 0; i < MaxListingEntries+10; i++ {
		specs = append(specs, tarEntrySpec{name: fmt.Sprintf("data/sub/f%04d.txt", i), body: []byte("x")})
	}
	specs = append(specs, tarEntrySpec{name: "data/zzz-last.txt", body: []byte("x")})
	payload := buildTar(t, specs)

	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		switch path := apiPath(r.URL.Path); {
		case r.Method == http.MethodGet && path == "/containers/mc-panel-7/json":
			writeInspect(w, 7, container.StateExited, []string{"UID=1001"})
		case r.Method == http.MethodHead && path == "/containers/container-7/archive":
			statResponse(w, r, nil)
		case r.Method == http.MethodGet && path == "/containers/container-7/archive":
			writeArchiveStatHeader(t, w, "data", len(payload))
			_, _ = w.Write(payload)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	listing, err := client.ListServerDir(context.Background(), 7, "")
	if err != nil {
		t.Fatalf("ListServerDir() error = %v", err)
	}
	if !listing.Truncated {
		t.Error("truncated = false, want true past entry cap")
	}
	for _, e := range listing.Entries {
		if e.Path == "zzz-last.txt" {
			t.Error("entries after cap were collected")
		}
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
