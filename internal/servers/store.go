package servers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/RobStar11/mc-panel/internal/database"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
)

// Store persists server definitions, port mappings, and environment variables.
type Store struct {
	db     *sqlx.DB
	driver database.Driver
}

func NewStore(db *sqlx.DB, driver database.Driver) *Store {
	return &Store{db: db, driver: driver}
}

type serverRow struct {
	ID                int64           `db:"id"`
	Name              string          `db:"name"`
	Type              sql.NullString  `db:"type"`
	Version           sql.NullString  `db:"version"`
	CPULimitCores     sql.NullFloat64 `db:"cpu_limit_cores"`
	MemoryLimitBytes  sql.NullInt64   `db:"memory_limit_bytes"`
	StorageLimitBytes sql.NullInt64   `db:"storage_limit_bytes"`
}

func (s *Store) List(ctx context.Context) ([]Server, error) {
	var rows []serverRow
	err := s.db.SelectContext(ctx, &rows,
		`SELECT id, name, type, version, cpu_limit_cores, memory_limit_bytes, storage_limit_bytes
		 FROM servers ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list servers: %w", err)
	}

	servers := make([]Server, 0, len(rows))
	byID := make(map[int64]int, len(rows))
	for _, row := range rows {
		server := serverFromRow(row)
		byID[row.ID] = len(servers)
		servers = append(servers, server)
	}

	var ports []struct {
		ServerID      int64  `db:"server_id"`
		ContainerPort int    `db:"container_port"`
		Protocol      string `db:"protocol"`
		HostPort      int    `db:"host_port"`
	}
	if err := s.db.SelectContext(ctx, &ports,
		`SELECT server_id, container_port, protocol, host_port
		 FROM server_ports ORDER BY server_id, container_port, protocol`); err != nil {
		return nil, fmt.Errorf("list server ports: %w", err)
	}
	for _, port := range ports {
		if index, ok := byID[port.ServerID]; ok {
			servers[index].Ports = append(servers[index].Ports, Port{
				ContainerPort: port.ContainerPort,
				Protocol:      port.Protocol,
				HostPort:      port.HostPort,
			})
		}
	}

	var envRows []struct {
		ServerID int64  `db:"server_id"`
		Key      string `db:"key"`
		Value    string `db:"value"`
	}
	if err := s.db.SelectContext(ctx, &envRows,
		`SELECT server_id, key, value FROM server_env_vars ORDER BY server_id, key`); err != nil {
		return nil, fmt.Errorf("list server env vars: %w", err)
	}
	for _, row := range envRows {
		if index, ok := byID[row.ServerID]; ok {
			servers[index].Env[row.Key] = row.Value
		}
	}
	return servers, nil
}

func (s *Store) Get(ctx context.Context, id int64) (Server, error) {
	var row serverRow
	err := s.db.GetContext(ctx, &row,
		s.query(`SELECT id, name, type, version, cpu_limit_cores, memory_limit_bytes, storage_limit_bytes
		 FROM servers WHERE id = ?`), id)
	if errors.Is(err, sql.ErrNoRows) {
		return Server{}, ErrNotFound
	}
	if err != nil {
		return Server{}, fmt.Errorf("get server %d: %w", id, err)
	}
	server := serverFromRow(row)

	var ports []Port
	if err := s.db.SelectContext(ctx, &ports,
		s.query(`SELECT container_port, protocol, host_port FROM server_ports
		 WHERE server_id = ? ORDER BY container_port, protocol`), id); err != nil {
		return Server{}, fmt.Errorf("get server %d ports: %w", id, err)
	}
	server.Ports = append(server.Ports, ports...)

	var envRows []struct {
		Key   string `db:"key"`
		Value string `db:"value"`
	}
	if err := s.db.SelectContext(ctx, &envRows,
		s.query(`SELECT key, value FROM server_env_vars WHERE server_id = ? ORDER BY key`), id); err != nil {
		return Server{}, fmt.Errorf("get server %d env vars: %w", id, err)
	}
	for _, envRow := range envRows {
		server.Env[envRow.Key] = envRow.Value
	}
	return server, nil
}

func (s *Store) Create(ctx context.Context, cfg Config) (Server, error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return Server{}, fmt.Errorf("begin create server: %w", err)
	}
	defer tx.Rollback()

	if err := s.checkNameAvailable(ctx, tx, cfg.Name, 0); err != nil {
		return Server{}, err
	}
	if err := s.checkPortsAvailable(ctx, tx, cfg.Ports, 0); err != nil {
		return Server{}, err
	}

	var id int64
	err = tx.GetContext(ctx, &id, s.query(
		`INSERT INTO servers (name, type, version, cpu_limit_cores, memory_limit_bytes, storage_limit_bytes)
		 VALUES (?, ?, ?, ?, ?, ?) RETURNING id`),
		cfg.Name, cfg.Type, cfg.Version,
		nullableFloat(cfg.CPULimitCores), nullableInt64(cfg.MemoryLimitBytes), nullableInt64(cfg.StorageLimitBytes),
	)
	if err != nil {
		if isNameUniqueViolation(err) {
			return Server{}, ErrNameTaken
		}
		return Server{}, fmt.Errorf("insert server: %w", err)
	}
	if err := s.insertPorts(ctx, tx, id, cfg.Ports); err != nil {
		return Server{}, err
	}
	if err := s.insertEnv(ctx, tx, id, cfg.Env); err != nil {
		return Server{}, err
	}
	if err := tx.Commit(); err != nil {
		return Server{}, fmt.Errorf("commit create server: %w", err)
	}
	return serverFromConfig(id, cfg), nil
}

func (s *Store) Update(ctx context.Context, id int64, cfg Config) (Server, error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return Server{}, fmt.Errorf("begin update server: %w", err)
	}
	defer tx.Rollback()

	if err := s.checkNameAvailable(ctx, tx, cfg.Name, id); err != nil {
		return Server{}, err
	}
	if err := s.checkPortsAvailable(ctx, tx, cfg.Ports, id); err != nil {
		return Server{}, err
	}

	result, err := tx.ExecContext(ctx, s.query(
		`UPDATE servers
		 SET name = ?, type = ?, version = ?, cpu_limit_cores = ?, memory_limit_bytes = ?, storage_limit_bytes = ?
		 WHERE id = ?`),
		cfg.Name, cfg.Type, cfg.Version,
		nullableFloat(cfg.CPULimitCores), nullableInt64(cfg.MemoryLimitBytes), nullableInt64(cfg.StorageLimitBytes),
		id,
	)
	if err != nil {
		if isNameUniqueViolation(err) {
			return Server{}, ErrNameTaken
		}
		return Server{}, fmt.Errorf("update server %d: %w", id, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return Server{}, fmt.Errorf("update server %d rows: %w", id, err)
	}
	if affected == 0 {
		return Server{}, ErrNotFound
	}

	if _, err := tx.ExecContext(ctx, s.query("DELETE FROM server_ports WHERE server_id = ?"), id); err != nil {
		return Server{}, fmt.Errorf("replace server %d ports: %w", id, err)
	}
	if _, err := tx.ExecContext(ctx, s.query("DELETE FROM server_env_vars WHERE server_id = ?"), id); err != nil {
		return Server{}, fmt.Errorf("replace server %d env vars: %w", id, err)
	}
	if err := s.insertPorts(ctx, tx, id, cfg.Ports); err != nil {
		return Server{}, err
	}
	if err := s.insertEnv(ctx, tx, id, cfg.Env); err != nil {
		return Server{}, err
	}
	if err := tx.Commit(); err != nil {
		return Server{}, fmt.Errorf("commit update server: %w", err)
	}
	return serverFromConfig(id, cfg), nil
}

func (s *Store) Delete(ctx context.Context, id int64) error {
	result, err := s.db.ExecContext(ctx, s.query("DELETE FROM servers WHERE id = ?"), id)
	if err != nil {
		return fmt.Errorf("delete server %d: %w", id, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete server %d rows: %w", id, err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) checkNameAvailable(ctx context.Context, tx *sqlx.Tx, name string, excludeID int64) error {
	var count int
	if err := tx.GetContext(ctx, &count,
		s.query("SELECT COUNT(*) FROM servers WHERE name = ? AND id <> ?"), name, excludeID); err != nil {
		return fmt.Errorf("check server name: %w", err)
	}
	if count > 0 {
		return ErrNameTaken
	}
	return nil
}

func (s *Store) checkPortsAvailable(ctx context.Context, tx *sqlx.Tx, ports []Port, excludeID int64) error {
	for _, port := range ports {
		var count int
		if err := tx.GetContext(ctx, &count,
			s.query(`SELECT COUNT(*) FROM server_ports
			 WHERE protocol = ? AND host_port = ? AND server_id <> ?`),
			port.Protocol, port.HostPort, excludeID); err != nil {
			return fmt.Errorf("check host port: %w", err)
		}
		if count > 0 {
			return ErrPortInUse
		}
	}
	return nil
}

func (s *Store) insertPorts(ctx context.Context, tx *sqlx.Tx, id int64, ports []Port) error {
	for _, port := range ports {
		_, err := tx.ExecContext(ctx, s.query(
			`INSERT INTO server_ports (server_id, container_port, protocol, host_port)
			 VALUES (?, ?, ?, ?)`),
			id, port.ContainerPort, port.Protocol, port.HostPort,
		)
		if err != nil {
			if isPortUniqueViolation(err) {
				return ErrPortInUse
			}
			return fmt.Errorf("insert server %d port: %w", id, err)
		}
	}
	return nil
}

func (s *Store) insertEnv(ctx context.Context, tx *sqlx.Tx, id int64, env map[string]string) error {
	keys := make([]string, 0, len(env))
	for key := range env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if _, err := tx.ExecContext(ctx, s.query(
			`INSERT INTO server_env_vars (server_id, key, value) VALUES (?, ?, ?)`),
			id, key, env[key],
		); err != nil {
			return fmt.Errorf("insert server %d env var: %w", id, err)
		}
	}
	return nil
}

func (s *Store) query(query string) string {
	if s.driver != database.DriverPostgres {
		return query
	}
	var builder strings.Builder
	builder.Grow(len(query) + 8)
	position := 1
	for _, r := range query {
		if r == '?' {
			builder.WriteByte('$')
			builder.WriteString(strconv.Itoa(position))
			position++
			continue
		}
		builder.WriteRune(r)
	}
	return builder.String()
}

func serverFromRow(row serverRow) Server {
	server := Server{
		ID:    row.ID,
		Name:  row.Name,
		Ports: []Port{},
		Env:   map[string]string{},
	}
	if row.Type.Valid && row.Version.Valid {
		server.Configured = true
		server.Type = row.Type.String
		server.Version = row.Version.String
		server.EULAAccepted = true
	}
	if row.CPULimitCores.Valid {
		value := row.CPULimitCores.Float64
		server.CPULimitCores = &value
	}
	if row.MemoryLimitBytes.Valid {
		value := row.MemoryLimitBytes.Int64
		server.MemoryLimitBytes = &value
	}
	if row.StorageLimitBytes.Valid {
		value := row.StorageLimitBytes.Int64
		server.StorageLimitBytes = &value
	}
	return server
}

func serverFromConfig(id int64, cfg Config) Server {
	ports := make([]Port, len(cfg.Ports))
	copy(ports, cfg.Ports)
	env := make(map[string]string, len(cfg.Env))
	for key, value := range cfg.Env {
		env[key] = value
	}
	return Server{
		ID:                id,
		Name:              cfg.Name,
		Configured:        true,
		Type:              cfg.Type,
		Version:           cfg.Version,
		EULAAccepted:      true,
		Ports:             ports,
		CPULimitCores:     cloneFloatPtr(cfg.CPULimitCores),
		MemoryLimitBytes:  cloneInt64Ptr(cfg.MemoryLimitBytes),
		StorageLimitBytes: cloneInt64Ptr(cfg.StorageLimitBytes),
		Env:               env,
	}
}

func nullableFloat(value *float64) any {
	if value == nil {
		return nil
	}
	return *value
}

func nullableInt64(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

func isPortUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505"
	}
	return strings.Contains(err.Error(), "UNIQUE constraint failed: server_ports")
}

func isNameUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505" && pgErr.ConstraintName == "servers_name_unique"
	}
	return strings.Contains(err.Error(), "UNIQUE constraint failed: servers.name")
}
