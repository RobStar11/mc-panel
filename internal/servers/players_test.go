package servers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RobStar11/mc-panel/internal/docker"
)

const steveUUID = "11111111-2222-3333-4444-555555555555"

func seedRunning(t *testing.T, fake *fakeDocker, id int64) {
	t.Helper()
	fake.seedContainer(id, docker.ServerContainer{State: "running"})
}

func seedStopped(t *testing.T, fake *fakeDocker, id int64) {
	t.Helper()
	fake.seedContainer(id, docker.ServerContainer{State: "exited"})
}

func TestModerationRunningSendsConsoleCommands(t *testing.T) {
	tests := []struct {
		name    string
		input   ModerationInput
		command string
	}{
		{"kick", ModerationInput{Action: "kick", Target: "Steve"}, "kick Steve"},
		{"op", ModerationInput{Action: "op", Target: "Steve"}, "op Steve"},
		{"deop", ModerationInput{Action: "deop", Target: "Steve"}, "deop Steve"},
		{"whitelist add", ModerationInput{Action: "whitelist_add", Target: "Steve"}, "whitelist add Steve"},
		{"whitelist remove", ModerationInput{Action: "whitelist_remove", Target: "Steve"}, "whitelist remove Steve"},
		{"ban with reason", ModerationInput{Action: "ban", Target: "Steve", Reason: "griefing spawn"}, "ban Steve griefing spawn"},
		{"ban without reason", ModerationInput{Action: "ban", Target: "Steve"}, "ban Steve"},
		{"pardon", ModerationInput{Action: "pardon", Target: "Steve"}, "pardon Steve"},
		{"ban ip", ModerationInput{Action: "ban_ip", Target: "203.0.113.7", Reason: "spam bot"}, "ban-ip 203.0.113.7 spam bot"},
		{"pardon ip", ModerationInput{Action: "pardon_ip", Target: "203.0.113.7"}, "pardon-ip 203.0.113.7"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			store := testStore(t)
			server, err := store.Create(ctx, testConfig("Players", 25571))
			if err != nil {
				t.Fatalf("store.Create() error = %v", err)
			}
			fake := newFakeDocker()
			seedRunning(t, fake, server.ID)
			svc := NewService(ctx, store, fake, nil, nil)

			if err := svc.Moderate(ctx, server.ID, tt.input); err != nil {
				t.Fatalf("Moderate() error = %v", err)
			}
			if len(fake.sentCommands) != 1 || fake.sentCommands[0] != tt.command {
				t.Errorf("sent commands = %v, want [%q]", fake.sentCommands, tt.command)
			}
			if len(fake.writtenFiles) != 0 {
				t.Errorf("written files = %v, want none while running", fake.writtenFiles)
			}
		})
	}
}

func TestModerationValidation(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	server, err := store.Create(ctx, testConfig("Players", 25571))
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	fake := newFakeDocker()
	seedStopped(t, fake, server.ID)
	svc := NewService(ctx, store, fake, nil, nil)

	invalid := []ModerationInput{
		{Action: "explode", Target: "Steve"},
		{Action: "kick", Target: "ab"},
		{Action: "kick", Target: "Bad Name!"},
		{Action: "kick", Target: strings.Repeat("a", 17)},
		{Action: "ban_ip", Target: "999.1.1.1"},
		{Action: "ban_ip", Target: "0.0.0.0"},
		{Action: "ban", Target: "Steve", Reason: strings.Repeat("r", 201)},
		{Action: "ban", Target: "Steve", Reason: "bad\nreason"},
		{Action: "", Target: "Steve"},
		{Action: "op", Target: ""},
	}
	for _, input := range invalid {
		if err := svc.Moderate(ctx, server.ID, input); !errors.Is(err, ErrInvalidModeration) {
			t.Errorf("Moderate(%+v) error = %v, want ErrInvalidModeration", input, err)
		}
	}
	if len(fake.sentCommands) != 0 || len(fake.writtenFiles) != 0 {
		t.Errorf("invalid input caused docker calls: commands=%v writes=%v", fake.sentCommands, fake.writtenFiles)
	}
}

