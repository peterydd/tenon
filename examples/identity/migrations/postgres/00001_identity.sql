-- +goose Up
CREATE TABLE users (
    id VARCHAR(36) PRIMARY KEY,
    email VARCHAR(320) NOT NULL,
    password_hash TEXT NOT NULL,
    status VARCHAR(16) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT uq_users_email UNIQUE (email),
    CONSTRAINT chk_users_status CHECK (status IN ('active', 'disabled'))
);
CREATE INDEX idx_users_email ON users (email);

CREATE TABLE roles (
    id VARCHAR(36) PRIMARY KEY,
    key VARCHAR(128) NOT NULL,
    name VARCHAR(255) NOT NULL,
    description TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT uq_roles_key UNIQUE (key)
);

CREATE TABLE permissions (
    id VARCHAR(36) PRIMARY KEY,
    key VARCHAR(128) NOT NULL,
    description TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT uq_permissions_key UNIQUE (key)
);

CREATE TABLE user_roles (
    user_id VARCHAR(36) NOT NULL,
    role_id VARCHAR(36) NOT NULL,
    PRIMARY KEY (user_id, role_id),
    CONSTRAINT fk_user_roles_user FOREIGN KEY (user_id) REFERENCES users (id),
    CONSTRAINT fk_user_roles_role FOREIGN KEY (role_id) REFERENCES roles (id)
);

CREATE TABLE role_permissions (
    role_id VARCHAR(36) NOT NULL,
    permission_id VARCHAR(36) NOT NULL,
    PRIMARY KEY (role_id, permission_id),
    CONSTRAINT fk_role_permissions_role FOREIGN KEY (role_id) REFERENCES roles (id),
    CONSTRAINT fk_role_permissions_permission FOREIGN KEY (permission_id) REFERENCES permissions (id)
);

CREATE TABLE token_families (
    id VARCHAR(36) PRIMARY KEY,
    user_id VARCHAR(36) NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ NULL,
    revoke_reason VARCHAR(128) NULL,
    created_at TIMESTAMPTZ NOT NULL,
    last_used_at TIMESTAMPTZ NULL,
    CONSTRAINT fk_token_families_user FOREIGN KEY (user_id) REFERENCES users (id)
);
CREATE INDEX idx_token_families_user_status ON token_families (user_id, revoked_at);
CREATE INDEX idx_token_families_expires ON token_families (expires_at);

CREATE TABLE refresh_tokens (
    id VARCHAR(36) PRIMARY KEY,
    family_id VARCHAR(36) NOT NULL,
    parent_id VARCHAR(36) NULL,
    token_digest BYTEA NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    used_at TIMESTAMPTZ NULL,
    revoked_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT uq_refresh_tokens_parent UNIQUE (parent_id),
    CONSTRAINT uq_refresh_tokens_digest UNIQUE (token_digest),
    CONSTRAINT chk_refresh_tokens_digest CHECK (octet_length(token_digest) = 32),
    CONSTRAINT fk_refresh_tokens_family FOREIGN KEY (family_id) REFERENCES token_families (id) ON DELETE CASCADE,
    CONSTRAINT fk_refresh_tokens_parent FOREIGN KEY (parent_id) REFERENCES refresh_tokens (id)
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
