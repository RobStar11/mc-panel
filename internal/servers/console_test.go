package servers

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/RobStar11/mc-panel/internal/docker"
)

func TestStreamLogsFiltersLinesAndOpensDockerStream(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	server, err := store.Create(ctx, testConfig("Logs", 25570))
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	fake := newFakeDocker()
	fake.logLines = []docker.LogLine{
		{Stream: "stdout", Line: "Starting server"},
		{Stream: "stdout", Line: "Hello Needle"},
		{Stream: "stderr", Line: "needle warning"},
	}
	svc := NewService(ctx, store, fake, nil, nil)

	readyCalled := false
	var got []LogLine
	err = svc.StreamLogs(ctx, server.ID, LogOptions{Tail: 50, Search: "NEEDLE"},
		func() {
			if len(got) != 0 {
				t.Errorf("ready called after lines emitted")
			}
			readyCalled = true
		},
		func(line LogLine) error {
			if !readyCalled {
				t.Errorf("emit called before ready")
			}
			got = append(got, line)
			return nil
		},
	)
	if err != nil {
		t.Fatalf("StreamLogs() error = %v", err)
	}
	if !readyCalled {
		t.Error("ready was not called")
	}
	want := []LogLine{
		{Stream: "stdout", Line: "Hello Needle"},
		{Stream: "stderr", Line: "needle warning"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("lines = %+v, want %+v", got, want)
	}
	if fake.lastLogID != server.ID || !fake.lastLogOpts.Follow || fake.lastLogOpts.Tail != 50 {
		t.Errorf("docker logs call = id %d opts %+v", fake.lastLogID, fake.lastLogOpts)
	}
}

func TestStreamLogsDefaultsAndValidation(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	server, err := store.Create(ctx, testConfig("Logs", 25570))
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	fake := newFakeDocker()
	svc := NewService(ctx, store, fake, nil, nil)
	emit := func(LogLine) error { return nil }

	if err := svc.StreamLogs(ctx, server.ID, LogOptions{}, nil, emit); err != nil {
		t.Fatalf("StreamLogs(default) error = %v", err)
	}
	if fake.lastLogOpts.Tail != DefaultLogTail {
		t.Errorf("default tail = %d, want %d", fake.lastLogOpts.Tail, DefaultLogTail)
	}

	for _, opts := range []LogOptions{
		{Tail: -1},
		{Tail: MaxLogTail + 1},
		{Search: strings.Repeat("a", MaxLogSearchLength+1)},
		{Search: "bad\nsearch"},
	} {
		err := svc.StreamLogs(ctx, server.ID, opts, nil, emit)
		if !errors.Is(err, ErrInvalidLogOptions) {
			t.Errorf("StreamLogs(%+v) error = %v, want ErrInvalidLogOptions", opts, err)
		}
	}

	missingStore := testStore(t)
	svc = NewService(ctx, missingStore, fake, nil, nil)
	if err := svc.StreamLogs(ctx, 999, LogOptions{}, nil, emit); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing server error = %v, want ErrNotFound", err)
	}

	noDocker := NewService(ctx, store, nil, nil, nil)
	if err := noDocker.StreamLogs(ctx, server.ID, LogOptions{}, nil, emit); !errors.Is(err, ErrDockerUnavailable) {
		t.Errorf("nil docker error = %v, want ErrDockerUnavailable", err)
	}
}

func TestStreamLogsErrors(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	server, err := store.Create(ctx, testConfig("Logs", 25570))
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}
	emit := func(LogLine) error { return nil }

	t.Run("container not found", func(t *testing.T) {
		fake := newFakeDocker()
		fake.logOpenErr = docker.ErrContainerNotFound
		svc := NewService(ctx, store, fake, nil, nil)
		if err := svc.StreamLogs(ctx, server.ID, LogOptions{}, nil, emit); !errors.Is(err, ErrContainerNotFound) {
			t.Errorf("error = %v, want ErrContainerNotFound", err)
		}
	})

	t.Run("not owned", func(t *testing.T) {
		fake := newFakeDocker()
		fake.logOpenErr = docker.ErrNotOwned
		svc := NewService(ctx, store, fake, nil, nil)
		if err := svc.StreamLogs(ctx, server.ID, LogOptions{}, nil, emit); !errors.Is(err, docker.ErrNotOwned) {
			t.Errorf("error = %v, want ErrNotOwned", err)
		}
	})

	t.Run("stream error", func(t *testing.T) {
		fake := newFakeDocker()
		fake.logWaitErr = errors.New("stream broke")
		svc := NewService(ctx, store, fake, nil, nil)
		if err := svc.StreamLogs(ctx, server.ID, LogOptions{}, nil, emit); !errors.Is(err, ErrDockerOperation) {
			t.Errorf("error = %v, want ErrDockerOperation", err)
		}
	})

	t.Run("emit error stops stream", func(t *testing.T) {
		fake := newFakeDocker()
		fake.logLines = []docker.LogLine{{Stream: "stdout", Line: "one"}, {Stream: "stdout", Line: "two"}}
		svc := NewService(ctx, store, fake, nil, nil)
		stop := errors.New("client gone")
		calls := 0
		err := svc.StreamLogs(ctx, server.ID, LogOptions{}, nil, func(LogLine) error {
			calls++
			return stop
		})
		if !errors.Is(err, stop) || calls != 1 {
			t.Errorf("error = %v, calls = %d, want stop after 1", err, calls)
		}
	})
}