func usercacheFile() []byte {
	return []byte(`[{"name":"Steve","uuid":"` + steveUUID + `","expiresOn":"2099-01-01 00:00:00 +0000"}]`)
}

func TestModerationStoppedWhitelistAddEditsFileAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	server, err := store.Create(ctx, testConfig("Players", 25571))
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	fake := newFakeDocker()
	seedStopped(t, fake, server.ID)
	fake.seedFile(server.ID, "/data/usercache.json", usercacheFile())
	fake.seedFile(server.ID, "/data/server.properties", []byte("white-list=false\nmotd=Hello\n"))
	svc := NewService(ctx, store, fake, nil, nil)

	for i := 0; i < 2; i++ {
		if err := svc.Moderate(ctx, server.ID, ModerationInput{Action: "whitelist_add", Target: "steve"}); err != nil {
			t.Fatalf("Moderate() error = %v", err)
		}
	}

	entries := readEntriesForTest(t, fake.snapshotFile(server.ID, "/data/whitelist.json"))
	if len(entries) != 1 || entries[0]["uuid"] != steveUUID || entries[0]["name"] != "Steve" {
		t.Errorf("whitelist entries = %v, want single Steve entry with usercache uuid/name case", entries)
	}
	props := string(fake.snapshotFile(server.ID, "/data/server.properties"))
	if !strings.Contains(props, "white-list=true\n") || !strings.Contains(props, "motd=Hello\n") {
		t.Errorf("server.properties = %q, want white-list flipped and motd preserved", props)
	}
	if len(fake.sentCommands) != 0 {
		t.Errorf("sent commands = %v, want none while stopped", fake.sentCommands)
	}
}

func TestModerationStoppedBansPardonsAndOps(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	server, err := store.Create(ctx, testConfig("Players", 25571))
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	fake := newFakeDocker()
	seedStopped(t, fake, server.ID)
	fake.seedFile(server.ID, "/data/usercache.json", usercacheFile())
	fake.seedFile(server.ID, "/data/banned-players.json", []byte(`[{"uuid":"99999999-8888-7777-6666-555555555555","name":"Other","created":"2026-01-01 00:00:00 +0000","source":"Server","expires":"forever","reason":"old"}]`))
	fake.seedFile(server.ID, "/data/banned-ips.json", []byte(`[{"ip":"198.51.100.9","created":"2026-01-01 00:00:00 +0000","source":"Server","expires":"forever","reason":"old"}]`))
	svc := NewService(ctx, store, fake, nil, nil)

	moderate := func(input ModerationInput) {
		t.Helper()
		if err := svc.Moderate(ctx, server.ID, input); err != nil {
			t.Fatalf("Moderate(%+v) error = %v", input, err)
		}
	}

	moderate(ModerationInput{Action: "op", Target: "Steve"})
	ops := readEntriesForTest(t, fake.snapshotFile(server.ID, "/data/ops.json"))
	if len(ops) != 1 || ops[0]["name"] != "Steve" || ops[0]["level"] != float64(4) {
		t.Errorf("ops entries = %v, want Steve level 4", ops)
	}

	moderate(ModerationInput{Action: "ban", Target: "Steve", Reason: "griefing"})
	banned := readEntriesForTest(t, fake.snapshotFile(server.ID, "/data/banned-players.json"))
	if len(banned) != 2 {
		t.Fatalf("banned players = %v, want existing Other plus Steve", banned)
	}
	var steve map[string]any
	for _, e := range banned {
		if e["name"] == "Steve" {
			steve = e
		}
	}
	if steve == nil || steve["uuid"] != steveUUID || steve["reason"] != "griefing" || steve["expires"] != "forever" || steve["source"] != "mc-panel" {
		t.Errorf("steve ban entry = %v", steve)
	}

	moderate(ModerationInput{Action: "ban_ip", Target: "203.0.113.7"})
	ips := readEntriesForTest(t, fake.snapshotFile(server.ID, "/data/banned-ips.json"))
	if len(ips) != 2 || ips[1]["ip"] != "203.0.113.7" || ips[1]["reason"] != "Banned by an operator" {
		t.Errorf("banned ips = %v, want existing plus new with default reason", ips)
	}

	moderate(ModerationInput{Action: "pardon", Target: "Steve"})
	moderate(ModerationInput{Action: "pardon_ip", Target: "203.0.113.7"})
	moderate(ModerationInput{Action: "deop", Target: "Steve"})
	if got := readEntriesForTest(t, fake.snapshotFile(server.ID, "/data/banned-players.json")); len(got) != 1 || got[0]["name"] != "Other" {
		t.Errorf("after pardon banned players = %v, want only Other", got)
	}
	if got := readEntriesForTest(t, fake.snapshotFile(server.ID, "/data/banned-ips.json")); len(got) != 1 {
		t.Errorf("after pardon-ip banned ips = %v, want only existing", got)
	}
	if got := readEntriesForTest(t, fake.snapshotFile(server.ID, "/data/ops.json")); len(got) != 0 || string(fake.snapshotFile(server.ID, "/data/ops.json")) == "" {
		t.Errorf("after deop ops = %v", got)
	}
}

