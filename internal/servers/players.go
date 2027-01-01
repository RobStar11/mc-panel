package servers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/RobStar11/mc-panel/internal/docker"
)

const (
	whitelistFilePath    = "/data/whitelist.json"
	opsFilePath          = "/data/ops.json"
	bannedPlayersPath    = "/data/banned-players.json"
	bannedIPsPath        = "/data/banned-ips.json"
	usercacheFilePath    = "/data/usercache.json"
	serverPropertiesPath = "/data/server.properties"

	defaultPlayerDBBaseURL = "https://playerdb.co/api"
	playerResolveTimeout   = 5 * time.Second
	maxModerationReasonLen = 200
	onlineListAttempts     = 8
	onlineListPollDelay    = 250 * time.Millisecond
)

var moderationActions = map[string]bool{
	"kick": true, "op": true, "deop": true,
	"whitelist_add": true, "whitelist_remove": true,
	"ban": true, "pardon": true, "ban_ip": true, "pardon_ip": true,
}

// Players is a snapshot of a server's players and moderation lists.
type Players struct {
	Running       bool     `json:"running"`
	Online        []string `json:"online"`
	Whitelist     []string `json:"whitelist"`
	Ops           []string `json:"ops"`
	BannedPlayers []string `json:"bannedPlayers"`
	BannedIPs     []string `json:"bannedIps"`
}

// ModerationInput is one untrusted moderation action request.
type ModerationInput struct {
	Action string `json:"action"`
	Target string `json:"target"`
	Reason string `json:"reason"`
}

// GetPlayers returns the moderation lists from the server data files and,
// for a running server, the currently online players.
func (s *Service) GetPlayers(ctx context.Context, id int64) (Players, error) {
	players := Players{
		Online: []string{}, Whitelist: []string{}, Ops: []string{},
		BannedPlayers: []string{}, BannedIPs: []string{},
	}
	if _, err := s.store.Get(ctx, id); err != nil {
		return players, err
	}
	if s.docker == nil {
		return players, ErrDockerUnavailable
	}
	info, err := s.docker.InspectServerContainer(ctx, id)
	if err != nil {
		return players, dockerOpError(err)
	}
	players.Running = info.State == "running"

	collect := func(path, key string, dst *[]string) error {
		entries, err := s.readDataEntries(ctx, id, path)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if value, ok := entry[key].(string); ok && value != "" {
				*dst = append(*dst, value)
			}
		}
		return nil
	}
	if err := collect(whitelistFilePath, "name", &players.Whitelist); err != nil {
		return players, err
	}
	if err := collect(opsFilePath, "name", &players.Ops); err != nil {
		return players, err
	}
	if err := collect(bannedPlayersPath, "name", &players.BannedPlayers); err != nil {
		return players, err
	}
	if err := collect(bannedIPsPath, "ip", &players.BannedIPs); err != nil {
		return players, err
	}

	if players.Running {
		online, err := s.onlinePlayers(ctx, id)
		if err != nil {
			return players, err
		}
		players.Online = online
	}
	return players, nil
}

// Moderate applies one idempotent moderation action. A running server
// receives a console command; a stopped server's data files are edited
// instead (kick is running-only).
func (s *Service) Moderate(ctx context.Context, id int64, input ModerationInput) error {
	action, target, reason, err := validateModeration(input)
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
	if info.State == "running" {
		return s.moderateRunning(ctx, id, action, target, reason)
	}
	return s.moderateStopped(ctx, id, action, target, reason)
}

func validateModeration(input ModerationInput) (action, target, reason string, err error) {
	action = strings.TrimSpace(input.Action)
	if !moderationActions[action] {
		return "", "", "", ErrInvalidModeration
	}
	target = strings.TrimSpace(input.Target)
	if action == "ban_ip" || action == "pardon_ip" {
		addr, parseErr := netip.ParseAddr(target)
		if parseErr != nil || addr.IsUnspecified() || addr.Zone() != "" {
			return "", "", "", ErrInvalidModeration
		}
		target = addr.String()
	} else if !validMinecraftUsername(target) {
		return "", "", "", ErrInvalidModeration
	}
	if action == "ban" || action == "ban_ip" {
		reason = strings.TrimSpace(input.Reason)
		if utf8.RuneCountInString(reason) > maxModerationReasonLen || hasControlRune(reason) {
			return "", "", "", ErrInvalidModeration
		}
	}
	return action, target, reason, nil
}