func TestSendCommand(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	server, err := store.Create(ctx, testConfig("Console", 25570))
	if err != nil {
		t.Fatalf("store.Create() error = %v", err)
	}

	t.Run("sends trimmed command to running container", func(t *testing.T) {
		fake := newFakeDocker()
		seedMatchingContainer(fake, server, "running")
		svc := NewService(ctx, store, fake, nil, nil)
		if err := svc.SendCommand(ctx, server.ID, "  say hello  "); err != nil {
			t.Fatalf("SendCommand() error = %v", err)
		}
		if !slices.Equal(fake.sentCommands, []string{"say hello"}) {
			t.Errorf("sent commands = %v", fake.sentCommands)
		}
		if fake.lastSendID != server.ID {
			t.Errorf("send id = %d, want %d", fake.lastSendID, server.ID)
		}
	})

	t.Run("validates command before touching docker", func(t *testing.T) {
		for _, command := range []string{
			"",
			"   ",
			"say\nhello",
			"say\rhello",
			"say\x00hello",
			strings.Repeat("a", MaxCommandLength+1),
		} {
			fake := newFakeDocker()
			svc := NewService(ctx, store, fake, nil, nil)
			err := svc.SendCommand(ctx, server.ID, command)
			if !errors.Is(err, ErrInvalidCommand) {
				t.Errorf("SendCommand(%q) error = %v, want ErrInvalidCommand", command, err)
			}
			if len(fake.snapshotCalls()) != 0 {
				t.Errorf("SendCommand(%q) called docker: %v", command, fake.snapshotCalls())
			}
		}
	})

	t.Run("missing server and docker", func(t *testing.T) {
		fake := newFakeDocker()
		svc := NewService(ctx, store, fake, nil, nil)
		if err := svc.SendCommand(ctx, 999, "list"); !errors.Is(err, ErrNotFound) {
			t.Errorf("missing server error = %v, want ErrNotFound", err)
		}
		noDocker := NewService(ctx, store, nil, nil, nil)
		if err := noDocker.SendCommand(ctx, server.ID, "list"); !errors.Is(err, ErrDockerUnavailable) {
			t.Errorf("nil docker error = %v, want ErrDockerUnavailable", err)
		}
	})

	t.Run("stopped or missing container", func(t *testing.T) {
		fake := newFakeDocker()
		seedMatchingContainer(fake, server, "exited")
		svc := NewService(ctx, store, fake, nil, nil)
		if err := svc.SendCommand(ctx, server.ID, "list"); !errors.Is(err, ErrServerNotRunning) {
			t.Errorf("stopped error = %v, want ErrServerNotRunning", err)
		}
		if len(fake.sentCommands) != 0 {
			t.Errorf("sent commands on stopped server = %v", fake.sentCommands)
		}

		empty := newFakeDocker()
		svc = NewService(ctx, store, empty, nil, nil)
		if err := svc.SendCommand(ctx, server.ID, "list"); !errors.Is(err, ErrContainerNotFound) {
			t.Errorf("missing container error = %v, want ErrContainerNotFound", err)
		}
	})

	t.Run("docker errors mapping", func(t *testing.T) {
		cases := []struct {
			name    string
			docker  error
			wantErr error
		}{
			{"console unavailable", docker.ErrConsoleUnavailable, ErrConsoleUnavailable},
			{"container stopped race", docker.ErrNotRunning, ErrServerNotRunning},
			{"not owned", docker.ErrNotOwned, docker.ErrNotOwned},
			{"other", errors.New("boom"), ErrDockerOperation},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				fake := newFakeDocker()
				seedMatchingContainer(fake, server, "running")
				fake.sendErr = tc.docker
				svc := NewService(ctx, store, fake, nil, nil)
				err := svc.SendCommand(ctx, server.ID, "say secret-token")
				if !errors.Is(err, tc.wantErr) {
					t.Errorf("error = %v, want %v", err, tc.wantErr)
				}
				if strings.Contains(err.Error(), "secret-token") {
					t.Errorf("error leaked command: %v", err)
				}
			})
		}
	})
}

func TestConsoleErrorCodes(t *testing.T) {
	cases := map[error]string{
		ErrInvalidLogOptions:  "invalid_request",
		ErrInvalidCommand:     "invalid_command",
		ErrConsoleUnavailable: "console_unavailable",
	}
	for err, want := range cases {
		if got := ErrorCode(fmt.Errorf("wrapped: %w", err)); got != want {
			t.Errorf("ErrorCode(%v) = %q, want %q", err, got, want)
		}
	}
}
