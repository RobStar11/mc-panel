package servers

import (
	"context"
	"errors"
	"testing"

	"github.com/RobStar11/mc-panel/internal/docker"
)

func TestListFilesSortsDirsFirstAndNavigates(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	server, err := store.Create(ctx, testConfig("Files", 25572))
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	fake := newFakeDocker()
	fake.seedContainer(server.ID, docker.ServerContainer{State: "exited"})
	fake.seedNestedFile(server.ID, "server.properties", []byte("motd=x"))
	fake.seedNestedFile(server.ID, "world/level.dat", []byte{0, 1})
	fake.seedNestedFile(server.ID, "whitelist.json", []byte("[]"))
	fake.seedSymlink(server.ID, "evil-link")
	svc := NewService(ctx, store, fake, nil, nil)

	root, err := svc.ListFiles(ctx, server.ID, "")
	if err != nil {
		t.Fatalf("ListFiles(root) error = %v", err)
	}
	var names []string
	for _, e := range root.Entries {
		names = append(names, e.Name)
	}
	// Dirs first (world), then files/symlinks by name.
	want := "world,evil-link,server.properties,whitelist.json"
	got := ""
	for i, n := range names {
		if i > 0 {
			got += ","
		}
		got += n
	}
	if got != want {
		t.Errorf("root entries = %v, want %s", names, want)
	}
	if !root.Entries[0].Dir || !root.Entries[1].Symlink {
		t.Errorf("root entries detail = %+v", root.Entries)
	}

	sub, err := svc.ListFiles(ctx, server.ID, "world")
	if err != nil {
		t.Fatalf("ListFiles(world) error = %v", err)
	}
	if len(sub.Entries) != 1 || sub.Entries[0].Path != "world/level.dat" || sub.Entries[0].Size != 2 {
		t.Errorf("world entries = %+v", sub.Entries)
	}

	if _, err := svc.ListFiles(ctx, server.ID, "no-such-dir"); !errors.Is(err, ErrFileNotFound) {
		t.Errorf("ListFiles(missing) error = %v, want ErrFileNotFound", err)
	}
}

func TestReadAndWriteTextFileWithHashConflictDetection(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	server, err := store.Create(ctx, testConfig("Files", 25572))
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	fake := newFakeDocker()
	fake.seedContainer(server.ID, docker.ServerContainer{State: "exited"})
	original := []byte("motd=hello\n")
	fake.seedNestedFile(server.ID, "server.properties", original)
	svc := NewService(ctx, store, fake, nil, nil)

	got, err := svc.ReadTextFile(ctx, server.ID, "server.properties")
	if err != nil {
		t.Fatalf("ReadTextFile() error = %v", err)
	}
	if got.Content != string(original) || got.SHA256 != sha256Hex(original) || got.Size != int64(len(original)) {
		t.Errorf("text file = %+v", got)
	}

	if err := svc.WriteTextFile(ctx, server.ID, "server.properties", "motd=changed\n", got.SHA256); err != nil {
		t.Fatalf("WriteTextFile() error = %v", err)
	}
	after, _ := svc.ReadTextFile(ctx, server.ID, "server.properties")
	if after.Content != "motd=changed\n" {
		t.Errorf("content after write = %q", after.Content)
	}

	// Stale hash: someone else saved in between.
	if err := svc.WriteTextFile(ctx, server.ID, "server.properties", "motd=stale\n", got.SHA256); !errors.Is(err, ErrFileChanged) {
		t.Errorf("stale write error = %v, want ErrFileChanged", err)
	}
	after, _ = svc.ReadTextFile(ctx, server.ID, "server.properties")
	if after.Content != "motd=changed\n" {
		t.Errorf("content after stale write = %q, want unchanged", after.Content)
	}

	// Create-new requires the empty-content hash.
	emptyHash := sha256Hex(nil)
	if err := svc.WriteTextFile(ctx, server.ID, "newdir/new.txt", "hi", got.SHA256); !errors.Is(err, ErrFileChanged) {
		t.Errorf("create with wrong hash error = %v, want ErrFileChanged", err)
	}
	if err := svc.WriteTextFile(ctx, server.ID, "newdir/new.txt", "hi", emptyHash); err != nil {
		t.Fatalf("create with empty hash error = %v", err)
	}
	created, err := svc.ReadTextFile(ctx, server.ID, "newdir/new.txt")
	if err != nil || created.Content != "hi" {
		t.Errorf("created file = %+v err=%v", created, err)
	}
}

