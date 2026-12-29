-- +goose Up
ALTER TABLE servers ADD COLUMN type TEXT;
ALTER TABLE servers ADD COLUMN version TEXT;
ALTER TABLE servers ADD COLUMN cpu_limit_cores DOUBLE PRECISION;
ALTER TABLE servers ADD COLUMN memory_limit_bytes BIGINT;
ALTER TABLE servers ADD COLUMN storage_limit_bytes BIGINT;

CREATE UNIQUE INDEX servers_name_unique ON servers(name);

CREATE TABLE server_ports (
    server_id BIGINT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    container_port INTEGER NOT NULL,
    protocol TEXT NOT NULL,
    host_port INTEGER NOT NULL,
    PRIMARY KEY (server_id, container_port, protocol),
    UNIQUE (protocol, host_port)
);

CREATE TABLE server_env_vars (
    server_id BIGINT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    key TEXT NOT NULL,
    value TEXT NOT NULL,
    PRIMARY KEY (server_id, key)
);

-- +goose Down
DROP TABLE server_env_vars;
DROP TABLE server_ports;
DROP INDEX servers_name_unique;
ALTER TABLE servers DROP COLUMN storage_limit_bytes;
ALTER TABLE servers DROP COLUMN memory_limit_bytes;
ALTER TABLE servers DROP COLUMN cpu_limit_cores;
ALTER TABLE servers DROP COLUMN version;
ALTER TABLE servers DROP COLUMN type;
