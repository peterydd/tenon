// Package model contains persistence-only Identity data models.
package model

import "time"

// User is the persisted identity account.
type User struct {
	ID           string    `gorm:"type:char(36);primaryKey"`
	Email        string    `gorm:"type:varchar(320);not null;uniqueIndex"`
	PasswordHash string    `gorm:"type:text;not null"`
	Status       string    `gorm:"type:varchar(16);not null"`
	CreatedAt    time.Time `gorm:"not null"`
	UpdatedAt    time.Time `gorm:"not null"`
}

// TableName returns the database table name for User.
func (User) TableName() string { return "users" }

// Role is a persisted RBAC role.
type Role struct {
	ID          string    `gorm:"type:char(36);primaryKey"`
	Key         string    `gorm:"type:varchar(128);not null;uniqueIndex"`
	Name        string    `gorm:"type:varchar(255);not null"`
	Description string    `gorm:"type:text;not null"`
	CreatedAt   time.Time `gorm:"not null"`
	UpdatedAt   time.Time `gorm:"not null"`
}

// TableName returns the database table name for Role.
func (Role) TableName() string { return "roles" }

// Permission is a persisted RBAC permission catalog entry.
type Permission struct {
	ID          string    `gorm:"type:char(36);primaryKey"`
	Key         string    `gorm:"type:varchar(128);not null;uniqueIndex"`
	Description string    `gorm:"type:text;not null"`
	CreatedAt   time.Time `gorm:"not null"`
	UpdatedAt   time.Time `gorm:"not null"`
}

// TableName returns the database table name for Permission.
func (Permission) TableName() string { return "permissions" }

// UserRole associates a user with a role.
type UserRole struct {
	UserID string `gorm:"type:char(36);primaryKey"`
	RoleID string `gorm:"type:char(36);primaryKey"`
}

// TableName returns the database table name for UserRole.
func (UserRole) TableName() string { return "user_roles" }

// RolePermission associates a role with a permission.
type RolePermission struct {
	RoleID       string `gorm:"type:char(36);primaryKey"`
	PermissionID string `gorm:"type:char(36);primaryKey"`
}

// TableName returns the database table name for RolePermission.
func (RolePermission) TableName() string { return "role_permissions" }

// TokenFamily is the persisted lifetime and revocation state for a session.
type TokenFamily struct {
	ID           string     `gorm:"type:char(36);primaryKey"`
	UserID       string     `gorm:"type:char(36);not null;index:idx_token_families_user_status"`
	ExpiresAt    time.Time  `gorm:"not null;index:idx_token_families_expires"`
	RevokedAt    *time.Time `gorm:"index:idx_token_families_user_status"`
	RevokeReason *string    `gorm:"type:varchar(128)"`
	CreatedAt    time.Time  `gorm:"not null"`
	LastUsedAt   *time.Time
}

// TableName returns the database table name for TokenFamily.
func (TokenFamily) TableName() string { return "token_families" }

// RefreshToken is a persisted one-time refresh credential.
type RefreshToken struct {
	ID          string    `gorm:"type:char(36);primaryKey"`
	FamilyID    string    `gorm:"type:char(36);not null;index:idx_refresh_tokens_family"`
	ParentID    *string   `gorm:"type:char(36);uniqueIndex"`
	TokenDigest []byte    `gorm:"type:binary(32);not null;uniqueIndex"`
	ExpiresAt   time.Time `gorm:"not null;index:idx_refresh_tokens_expires"`
	UsedAt      *time.Time
	RevokedAt   *time.Time
	CreatedAt   time.Time `gorm:"not null"`
}

// TableName returns the database table name for RefreshToken.
func (RefreshToken) TableName() string { return "refresh_tokens" }
