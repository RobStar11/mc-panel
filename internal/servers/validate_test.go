package servers

import (
	"errors"
	"reflect"
	"testing"
)

func validInput() Input {
	cpu := 1.5
	memory := int64(2 << 30)
	storage := int64(10 << 30)
	return Input{
		Name:              "  Survival  ",
		Type:              "paper",
		Version:           "latest",
		EULA:              true,
		Ports:             []Port{{ContainerPort: 25565, Protocol: "TCP", HostPort: 25570}},
		CPULimitCores:     &cpu,
		MemoryLimitBytes:  &memory,
		StorageLimitBytes: &storage,
		Env:               map[string]string{"MAX_PLAYERS": "20"},
	}
}

func TestValidateInputNormalizes(t *testing.T) {
	cfg, err := ValidateInput(validInput())
	if err != nil {
		t.Fatalf("ValidateInput() error = %v", err)
	}
	if cfg.Name != "Survival" || cfg.Type != "PAPER" || cfg.Version != "LATEST" {
		t.Errorf("normalized config = %+v", cfg)
	}
	if len(cfg.Ports) != 1 || cfg.Ports[0].Protocol != "tcp" || cfg.Ports[0].HostPort != 25570 {
		t.Errorf("ports = %+v", cfg.Ports)
	}
	if cfg.Env["MAX_PLAYERS"] != "20" {
		t.Errorf("env = %+v", cfg.Env)
	}
}

func TestValidateInputRejectsInvalidValues(t *testing.T) {
	zero := 0.0
	negative := int64(-1)
	tests := []struct {
		name string
		edit func(*Input)
		want error
	}{
		{name: "empty name", edit: func(in *Input) { in.Name = "  " }, want: ErrInvalidName},
		{name: "name too long", edit: func(in *Input) { in.Name = string(make([]byte, 65)) }, want: ErrInvalidName},
		{name: "control name", edit: func(in *Input) { in.Name = "bad\nname" }, want: ErrInvalidName},
		{name: "bad type", edit: func(in *Input) { in.Type = "SPIGOT" }, want: ErrInvalidType},
		{name: "empty version", edit: func(in *Input) { in.Version = " " }, want: ErrInvalidVersion},
		{name: "bad version", edit: func(in *Input) { in.Version = "1.20 beta" }, want: ErrInvalidVersion},
		{name: "eula", edit: func(in *Input) { in.EULA = false }, want: ErrEULARequired},
		{name: "no ports", edit: func(in *Input) { in.Ports = nil }, want: ErrInvalidPorts},
		{name: "missing primary", edit: func(in *Input) {
			in.Ports = []Port{{ContainerPort: 25566, Protocol: "tcp", HostPort: 25566}}
		}, want: ErrInvalidPorts},
		{name: "bad protocol", edit: func(in *Input) { in.Ports[0].Protocol = "icmp" }, want: ErrInvalidPorts},
		{name: "bad port", edit: func(in *Input) { in.Ports[0].HostPort = 0 }, want: ErrInvalidPorts},
		{name: "duplicate host", edit: func(in *Input) {
			in.Ports = append(in.Ports, Port{ContainerPort: 25575, Protocol: "tcp", HostPort: 25570})
		}, want: ErrInvalidPorts},
		{name: "zero cpu", edit: func(in *Input) { in.CPULimitCores = &zero }, want: ErrInvalidLimits},
		{name: "negative memory", edit: func(in *Input) { in.MemoryLimitBytes = &negative }, want: ErrInvalidLimits},
		{name: "memory below docker minimum", edit: func(in *Input) {
			small := int64(5 << 20)
			in.MemoryLimitBytes = &small
		}, want: ErrInvalidLimits},
		{name: "memory below 512MiB panel minimum", edit: func(in *Input) {
			small := int64(256 << 20)
			in.MemoryLimitBytes = &small
		}, want: ErrInvalidLimits},
		{name: "negative storage", edit: func(in *Input) { in.StorageLimitBytes = &negative }, want: ErrInvalidLimits},
		{name: "reserved env", edit: func(in *Input) { in.Env = map[string]string{"type": "VANILLA"} }, want: ErrReservedEnv},
		{name: "reserved console env", edit: func(in *Input) {
			in.Env = map[string]string{"create_console_in_pipe": "false"}
		}, want: ErrReservedEnv},
		{name: "bad env key", edit: func(in *Input) { in.Env = map[string]string{"1BAD": "x"} }, want: ErrInvalidEnv},
		{name: "nul env value", edit: func(in *Input) { in.Env = map[string]string{"OK": "a\x00b"} }, want: ErrInvalidEnv},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := validInput()
			tt.edit(&input)
			if _, err := ValidateInput(input); !errors.Is(err, tt.want) {
				t.Errorf("ValidateInput() error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestValidateInputAcceptsAdditionalDistinctPorts(t *testing.T) {
	input := validInput()
	input.Ports = append(input.Ports, Port{ContainerPort: 25575, Protocol: "tcp", HostPort: 25575})
	cfg, err := ValidateInput(input)
	if err != nil {
		t.Fatalf("ValidateInput() error = %v", err)
	}
	want := []Port{
		{ContainerPort: 25565, Protocol: "tcp", HostPort: 25570},
		{ContainerPort: 25575, Protocol: "tcp", HostPort: 25575},
	}
	if !reflect.DeepEqual(cfg.Ports, want) {
		t.Errorf("ports = %+v, want %+v", cfg.Ports, want)
	}
}
