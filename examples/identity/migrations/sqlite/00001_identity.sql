-- +goose Up
CREATE TABLE users (
    id TEXT PRIMARY KEY,
    email TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('active', 'disabled')),
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);
CREATE INDEX idx_users_email ON users (email);

CREATE TABLE roles (
    id TEXT PRIMARY KEY,
    key TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    description TEXT NOT NULL,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);

CREATE TABLE permissions (
    id TEXT PRIMARY KEY,
    key TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);

CREATE TABLE user_roles (
    user_id TEXT NOT NULL,
    role_id TEXT NOT NULL,
    PRIMARY KEY (user_id, role_id),
    FOREIGN KEY (user_id) REFERENCES users (id),
    FOREIGN KEY (role_id) REFERENCES roles (id)
);

CREATE TABLE role_permissions (
    role_id TEXT NOT NULL,
    permission_id TEXT NOT NULL,
    PRIMARY KEY (role_id, permission_id),
    FOREIGN KEY (role_id) REFERENCES roles (id),
    FOREIGN KEY (permission_id) REFERENCES permissions (id)
);

CREATE TABLE token_families (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL,
    expires_at DATETIME NOT NULL,
    revoked_at DATETIME NULL,
    revoke_reason TEXT NULL,
    created_at DATETIME NOT NULL,
    last_used_at DATETIME NULL,
    FOREIGN KEY (user_id) REFERENCES users (id)
);
CREATE INDEX idx_token_families_user_status ON token_families (user_id, revoked_at);
CREATE INDEX idx_token_families_expires ON token_families (expires_at);

CREATE TABLE refresh_tokens (
    id TEXT PRIMARY KEY,
    family_id TEXT NOT NULL,
    parent_id TEXT NULL UNIQUE,
    token_digest BLOB NOT NULL UNIQUE CHECK (length(token_digest) = 32),
    expires_at DATETIME NOT NULL,
    used_at DATETIME NULL,
    revoked_at DATETIME NULL,
    created_at DATETIME NOT NULL,
    FOREIGN KEY (family_id) REFERENCES token_families (id) ON DELETE CASCADE,
    FOREIGN KEY (parent_id) REFERENCES refresh_tokens (id)
);
CREATE INDEX idx_refresh_tokens_family ON refresh_tokens (family_id);
CREATE INDEX idx_refresh_tokens_expires ON refresh_tokens (expires_at);

INSERT INTO roles (id, key, name, description, created_at, updated_at)
VALUES ('019b14d8-0000-7000-8000-000000000001', 'admin', 'Administrator', 'Full Identity administration access', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP);

INSERT INTO permissions (id, key, description, created_at, updated_at)
VALUES
    ('019b14d8-0000-7000-8000-000000000002', 'users.read', 'Read users', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
    ('019b14d8-0000-7000-8000-000000000003', 'users.write', 'Create, update, disable, and assign users', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
    ('019b14d8-0000-7000-8000-000000000004', 'roles.read', 'Read roles', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
    ('019b14d8-0000-7000-8000-000000000005', 'permissions.read', 'Read permissions', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP);

INSERT INTO role_permissions (role_id, permission_id)
VALUES
    ('019b14d8-0000-7000-8000-000000000001', '019b14d8-0000-7000-8000-000000000002'),
    ('019b14d8-0000-7000-8000-000000000001', '019b14d8-0000-7000-8000-000000000003'),
    ('019b14d8-0000-7000-8000-000000000001', '019b14d8-0000-7000-8000-000000000004'),
    ('019b14d8-0000-7000-8000-000000000001', '019b14d8-0000-7000-8000-000000000005');

-- +goose Down
DROP TABLE refresh_tokens;
DROP TABLE token_families;
DROP TABLE role_permissions;
DROP TABLE user_roles;
DROP TABLE permissions;
DROP TABLE roles;
DROP TABLE users;