func validMinecraftUsername(name string) bool {
	if len(name) < 3 || len(name) > 16 {
		return false
	}
	for _, r := range name {
		valid := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_'
		if !valid {
			return false
		}
	}
	return true
}

func (s *Service) moderateRunning(ctx context.Context, id int64, action, target, reason string) error {
	var command string
	switch action {
	case "kick":
		command = "kick " + target
	case "op":
		command = "op " + target
	case "deop":
		command = "deop " + target
	case "whitelist_add":
		command = "whitelist add " + target
	case "whitelist_remove":
		command = "whitelist remove " + target
	case "ban":
		command = "ban " + target
	case "pardon":
		command = "pardon " + target
	case "ban_ip":
		command = "ban-ip " + target
	case "pardon_ip":
		command = "pardon-ip " + target
	}
	if reason != "" {
		command += " " + reason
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

func (s *Service) moderateStopped(ctx context.Context, id int64, action, target, reason string) error {
	switch action {
	case "kick":
		return ErrServerNotRunning
	case "whitelist_add":
		return s.addPlayerEntry(ctx, id, whitelistFilePath, target, func(uuid, name string) map[string]any {
			return map[string]any{"uuid": uuid, "name": name}
		}, true)
	case "whitelist_remove":
		return s.removeDataEntry(ctx, id, whitelistFilePath, "name", target)
	case "op":
		return s.addPlayerEntry(ctx, id, opsFilePath, target, func(uuid, name string) map[string]any {
			return map[string]any{"uuid": uuid, "name": name, "level": 4, "bypassesPlayerLimit": false}
		}, false)
	case "deop":
		return s.removeDataEntry(ctx, id, opsFilePath, "name", target)
	case "ban":
		return s.addPlayerEntry(ctx, id, bannedPlayersPath, target, func(uuid, name string) map[string]any {
			return map[string]any{
				"uuid": uuid, "name": name, "created": banTimestamp(),
				"source": "mc-panel", "expires": "forever", "reason": banReason(reason),
			}
		}, false)
	case "pardon":
		return s.removeDataEntry(ctx, id, bannedPlayersPath, "name", target)
	case "ban_ip":
		return s.addIPEntry(ctx, id, target, reason)
	case "pardon_ip":
		return s.removeDataEntry(ctx, id, bannedIPsPath, "ip", target)
	}
	return ErrInvalidModeration
}

func banReason(reason string) string {
	if reason == "" {
		return "Banned by an operator"
	}
	return reason
}

func banTimestamp() string {
	return time.Now().UTC().Format("2006-01-02 15:04:05 +0000")
}

func (s *Service) addPlayerEntry(ctx context.Context, id int64, filePath, target string, build func(uuid, name string) map[string]any, enableWhitelist bool) error {
	entries, err := s.readDataEntries(ctx, id, filePath)
	if err != nil {
		return err
	}
	if findEntry(entries, "name", target) >= 0 {
		if enableWhitelist {
			return s.ensureWhitelistEnabled(ctx, id)
		}
		return nil
	}
	uuid, canonicalName, err := s.resolvePlayerUUID(ctx, id, target)
	if err != nil {
		return err
	}
	if findEntry(entries, "uuid", uuid) >= 0 {
		// Already listed under the resolved UUID; nothing to add.
	} else {
		entries = append(entries, build(uuid, canonicalName))
		if err := s.writeDataEntries(ctx, id, filePath, entries); err != nil {
			return err
		}
	}
	if enableWhitelist {
		return s.ensureWhitelistEnabled(ctx, id)
	}
	return nil
}

func (s *Service) addIPEntry(ctx context.Context, id int64, ip, reason string) error {
	entries, err := s.readDataEntries(ctx, id, bannedIPsPath)
	if err != nil {
		return err
	}
	if findEntry(entries, "ip", ip) >= 0 {
		return nil
	}
	entries = append(entries, map[string]any{
		"ip": ip, "created": banTimestamp(), "source": "mc-panel",
		"expires": "forever", "reason": banReason(reason),
	})
	return s.writeDataEntries(ctx, id, bannedIPsPath, entries)
}

func (s *Service) removeDataEntry(ctx context.Context, id int64, filePath, key, value string) error {
	entries, err := s.readDataEntries(ctx, id, filePath)
	if err != nil {
		return err
	}
	index := findEntry(entries, key, value)
	if index < 0 {
		return nil
	}
	entries = append(entries[:index], entries[index+1:]...)
	return s.writeDataEntries(ctx, id, filePath, entries)
}

func findEntry(entries []map[string]any, key, value string) int {
	for i, entry := range entries {
		entryValue, _ := entry[key].(string)
		if strings.EqualFold(entryValue, value) {
			return i
		}
	}
	return -1
}

func (s *Service) readDataEntries(ctx context.Context, id int64, filePath string) ([]map[string]any, error) {
	content, err := s.docker.ReadServerFile(ctx, id, filePath)
	if errors.Is(err, docker.ErrServerFileNotFound) {
		return []map[string]any{}, nil
	}
	if err != nil {
		return nil, dockerOpError(err)
	}
	if len(strings.TrimSpace(string(content))) == 0 {
		return []map[string]any{}, nil
	}
	var entries []map[string]any
	if err := json.Unmarshal(content, &entries); err != nil {
		return nil, fmt.Errorf("%w: invalid %s", ErrDockerOperation, filePath)
	}
	if entries == nil {
		entries = []map[string]any{}
	}
	return entries, nil
}

func (s *Service) writeDataEntries(ctx context.Context, id int64, filePath string, entries []map[string]any) error {
	if entries == nil {
		entries = []map[string]any{}
	}
	content, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return fmt.Errorf("%w: encode %s", ErrDockerOperation, filePath)
	}
	content = append(content, '\n')
	if err := s.docker.WriteServerFile(ctx, id, filePath, content); err != nil {
		return dockerOpError(err)
	}
	return nil
}

func (s *Service) ensureWhitelistEnabled(ctx context.Context, id int64) error {
	content, err := s.docker.ReadServerFile(ctx, id, serverPropertiesPath)
	if err != nil && !errors.Is(err, docker.ErrServerFileNotFound) {
		return dockerOpError(err)
	}
	text := string(content)
	lines := strings.Split(text, "\n")
	changed := false
	for i, line := range lines {
		if strings.HasPrefix(line, "white-list=") {
			if line != "white-list=true" {
				lines[i] = "white-list=true"
				changed = true
			}
			break
		}
		if i == len(lines)-1 {
			lines = append(lines, "white-list=true", "")
			changed = true
		}
	}
	if !changed {
		return nil
	}
	updated := strings.Join(lines, "\n")
	if !strings.HasSuffix(updated, "\n") {
		updated += "\n"
	}
	if err := s.docker.WriteServerFile(ctx, id, serverPropertiesPath, []byte(updated)); err != nil {
		return dockerOpError(err)
	}
	return nil
}

type usercacheEntry struct {
	Name string `json:"name"`
	UUID string `json:"uuid"`
}

// resolvePlayerUUID returns the canonical (UUID, username) for a player name:
// the server's own usercache first, then the PlayerDB profile API.
func (s *Service) resolvePlayerUUID(ctx context.Context, id int64, name string) (string, string, error) {
	content, err := s.docker.ReadServerFile(ctx, id, usercacheFilePath)
	if err == nil && len(strings.TrimSpace(string(content))) > 0 {
		var cache []usercacheEntry
		if json.Unmarshal(content, &cache) == nil {
			for _, entry := range cache {
				if strings.EqualFold(entry.Name, name) {
					if uuid, ok := normalizeUUID(entry.UUID); ok {
						return uuid, entry.Name, nil
					}
				}
			}
		}
	} else if err != nil && !errors.Is(err, docker.ErrServerFileNotFound) {
		return "", "", dockerOpError(err)
	}

	base := s.playerDBBaseURL
	if base == "" {
		base = defaultPlayerDBBaseURL
	}
	reqCtx, cancel := context.WithTimeout(ctx, playerResolveTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet,
		strings.TrimRight(base, "/")+"/player/minecraft/"+url.PathEscape(name), nil)
	if err != nil {
		return "", "", ErrPlayerUnknown
	}
	client := &http.Client{Timeout: playerResolveTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", ErrPlayerUnknown
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", ErrPlayerUnknown
	}
	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			Player struct {
				Username string `json:"username"`
				ID       string `json:"id"`
			} `json:"player"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&payload); err != nil || !payload.Success {
		return "", "", ErrPlayerUnknown
	}
	uuid, ok := normalizeUUID(payload.Data.Player.ID)
	if !ok || payload.Data.Player.Username == "" {
		return "", "", ErrPlayerUnknown
	}
	return uuid, payload.Data.Player.Username, nil
}

func normalizeUUID(raw string) (string, bool) {
	hex := strings.ReplaceAll(strings.TrimSpace(raw), "-", "")
	if len(hex) != 32 {
		return "", false
	}
	for _, r := range hex {
		valid := r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F'
		if !valid {
			return "", false
		}
	}
	hex = strings.ToLower(hex)
	return hex[0:8] + "-" + hex[8:12] + "-" + hex[12:16] + "-" + hex[16:20] + "-" + hex[20:32], true
}

// onlinePlayers issues the vanilla `list` command and parses the newest
// "players online" line from recent logs. shortcut: the tail may include a
// previous list line; the command is reissued for every snapshot and polling
// converges on the fresh line within the attempt window.
func (s *Service) onlinePlayers(ctx context.Context, id int64) ([]string, error) {
	if err := s.docker.SendServerCommand(ctx, id, "list"); err != nil {
		if errors.Is(err, docker.ErrConsoleUnavailable) {
			return []string{}, ErrConsoleUnavailable
		}
		if errors.Is(err, docker.ErrNotRunning) {
			return []string{}, ErrServerNotRunning
		}
		return []string{}, dockerOpError(err)
	}
	for attempt := 0; attempt < onlineListAttempts; attempt++ {
		select {
		case <-ctx.Done():
			return []string{}, ctx.Err()
		case <-time.After(onlineListPollDelay):
		}
		names, found, err := s.latestOnlinePlayers(ctx, id)
		if err != nil {
			return []string{}, err
		}
		if found {
			return names, nil
		}
	}
	return []string{}, nil
}

func (s *Service) latestOnlinePlayers(ctx context.Context, id int64) ([]string, bool, error) {
	stream, err := s.docker.OpenServerLogs(ctx, id, docker.LogOptions{Follow: false, Tail: 100})
	if err != nil {
		return nil, false, dockerOpError(err)
	}
	defer stream.Close()
	var lines []string
	for line := range stream.Lines() {
		lines = append(lines, line.Line)
	}
	if err := stream.Wait(); err != nil {
		return nil, false, dockerOpError(err)
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if names, ok := parseOnlinePlayersLine(lines[i]); ok {
			return names, true, nil
		}
	}
	return nil, false, nil
}

func parseOnlinePlayersLine(line string) ([]string, bool) {
	index := strings.Index(line, "players online:")
	if index < 0 {
		return nil, false
	}
	rest := strings.TrimSpace(line[index+len("players online:"):])
	names := []string{}
	if rest == "" {
		return names, true
	}
	for _, name := range strings.Split(rest, ",") {
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
	}
	return names, true
}
