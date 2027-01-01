package servers

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// minMemoryLimitBytes rejects memory limits the Docker daemon refuses
// (below 6 MiB) or that cannot plausibly run a Java server, instead of
// letting container creation fail with an opaque docker_error.
const minMemoryLimitBytes = 512 << 20

var allowedTypes = map[string]struct{}{
	"VANILLA":  {},
	"PAPER":    {},
	"FABRIC":   {},
	"FORGE":    {},
	"NEOFORGE": {},
	"QUILT":    {},
}

var reservedEnvKeys = map[string]struct{}{
	"EULA":                   {},
	"TYPE":                   {},
	"VERSION":                {},
	"MEMORY":                 {},
	"SERVER_PORT":            {},
	"CREATE_CONSOLE_IN_PIPE": {},
}

// ValidateInput normalizes and validates a create or update request.
func ValidateInput(in Input) (Config, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > 64 || hasControlRune(name) {
		return Config{}, ErrInvalidName
	}

	serverType := strings.ToUpper(strings.TrimSpace(in.Type))
	if _, ok := allowedTypes[serverType]; !ok {
		return Config{}, ErrInvalidType
	}

	version, err := normalizeVersion(in.Version)
	if err != nil {
		return Config{}, err
	}

	if !in.EULA {
		return Config{}, ErrEULARequired
	}

	ports, err := validatePorts(in.Ports)
	if err != nil {
		return Config{}, err
	}

	if err := validateLimits(in.CPULimitCores, in.MemoryLimitBytes, in.StorageLimitBytes); err != nil {
		return Config{}, err
	}

	env, err := validateEnv(in.Env)
	if err != nil {
		return Config{}, err
	}

	return Config{
		Name:              name,
		Type:              serverType,
		Version:           version,
		Ports:             ports,
		CPULimitCores:     cloneFloatPtr(in.CPULimitCores),
		MemoryLimitBytes:  cloneInt64Ptr(in.MemoryLimitBytes),
		StorageLimitBytes: cloneInt64Ptr(in.StorageLimitBytes),
		Env:               env,
	}, nil
}

func hasControlRune(value string) bool {
	for _, r := range value {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func normalizeVersion(value string) (string, error) {
	version := strings.TrimSpace(value)
	if version == "" || len(version) > 64 {
		return "", ErrInvalidVersion
	}
	if strings.EqualFold(version, "LATEST") {
		return "LATEST", nil
	}
	for _, r := range version {
		allowed := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' || r == '+'
		if !allowed {
			return "", ErrInvalidVersion
		}
	}
	return version, nil
}

func validatePorts(in []Port) ([]Port, error) {
	if len(in) == 0 || len(in) > 16 {
		return nil, ErrInvalidPorts
	}
	ports := make([]Port, 0, len(in))
	seenContainer := make(map[string]struct{}, len(in))
	seenHost := make(map[string]struct{}, len(in))
	primaryCount := 0
	for _, port := range in {
		protocol := strings.ToLower(strings.TrimSpace(port.Protocol))
		if protocol != "tcp" && protocol != "udp" {
			return nil, ErrInvalidPorts
		}
		if port.ContainerPort < 1 || port.ContainerPort > 65535 ||
			port.HostPort < 1 || port.HostPort > 65535 {
			return nil, ErrInvalidPorts
		}
		containerKey := fmt.Sprintf("%d/%s", port.ContainerPort, protocol)
		if _, exists := seenContainer[containerKey]; exists {
			return nil, ErrInvalidPorts
		}
		hostKey := fmt.Sprintf("%s/%d", protocol, port.HostPort)
		if _, exists := seenHost[hostKey]; exists {
			return nil, ErrInvalidPorts
		}
		seenContainer[containerKey] = struct{}{}
		seenHost[hostKey] = struct{}{}
		if port.ContainerPort == 25565 && protocol == "tcp" {
			primaryCount++
		}
		ports = append(ports, Port{
			ContainerPort: port.ContainerPort,
			Protocol:      protocol,
			HostPort:      port.HostPort,
		})
	}
	if primaryCount != 1 {
		return nil, ErrInvalidPorts
	}
	sort.Slice(ports, func(i, j int) bool {
		if ports[i].ContainerPort != ports[j].ContainerPort {
			return ports[i].ContainerPort < ports[j].ContainerPort
		}
		return ports[i].Protocol < ports[j].Protocol
	})
	return ports, nil
}

func validateLimits(cpu *float64, memoryBytes, storageBytes *int64) error {
	if cpu != nil {
		if math.IsNaN(*cpu) || math.IsInf(*cpu, 0) || *cpu <= 0 || *cpu > 1_000_000 {
			return ErrInvalidLimits
		}
	}
	if memoryBytes != nil && (*memoryBytes <= 0 || *memoryBytes < minMemoryLimitBytes) {
		return ErrInvalidLimits
	}
	if storageBytes != nil && *storageBytes <= 0 {
		return ErrInvalidLimits
	}
	return nil
}

func validateEnv(in map[string]string) (map[string]string, error) {
	if len(in) > 128 {
		return nil, ErrInvalidEnv
	}
	out := make(map[string]string, len(in))
	for key, value := range in {
		if !validEnvKey(key) {
			return nil, ErrInvalidEnv
		}
		if _, reserved := reservedEnvKeys[strings.ToUpper(key)]; reserved {
			return nil, fmt.Errorf("%w: %s", ErrReservedEnv, key)
		}
		if strings.ContainsRune(value, 0) || len(value) > 4096 {
			return nil, ErrInvalidEnv
		}
		out[key] = value
	}
	return out, nil
}

func validEnvKey(key string) bool {
	if len(key) == 0 || len(key) > 128 {
		return false
	}
	for i, r := range key {
		isLetter := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		isDigit := r >= '0' && r <= '9'
		if i == 0 {
			if !isLetter && r != '_' {
				return false
			}
			continue
		}
		if !isLetter && !isDigit && r != '_' {
			return false
		}
	}
	return true
}

func cloneFloatPtr(value *float64) *float64 {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

func cloneInt64Ptr(value *int64) *int64 {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}