func TestModerationStoppedKickAndRemoveMissing(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	server, err := store.Create(ctx, testConfig("Players", 25571))
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	fake := newFakeDocker()
	seedStopped(t, fake, server.ID)
	svc := NewService(ctx, store, fake, nil, nil)

	if err := svc.Moderate(ctx, server.ID, ModerationInput{Action: "kick", Target: "Steve"}); !errors.Is(err, ErrServerNotRunning) {
		t.Fatalf("kick stopped error = %v, want ErrServerNotRunning", err)
	}
	// Removing an absent entry is an idempotent no-op success without writes.
	if err := svc.Moderate(ctx, server.ID, ModerationInput{Action: "whitelist_remove", Target: "Ghost"}); err != nil {
		t.Fatalf("whitelist_remove missing error = %v", err)
	}
	if err := svc.Moderate(ctx, server.ID, ModerationInput{Action: "pardon", Target: "Ghost"}); err != nil {
		t.Fatalf("pardon missing error = %v", err)
	}
	if len(fake.writtenFiles) != 0 {
		t.Errorf("written files = %v, want none for no-op removals", fake.writtenFiles)
	}
}

func TestModerationStoppedResolvesUUIDViaPlayerDB(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/player/minecraft/Alex" {
			t.Errorf("playerdb path = %s, want /player/minecraft/Alex", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":{"player":{"username":"Alex","id":"` + strings.ReplaceAll(steveUUID, "-", "") + `"}}}`))
	}))
	defer api.Close()

	ctx := context.Background()
	store := testStore(t)
	server, err := store.Create(ctx, testConfig("Players", 25571))
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	fake := newFakeDocker()
	seedStopped(t, fake, server.ID)
	svc := NewService(ctx, store, fake, nil, nil)
	svc.playerDBBaseURL = api.URL

	if err := svc.Moderate(ctx, server.ID, ModerationInput{Action: "whitelist_add", Target: "Alex"}); err != nil {
		t.Fatalf("Moderate() error = %v", err)
	}
	entries := readEntriesForTest(t, fake.snapshotFile(server.ID, "/data/whitelist.json"))
	if len(entries) != 1 || entries[0]["uuid"] != steveUUID || entries[0]["name"] != "Alex" {
		t.Errorf("whitelist entries = %v, want Alex with dashed uuid from PlayerDB", entries)
	}
}