func TestTextFileRejectsBinaryContent(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	server, err := store.Create(ctx, testConfig("Files", 25572))
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	fake := newFakeDocker()
	fake.seedContainer(server.ID, docker.ServerContainer{State: "exited"})
	fake.seedNestedFile(server.ID, "world/level.dat", []byte{0x00, 0x01, 0x02})
	fake.seedNestedFile(server.ID, "bad-utf8.txt", []byte{0xff, 0xfe})
	svc := NewService(ctx, store, fake, nil, nil)

	for _, p := range []string{"world/level.dat", "bad-utf8.txt"} {
		if _, err := svc.ReadTextFile(ctx, server.ID, p); !errors.Is(err, ErrBinaryFile) {
			t.Errorf("ReadTextFile(%s) error = %v, want ErrBinaryFile", p, err)
		}
	}
	if err := svc.WriteTextFile(ctx, server.ID, "x.txt", string([]byte{0x00}), sha256Hex(nil)); !errors.Is(err, ErrBinaryFile) {
		t.Errorf("WriteTextFile(binary) error = %v, want ErrBinaryFile", err)
	}
}

func TestDownloadAndUploadFiles(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	server, err := store.Create(ctx, testConfig("Files", 25572))
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	fake := newFakeDocker()
	fake.seedContainer(server.ID, docker.ServerContainer{State: "running"})
	jar := []byte{0x50, 0x4b, 0x03, 0x04, 0x00}
	fake.seedNestedFile(server.ID, "mods/existing.jar", jar)
	svc := NewService(ctx, store, fake, nil, nil)

	content, name, err := svc.DownloadFile(ctx, server.ID, "mods/existing.jar")
	if err != nil {
		t.Fatalf("DownloadFile() error = %v", err)
	}
	if name != "existing.jar" || string(content) != string(jar) {
		t.Errorf("download = %q name %q", content, name)
	}

	if err := svc.UploadFile(ctx, server.ID, "mods", "new-plugin.jar", []byte("jar-bytes")); err != nil {
		t.Fatalf("UploadFile() error = %v", err)
	}
	content, _, err = svc.DownloadFile(ctx, server.ID, "mods/new-plugin.jar")
	if err != nil || string(content) != "jar-bytes" {
		t.Errorf("uploaded content = %q err=%v", content, err)
	}

	if _, _, err := svc.DownloadFile(ctx, server.ID, "mods/missing.jar"); !errors.Is(err, ErrFileNotFound) {
		t.Errorf("DownloadFile(missing) error = %v, want ErrFileNotFound", err)
	}
}

func TestFilesPathValidationAndSymlinkGuard(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	server, err := store.Create(ctx, testConfig("Files", 25572))
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	fake := newFakeDocker()
	fake.seedContainer(server.ID, docker.ServerContainer{State: "exited"})
	fake.seedSymlink(server.ID, "linkdir")
	fake.seedNestedFile(server.ID, "linkdir/passwd", []byte("secret"))
	svc := NewService(ctx, store, fake, nil, nil)

	for _, p := range []string{"../etc/passwd", "/etc/passwd", "a//b", "a/../b", `a\b`, ""} {
		if _, err := svc.ReadTextFile(ctx, server.ID, p); !errors.Is(err, ErrInvalidFileRequest) {
			t.Errorf("ReadTextFile(%q) error = %v, want ErrInvalidFileRequest", p, err)
		}
	}
	for _, p := range []string{"../etc/passwd", "/etc/passwd", "a//b", "a/../b", `a\b`} {
		if _, err := svc.ListFiles(ctx, server.ID, p); !errors.Is(err, ErrInvalidFileRequest) {
			t.Errorf("ListFiles(%q) error = %v, want ErrInvalidFileRequest", p, err)
		}
	}
	if _, err := svc.ListFiles(ctx, server.ID, ""); err != nil {
		t.Errorf("ListFiles(root) error = %v, want nil (empty is root)", err)
	}

	if _, err := svc.ReadTextFile(ctx, server.ID, "linkdir/passwd"); !errors.Is(err, docker.ErrServerSymlink) {
		t.Errorf("ReadTextFile(symlink path) error = %v, want ErrServerSymlink", err)
	}
	if err := svc.UploadFile(ctx, server.ID, "linkdir", "evil.txt", []byte("x")); !errors.Is(err, docker.ErrServerSymlink) {
		t.Errorf("UploadFile(symlink dir) error = %v, want ErrServerSymlink", err)
	}
	if err := svc.UploadFile(ctx, server.ID, "", "../evil.txt", []byte("x")); !errors.Is(err, ErrInvalidFileRequest) {
		t.Errorf("UploadFile(bad filename) error = %v, want ErrInvalidFileRequest", err)
	}
}
