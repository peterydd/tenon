-- +goose Up
CREATE TABLE users (
    id CHAR(36) NOT NULL,
    email VARCHAR(320) NOT NULL,
    password_hash TEXT NOT NULL,
    status VARCHAR(16) NOT NULL,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    PRIMARY KEY (id),
    CONSTRAINT uq_users_email UNIQUE (email),
    CONSTRAINT chk_users_status CHECK (status IN ('active', 'disabled')),
    KEY idx_users_email (email)
) ENGINE=InnoDB;

CREATE TABLE roles (
    id CHAR(36) NOT NULL,
    `key` VARCHAR(128) NOT NULL,
    name VARCHAR(255) NOT NULL,
    description TEXT NOT NULL,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    PRIMARY KEY (id),
    CONSTRAINT uq_roles_key UNIQUE (`key`)
) ENGINE=InnoDB;

CREATE TABLE permissions (
    id CHAR(36) NOT NULL,
    `key` VARCHAR(128) NOT NULL,
    description TEXT NOT NULL,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    PRIMARY KEY (id),
    CONSTRAINT uq_permissions_key UNIQUE (`key`)
) ENGINE=InnoDB;

CREATE TABLE user_roles (
    user_id CHAR(36) NOT NULL,
    role_id CHAR(36) NOT NULL,
    PRIMARY KEY (user_id, role_id),
    CONSTRAINT fk_user_roles_user FOREIGN KEY (user_id) REFERENCES users (id),
    CONSTRAINT fk_user_roles_role FOREIGN KEY (role_id) REFERENCES roles (id)
) ENGINE=InnoDB;

CREATE TABLE role_permissions (
    role_id CHAR(36) NOT NULL,
    permission_id CHAR(36) NOT NULL,
    PRIMARY KEY (role_id, permission_id),
    CONSTRAINT fk_role_permissions_role FOREIGN KEY (role_id) REFERENCES roles (id),
    CONSTRAINT fk_role_permissions_permission FOREIGN KEY (permission_id) REFERENCES permissions (id)
) ENGINE=InnoDB;

CREATE TABLE token_families (
    id CHAR(36) NOT NULL,
    user_id CHAR(36) NOT NULL,
    expires_at DATETIME(6) NOT NULL,
    revoked_at DATETIME(6) NULL,
    revoke_reason VARCHAR(128) NULL,
    created_at DATETIME(6) NOT NULL,
    last_used_at DATETIME(6) NULL,
    PRIMARY KEY (id),
    KEY idx_token_families_user_status (user_id, revoked_at),
    KEY idx_token_families_expires (expires_at),
    CONSTRAINT fk_token_families_user FOREIGN KEY (user_id) REFERENCES users (id)
) ENGINE=InnoDB;

CREATE TABLE refresh_tokens (
    id CHAR(36) NOT NULL,
    family_id CHAR(36) NOT NULL,
    parent_id CHAR(36) NULL,
    token_digest BINARY(32) NOT NULL,
    expires_at DATETIME(6) NOT NULL,
    used_at DATETIME(6) NULL,
    revoked_at DATETIME(6) NULL,
    created_at DATETIME(6) NOT NULL,
    PRIMARY KEY (id),
    CONSTRAINT uq_refresh_tokens_parent UNIQUE (parent_id),
    CONSTRAINT uq_refresh_tokens_digest UNIQUE (token_digest),
    KEY idx_refresh_tokens_family (family_id),
    KEY idx_refresh_tokens_expires (expires_at),
    CONSTRAINT chk_refresh_tokens_digest CHECK (OCTET_LENGTH(token_digest) = 32),
    CONSTRAINT fk_refresh_tokens_family FOREIGN KEY (family_id) REFERENCES token_families (id) ON DELETE CASCADE,
    CONSTRAINT fk_refresh_tokens_parent FOREIGN KEY (parent_id) REFERENCES refresh_tokens (id)
) ENGINE=InnoDB;

INSERT INTO roles (id, `key`, name, description, created_at, updated_at)
VALUES ('019b14d8-0000-7000-8000-000000000001', 'admin', 'Administrator', 'Full Identity administration access', CURRENT_TIMESTAMP(6), CURRENT_TIMESTAMP(6));

INSERT INTO permissions (id, `key`, description, created_at, updated_at)
VALUES
    ('019b14d8-0000-7000-8000-000000000002', 'users.read', 'Read users', CURRENT_TIMESTAMP(6), CURRENT_TIMESTAMP(6)),
    ('019b14d8-0000-7000-8000-000000000003', 'users.write', 'Create, update, disable, and assign users', CURRENT_TIMESTAMP(6), CURRENT_TIMESTAMP(6)),
    ('019b14d8-0000-7000-8000-000000000004', 'roles.read', 'Read roles', CURRENT_TIMESTAMP(6), CURRENT_TIMESTAMP(6)),
    ('019b14d8-0000-7000-8000-000000000005', 'permissions.read', 'Read permissions', CURRENT_TIMESTAMP(6), CURRENT_TIMESTAMP(6));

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
