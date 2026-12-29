package servers

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/RobStar11/mc-panel/internal/docker"
)

const (
	DefaultLogTail     = 200
	MaxLogTail         = 2000
	MaxLogSearchLength = 200
	MaxCommandLength   = 1024
)

// LogOptions controls the server log stream and server-side filtering.
type LogOptions struct {
	Tail   int
	Search string
}

// LogLine is one server log line sent to the client.
type LogLine struct {
	Stream string `json:"stream"`
	Line   string `json:"line"`
}

// StreamLogs validates options, verifies the server and container, and streams
// filtered Docker log lines. ready runs once the Docker stream is open.
func (s *Service) StreamLogs(
	ctx context.Context,
	id int64,
	opts LogOptions,
	ready func(),
	emit func(LogLine) error,
) error {
	if opts.Tail == 0 {
		opts.Tail = DefaultLogTail
	}
	if opts.Tail < 1 || opts.Tail > MaxLogTail ||
		utf8.RuneCountInString(opts.Search) > MaxLogSearchLength ||
		hasControlRune(opts.Search) {
		return ErrInvalidLogOptions
	}
	if _, err := s.store.Get(ctx, id); err != nil {
		return err
	}
	if s.docker == nil {
		return ErrDockerUnavailable
	}
	stream, err := s.docker.OpenServerLogs(ctx, id, docker.LogOptions{
		Follow: true,
		Tail:   opts.Tail,
	})
	if err != nil {
		return dockerOpError(err)
	}
	defer stream.Close()

	if ready != nil {
		ready()
	}
	search := strings.ToLower(opts.Search)
	for line := range stream.Lines() {
		if search != "" && !strings.Contains(strings.ToLower(line.Line), search) {
			continue
		}
		if err := emit(LogLine{Stream: line.Stream, Line: line.Line}); err != nil {
			return err
		}
	}
	if err := stream.Wait(); err != nil {
		return dockerOpError(err)
	}
	return nil
}

// SendCommand validates the command and sends it to a running server through
// the container console helper. The command text is never included in errors.
func (s *Service) SendCommand(ctx context.Context, id int64, raw string) error {
	command, err := validateCommand(raw)
	if err != nil {
		return err
	}
	if _, err := s.store.Get(ctx, id); err != nil {
		return err
	}
	if s.docker == nil {
		return ErrDockerUnavailable
	}
	info, err := s.docker.InspectServerContainer(ctx, id)
	if err != nil {
		return dockerOpError(err)
	}
	if info.State != "running" {
		return ErrServerNotRunning
	}
	if err := s.docker.SendServerCommand(ctx, id, command); err != nil {
		if errors.Is(err, docker.ErrConsoleUnavailable) {
			return ErrConsoleUnavailable
		}
		if errors.Is(err, docker.ErrNotRunning) {
			return ErrServerNotRunning
		}
		return dockerOpError(err)
	}
	return nil
}

func validateCommand(raw string) (string, error) {
	command := strings.TrimSpace(raw)
	if command == "" || utf8.RuneCountInString(command) > MaxCommandLength || hasControlRune(command) {
		return "", ErrInvalidCommand
	}
	return command, nil
}
