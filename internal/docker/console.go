package docker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

const (
	maxLogLineBytes        = 16 * 1024
	consoleExecTimeout     = 10 * time.Second
	consoleExecPollPeriod  = 50 * time.Millisecond
	defaultConsoleExecUser = "1000"
)

var (
	// ErrConsoleUnavailable is returned when the container cannot accept
	// console commands through the named-pipe helper.
	ErrConsoleUnavailable = errors.New("console unavailable")
	// ErrNotRunning is returned when a command targets a non-running container.
	ErrNotRunning = errors.New("container is not running")
)

// LogOptions controls the Docker log stream.
type LogOptions struct {
	Follow bool
	Tail   int
}

// LogLine is one server log line with its originating Docker stream.
type LogLine struct {
	Stream string `json:"stream"`
	Line   string `json:"line"`
}

// LogStream is an open, parsed server log stream.
type LogStream interface {
	Lines() <-chan LogLine
	Wait() error
	Close() error
}

// OpenServerLogs verifies ownership and opens the container log stream.
func (c *Client) OpenServerLogs(ctx context.Context, serverID int64, opts LogOptions) (LogStream, error) {
	inspect, err := c.inspectServerContainer(ctx, serverID)
	if err != nil {
		return nil, err
	}
	tail := opts.Tail
	if tail <= 0 {
		tail = 200
	}
	streamCtx, cancel := context.WithCancel(ctx)
	result, err := c.api.ContainerLogs(streamCtx, inspect.ID, client.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Follow:     opts.Follow,
		Tail:       strconv.Itoa(tail),
	})
	if err != nil {
		cancel()
		return nil, fmt.Errorf("open logs for server %d: %w", serverID, err)
	}

	stream := &serverLogStream{
		result: result,
		lines:  make(chan LogLine, 64),
		done:   make(chan struct{}),
		cancel: cancel,
	}
	go stream.run(streamCtx)
	return stream, nil
}

type serverLogStream struct {
	result    client.ContainerLogsResult
	lines     chan LogLine
	done      chan struct{}
	cancel    context.CancelFunc
	closeOnce sync.Once
	err       error
}

func (s *serverLogStream) Lines() <-chan LogLine { return s.lines }

func (s *serverLogStream) Wait() error {
	<-s.done
	return s.err
}

func (s *serverLogStream) Close() error {
	s.closeOnce.Do(func() {
		s.cancel()
		_ = s.result.Close()
	})
	return nil
}

func (s *serverLogStream) run(ctx context.Context) {
	out := &logLineWriter{stream: "stdout", ctx: ctx, lines: s.lines}
	errOut := &logLineWriter{stream: "stderr", ctx: ctx, lines: s.lines}
	_, copyErr := stdcopy.StdCopy(out, errOut, s.result)
	if finishErr := out.finish(); copyErr == nil {
		copyErr = finishErr
	}
	if finishErr := errOut.finish(); copyErr == nil {
		copyErr = finishErr
	}
	if ctx.Err() != nil {
		copyErr = nil
	}
	s.err = copyErr
	close(s.lines)
	close(s.done)
}

type logLineWriter struct {
	stream string
	ctx    context.Context
	lines  chan<- LogLine
	buf    []byte
}

func (w *logLineWriter) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		if i := bytes.IndexByte(p, '\n'); i >= 0 {
			w.buf = append(w.buf, p[:i]...)
			if err := w.emit(); err != nil {
				return written, err
			}
			written += i + 1
			p = p[i+1:]
			continue
		}
		w.buf = append(w.buf, p...)
		written += len(p)
		p = nil
		if len(w.buf) >= maxLogLineBytes {
			if err := w.emit(); err != nil {
				return written, err
			}
		}
	}
	return written, nil
}

func (w *logLineWriter) finish() error {
	if len(w.buf) == 0 {
		return nil
	}
	return w.emit()
}

func (w *logLineWriter) emit() error {
	if !utf8.Valid(w.buf) {
		w.buf = bytes.ToValidUTF8(w.buf, []byte("\uFFFD"))
	}
	line := strings.TrimSuffix(string(w.buf), "\r")
	w.buf = w.buf[:0]
	select {
	case w.lines <- LogLine{Stream: w.stream, Line: line}:
		return nil
	case <-w.ctx.Done():
		return w.ctx.Err()
	}
}

// SendServerCommand runs the image console helper inside the container with
// the command as a single argv element (no shell).
func (c *Client) SendServerCommand(ctx context.Context, serverID int64, command string) error {
	inspect, err := c.inspectServerContainer(ctx, serverID)
	if err != nil {
		return err
	}
	if inspect.State == nil || string(inspect.State.Status) != string(container.StateRunning) {
		return ErrNotRunning
	}
	env := inspectEnv(inspect)
	if env[ConsolePipeEnv] != "true" {
		return fmt.Errorf("%w: %s is not enabled", ErrConsoleUnavailable, ConsolePipeEnv)
	}
	user := env["UID"]
	if user == "" {
		user = defaultConsoleExecUser
	}

	created, err := c.api.ExecCreate(ctx, inspect.ID, client.ExecCreateOptions{
		User: user,
		Cmd:  []string{ConsoleCommandPath, command},
	})
	if err != nil {
		return fmt.Errorf("create console exec for server %d: %w", serverID, err)
	}
	if _, err := c.api.ExecStart(ctx, created.ID, client.ExecStartOptions{Detach: true}); err != nil {
		return fmt.Errorf("start console exec for server %d: %w", serverID, err)
	}

	execCtx, cancel := context.WithTimeout(ctx, consoleExecTimeout)
	defer cancel()
	for {
		result, err := c.api.ExecInspect(execCtx, created.ID, client.ExecInspectOptions{})
		if err != nil {
			return fmt.Errorf("inspect console exec for server %d: %w", serverID, err)
		}
		if !result.Running {
			if result.ExitCode != 0 {
				return fmt.Errorf("%w: helper exited with code %d", ErrConsoleUnavailable, result.ExitCode)
			}
			return nil
		}
		select {
		case <-execCtx.Done():
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("%w: helper timed out", ErrConsoleUnavailable)
		case <-time.After(consoleExecPollPeriod):
		}
	}
}

func inspectEnv(inspect container.InspectResponse) map[string]string {
	env := make(map[string]string)
	if inspect.Config == nil {
		return env
	}
	for _, entry := range inspect.Config.Env {
		if key, value, ok := strings.Cut(entry, "="); ok {
			env[key] = value
		}
	}
	return env
}
