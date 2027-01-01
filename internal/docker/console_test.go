package docker

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/moby/moby/api/types/container"
)

func writeInspect(w http.ResponseWriter, serverID int64, state container.ContainerState, env []string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(container.InspectResponse{
		ID:   "container-" + strings.TrimSpace(strings.TrimPrefix(ServerContainerName(serverID), "mc-panel-")),
		Name: "/" + ServerContainerName(serverID),
		State: &container.State{
			Status: state,
		},
		Config: &container.Config{
			Image: "itzg/minecraft-server:latest",
			Labels: map[string]string{
				LabelManaged:  "true",
				LabelServerID: strings.TrimSpace(strings.TrimPrefix(ServerContainerName(serverID), "mc-panel-")),
			},
			Env: env,
		},
	})
}

func writeLogFrame(w io.Writer, stream byte, data string) {
	header := make([]byte, 8)
	header[0] = stream
	binary.BigEndian.PutUint32(header[4:], uint32(len(data)))
	_, _ = w.Write(header)
	_, _ = w.Write([]byte(data))
}

func TestOpenServerLogsDemultiplexesAndFlushesLines(t *testing.T) {
	var queryMu sync.Mutex
	var query string
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		switch {
		case r.Method == http.MethodGet && apiPath(r.URL.Path) == "/containers/mc-panel-7/json":
			writeInspect(w, 7, container.StateRunning, []string{"UID=1000", ConsolePipeEnv + "=true"})
		case r.Method == http.MethodGet && apiPath(r.URL.Path) == "/containers/container-7/logs":
			queryMu.Lock()
			query = r.URL.RawQuery
			queryMu.Unlock()
			w.Header().Set("Content-Type", "application/vnd.docker.raw-stream")
			w.WriteHeader(http.StatusOK)
			writeLogFrame(w, 1, "hel")
			writeLogFrame(w, 1, "lo world\r\n")
			writeLogFrame(w, 2, "warning line\n")
			writeLogFrame(w, 1, "partial")
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	stream, err := client.OpenServerLogs(context.Background(), 7, LogOptions{Follow: true, Tail: 200})
	if err != nil {
		t.Fatalf("OpenServerLogs() error = %v", err)
	}
	defer stream.Close()

	var got []LogLine
	for line := range stream.Lines() {
		got = append(got, line)
	}
	if err := stream.Wait(); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	want := []LogLine{
		{Stream: "stdout", Line: "hello world"},
		{Stream: "stderr", Line: "warning line"},
		{Stream: "stdout", Line: "partial"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("lines = %+v, want %+v", got, want)
	}

	queryMu.Lock()
	defer queryMu.Unlock()
	for _, wantQuery := range []string{"stdout=1", "stderr=1", "follow=1", "tail=200"} {
		if !strings.Contains(query, wantQuery) {
			t.Errorf("query = %q, missing %q", query, wantQuery)
		}
	}
}

func TestOpenServerLogsRequiresOwnedContainer(t *testing.T) {
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"No such container"}`))
	})

	_, err := client.OpenServerLogs(context.Background(), 7, LogOptions{Follow: true, Tail: 10})
	if !errors.Is(err, ErrContainerNotFound) {
		t.Fatalf("OpenServerLogs() error = %v, want ErrContainerNotFound", err)
	}
}

func TestSendServerCommandExecutesHelperWithoutShell(t *testing.T) {
	command := "say hello; touch /tmp/should-not-exist"
	var mu sync.Mutex
	var createRequest container.ExecCreateRequest
	var startRequest container.ExecStartRequest
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			writePing(w)
			return
		}
		path := apiPath(r.URL.Path)
		switch {
		case r.Method == http.MethodGet && path == "/containers/mc-panel-7/json":
			writeInspect(w, 7, container.StateRunning, []string{
				"UID=1001", ConsolePipeEnv + "=true",
			})
		case r.Method == http.MethodPost && path == "/containers/container-7/exec":
			if err := json.NewDecoder(r.Body).Decode(&createRequest); err != nil {
				t.Errorf("decode create request: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"Id":"exec-1"}`))
		case r.Method == http.MethodPost && path == "/exec/exec-1/start":
			if err := json.NewDecoder(r.Body).Decode(&startRequest); err != nil {
				t.Errorf("decode start request: %v", err)
			}
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && path == "/exec/exec-1/json":
			zero := 0
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(container.ExecInspectResponse{
				ID: "exec-1", Running: false, ExitCode: &zero,
			})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	if err := client.SendServerCommand(context.Background(), 7, command); err != nil {
		t.Fatalf("SendServerCommand() error = %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if createRequest.User != "1001" {
		t.Errorf("exec user = %q, want 1001", createRequest.User)
	}
	wantCmd := []string{ConsoleCommandPath, command}
	if !slices.Equal(createRequest.Cmd, wantCmd) {
		t.Errorf("exec cmd = %v, want %v", createRequest.Cmd, wantCmd)
	}
	if createRequest.Tty || createRequest.AttachStdin {
		t.Errorf("exec request = %+v, want no tty or stdin", createRequest)
	}
	if !startRequest.Detach {
		t.Errorf("exec start = %+v, want detached", startRequest)
	}
}

func TestSendServerCommandErrors(t *testing.T) {
	tests := []struct {
		name       string
		env        []string
		status     container.ContainerState
		exitCode   int
		wantErr    error
		wantExec   bool
		serverID   int64
		labelOwner bool
	}{
		{
			name:    "pipe disabled",
			env:     []string{"UID=1000"},
			status:  container.StateRunning,
			wantErr: ErrConsoleUnavailable,
		},
		{
			name:     "container stopped",
			env:      []string{"UID=1000", ConsolePipeEnv + "=true"},
			status:   container.StateExited,
			wantErr:  ErrNotRunning,
			wantExec: false,
		},
		{
			name:     "helper exit code",
			env:      []string{"UID=1000", ConsolePipeEnv + "=true"},
			status:   container.StateRunning,
			exitCode: 2,
			wantErr:  ErrConsoleUnavailable,
			wantExec: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			execCalled := false
			client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/_ping") {
					writePing(w)
					return
				}
				path := apiPath(r.URL.Path)
				switch {
				case r.Method == http.MethodGet && path == "/containers/mc-panel-7/json":
					writeInspect(w, 7, tt.status, tt.env)
				case r.Method == http.MethodPost && path == "/containers/container-7/exec":
					execCalled = true
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"Id":"exec-1"}`))
				case r.Method == http.MethodPost && path == "/exec/exec-1/start":
					w.WriteHeader(http.StatusOK)
				case r.Method == http.MethodGet && path == "/exec/exec-1/json":
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(container.ExecInspectResponse{
						ID: "exec-1", Running: false, ExitCode: &tt.exitCode,
					})
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			})

			err := client.SendServerCommand(context.Background(), 7, "list")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("SendServerCommand() error = %v, want %v", err, tt.wantErr)
			}
			if execCalled != tt.wantExec {
				t.Errorf("exec called = %v, want %v", execCalled, tt.wantExec)
			}
		})
	}
}