func TestModerationStoppedUnknownPlayerFails(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer api.Close()

	ctx := context.Background()
	store := testStore(t)
	server, err := store.Create(ctx, testConfig("Players", 25571))
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	fake := newFakeDocker()
	seedStopped(t, fake, server.ID)
	svc := NewService(ctx, store, fake, nil, nil)
	svc.playerDBBaseURL = api.URL

	err = svc.Moderate(ctx, server.ID, ModerationInput{Action: "op", Target: "Ghost"})
	if !errors.Is(err, ErrPlayerUnknown) {
		t.Fatalf("error = %v, want ErrPlayerUnknown", err)
	}
	if len(fake.writtenFiles) != 0 {
		t.Errorf("written files = %v, want none when UUID cannot be resolved", fake.writtenFiles)
	}
}

func TestGetPlayersRunningParsesOnlineList(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	server, err := store.Create(ctx, testConfig("Players", 25571))
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	fake := newFakeDocker()
	seedRunning(t, fake, server.ID)
	fake.seedFile(server.ID, "/data/whitelist.json", []byte(`[{"uuid":"`+steveUUID+`","name":"Steve"}]`))
	fake.seedFile(server.ID, "/data/ops.json", []byte(`[{"uuid":"`+steveUUID+`","name":"Steve","level":4,"bypassesPlayerLimit":false}]`))
	fake.seedFile(server.ID, "/data/banned-players.json", []byte(`[{"uuid":"u2","name":"Griefer","created":"2026-01-01 00:00:00 +0000","source":"Server","expires":"forever","reason":"x"}]`))
	fake.seedFile(server.ID, "/data/banned-ips.json", []byte(`[{"ip":"203.0.113.7","created":"2026-01-01 00:00:00 +0000","source":"Server","expires":"forever","reason":"x"}]`))
	fake.logLines = []docker.LogLine{
		{Stream: "stdout", Line: "[12:00:00] [Server thread/INFO]: There are 2 of a max of 20 players online: Steve, Alex"},
	}
	svc := NewService(ctx, store, fake, nil, nil)

	got, err := svc.GetPlayers(ctx, server.ID)
	if err != nil {
		t.Fatalf("GetPlayers() error = %v", err)
	}
	if !got.Running || len(got.Online) != 2 || got.Online[0] != "Steve" || got.Online[1] != "Alex" {
		t.Errorf("online = %+v, want running with [Steve Alex]", got)
	}
	if len(got.Whitelist) != 1 || got.Whitelist[0] != "Steve" || len(got.Ops) != 1 ||
		len(got.BannedPlayers) != 1 || got.BannedPlayers[0] != "Griefer" ||
		len(got.BannedIPs) != 1 || got.BannedIPs[0] != "203.0.113.7" {
		t.Errorf("lists = %+v", got)
	}
	foundList := false
	for _, c := range fake.sentCommands {
		if c == "list" {
			foundList = true
		}
	}
	if !foundList {
		t.Errorf("sent commands = %v, want a list command", fake.sentCommands)
	}
}

func TestGetPlayersStoppedMissingFilesAreEmptyLists(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	server, err := store.Create(ctx, testConfig("Players", 25571))
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	fake := newFakeDocker()
	seedStopped(t, fake, server.ID)
	svc := NewService(ctx, store, fake, nil, nil)

	got, err := svc.GetPlayers(ctx, server.ID)
	if err != nil {
		t.Fatalf("GetPlayers() error = %v", err)
	}
	if got.Running || got.Online == nil || got.Whitelist == nil || got.Ops == nil || got.BannedPlayers == nil || got.BannedIPs == nil {
		t.Errorf("players = %+v, want stopped with empty non-nil lists", got)
	}
	if len(fake.sentCommands) != 0 {
		t.Errorf("sent commands = %v, want none while stopped", fake.sentCommands)
	}
}

func readEntriesForTest(t *testing.T, content []byte) []map[string]any {
	t.Helper()
	var entries []map[string]any
	if len(content) == 0 {
		return nil
	}
	if err := json.Unmarshal(content, &entries); err != nil {
		t.Fatalf("unmarshal entries %q: %v", content, err)
	}
	return entries
}
