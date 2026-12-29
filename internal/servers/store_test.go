package servers

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/RobStar11/mc-panel/internal/database"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, database.Config{
		Driver: database.DriverSQLite,
		DSN:    filepath.Join(t.TempDir(), "panel.db"),
	})
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := database.Migrate(ctx, db, database.DriverSQLite, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("database.Migrate() error = %v", err)
	}
	return NewStore(db, database.DriverSQLite)
}

func testConfig(name string, hostPort int) Config {
	cpu := 1.5
	memory := int64(2 << 30)
	storage := int64(10 << 30)
	return Config{
		Name:    name,
		Type:    "PAPER",
		Version: "LATEST",
		Ports: []Port{
			{ContainerPort: 25565, Protocol: "tcp", HostPort: hostPort},
			{ContainerPort: 25575, Protocol: "tcp", HostPort: hostPort + 1},
		},
		CPULimitCores:     &cpu,
		MemoryLimitBytes:  &memory,
		StorageLimitBytes: &storage,
		Env:               map[string]string{"MAX_PLAYERS": "20", "DIFFICULTY": "hard"},
	}
}

func TestStoreCreateGetListUpdateDelete(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)

	created, err := store.Create(ctx, testConfig("Survival", 25570))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.ID <= 0 || !created.Configured || created.Name != "Survival" {
		t.Fatalf("created = %+v", created)
	}

	got, err := store.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if !reflect.DeepEqual(got, created) {
		t.Errorf("Get() = %+v, want %+v", got, created)
	}

	list, err := store.List(ctx)
	if err != nil || len(list) != 1 || !reflect.DeepEqual(list[0], created) {
		t.Errorf("List() = %+v, %v; want [%+v]", list, err, created)
	}

	updatedCfg := testConfig("Survival 2", 25580)
	updatedCfg.Type = "FABRIC"
	updatedCfg.Env = map[string]string{"MAX_PLAYERS": "30"}
	updatedCfg.StorageLimitBytes = nil
	updated, err := store.Update(ctx, created.ID, updatedCfg)
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.Name != "Survival 2" || updated.Type != "FABRIC" || updated.StorageLimitBytes != nil ||
		len(updated.Ports) != 2 || updated.Env["MAX_PLAYERS"] != "30" || len(updated.Env) != 1 {
		t.Errorf("updated = %+v", updated)
	}
	// The old host port is now available to another server.
	otherCfg := testConfig("Creative", 25570)
	other, err := store.Create(ctx, otherCfg)
	if err != nil {
		t.Fatalf("Create() after port release error = %v", err)
	}

	if err := store.Delete(ctx, other.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if _, err := store.Get(ctx, other.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get() after Delete() error = %v, want ErrNotFound", err)
	}
	if err := store.Delete(ctx, other.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second Delete() error = %v, want ErrNotFound", err)
	}

	// Cascade removes ports and env vars.
	remaining, err := store.List(ctx)
	if err != nil || len(remaining) != 1 {
		t.Fatalf("List() after delete = %+v, %v", remaining, err)
	}
	var portCount, envCount int
	if err := store.db.Get(&portCount, "SELECT COUNT(*) FROM server_ports"); err != nil {
		t.Fatalf("count ports: %v", err)
	}
	if err := store.db.Get(&envCount, "SELECT COUNT(*) FROM server_env_vars"); err != nil {
		t.Fatalf("count env: %v", err)
	}
	if portCount != 2 || envCount != 1 {
		t.Errorf("remaining child rows = ports %d env %d, want 2 and 1", portCount, envCount)
	}
}

func TestStoreKeepsLegacyRowsCompatible(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	result, err := store.db.Exec("INSERT INTO servers (id, name) VALUES (7, 'legacy')")
	if err != nil {
		t.Fatalf("insert legacy row: %v", err)
	}
	if n, _ := result.RowsAffected(); n != 1 {
		t.Fatalf("legacy insert rows = %d", n)
	}

	legacy, err := store.Get(ctx, 7)
	if err != nil {
		t.Fatalf("Get() legacy error = %v", err)
	}
	if legacy.Name != "legacy" || legacy.Configured || legacy.Type != "" || legacy.Version != "" ||
		len(legacy.Ports) != 0 || legacy.Env == nil {
		t.Errorf("legacy = %+v", legacy)
	}
}

func TestStoreRejectsDuplicateNameAndPort(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	first, err := store.Create(ctx, testConfig("Survival", 25570))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	if _, err := store.Create(ctx, testConfig("Survival", 25590)); !errors.Is(err, ErrNameTaken) {
		t.Errorf("duplicate name error = %v, want ErrNameTaken", err)
	}
	if _, err := store.Create(ctx, testConfig("Creative", 25570)); !errors.Is(err, ErrPortInUse) {
		t.Errorf("duplicate port error = %v, want ErrPortInUse", err)
	}
	second, err := store.Create(ctx, testConfig("Creative", 25590))
	if err != nil {
		t.Fatalf("Create() second error = %v", err)
	}
	if _, err := store.Update(ctx, second.ID, testConfig("Survival", 25600)); !errors.Is(err, ErrNameTaken) {
		t.Errorf("update duplicate name error = %v, want ErrNameTaken", err)
	}
	if _, err := store.Update(ctx, second.ID, testConfig("Creative", 25570)); !errors.Is(err, ErrPortInUse) {
		t.Errorf("update duplicate port error = %v, want ErrPortInUse", err)
	}
	if _, err := store.Update(ctx, first.ID+1000, testConfig("Missing", 25700)); !errors.Is(err, ErrNotFound) {
		t.Errorf("update missing error = %v, want ErrNotFound", err)
	}
}
