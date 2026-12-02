-- HoskiaCP panel state, version 1.

CREATE TABLE packages (
    id               INTEGER PRIMARY KEY,
    name             TEXT    NOT NULL UNIQUE,
    max_sites        INTEGER NOT NULL DEFAULT 1,
    max_aliases      INTEGER NOT NULL DEFAULT 5,
    max_dbs          INTEGER NOT NULL DEFAULT 1,
    disk_mb          INTEGER NOT NULL DEFAULT 1024,
    php_max_children INTEGER NOT NULL DEFAULT 5,
    shell            TEXT    NOT NULL DEFAULT 'nologin',
    created_at       TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);

CREATE TABLE users (
    id            INTEGER PRIMARY KEY,
    name          TEXT    NOT NULL UNIQUE,
    linux_uid     INTEGER UNIQUE,
    email         TEXT    NOT NULL,
    role          TEXT    NOT NULL CHECK (role IN ('admin','user')),
    package_id    INTEGER REFERENCES packages(id) ON DELETE RESTRICT,
    password_hash TEXT    NOT NULL,
    totp_secret   TEXT,
    suspended     INTEGER NOT NULL DEFAULT 0,
    php_version   TEXT    NOT NULL DEFAULT '8.3',
    status        TEXT    NOT NULL DEFAULT 'provisioning'
                  CHECK (status IN ('provisioning','active','deleting')),
    created_at    TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    CHECK (role = 'admin' OR package_id IS NOT NULL)
);

CREATE TABLE php_pools (
    id           INTEGER PRIMARY KEY,
    user_id      INTEGER NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
    php_version  TEXT    NOT NULL,
    socket_path  TEXT    NOT NULL UNIQUE,
    max_children INTEGER NOT NULL
);

CREATE TABLE jobs (
    id          INTEGER PRIMARY KEY,
    kind        TEXT NOT NULL,
    actor       TEXT NOT NULL,
    target      TEXT NOT NULL,
    status      TEXT NOT NULL CHECK (status IN ('running','succeeded','rolled_back','failed','interrupted')),
    error       TEXT,
    started_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    finished_at TEXT
);

CREATE TABLE job_steps (
    id       INTEGER PRIMARY KEY,
    job_id   INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    seq      INTEGER NOT NULL,
    name     TEXT    NOT NULL,
    status   TEXT    NOT NULL CHECK (status IN ('running','done','failed','undone','undo_failed')),
    error    TEXT,
    UNIQUE (job_id, seq)
);

CREATE TABLE audit_log (
    id           INTEGER PRIMARY KEY,
    at           TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    actor        TEXT NOT NULL,
    impersonator TEXT,
    action       TEXT NOT NULL,
    target       TEXT NOT NULL,
    result       TEXT NOT NULL,
    ip           TEXT
);

-- The audit log is append-only.
CREATE TRIGGER audit_log_no_update BEFORE UPDATE ON audit_log
BEGIN SELECT RAISE(ABORT, 'audit_log is append-only'); END;
CREATE TRIGGER audit_log_no_delete BEFORE DELETE ON audit_log
BEGIN SELECT RAISE(ABORT, 'audit_log is append-only'); END;

INSERT INTO packages (name, max_sites, max_aliases, max_dbs, disk_mb, php_max_children, shell)
VALUES ('default', 1, 5, 1, 1024, 5, 'nologin');
