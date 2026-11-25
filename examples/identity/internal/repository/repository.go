// Package repository contains transactional persistence for the Identity example.
package repository

import (
	"errors"

	"gorm.io/gorm"
)

// Repository persists Identity authentication state in GORM.
type Repository struct {
	db       *gorm.DB
	rotateMu chan struct{}
}

// New validates a GORM handle and creates a repository. It never migrates the database.
func New(db *gorm.DB) (*Repository, error) {
	if db == nil {
		return nil, errors.New("identity repository database is required")
	}
	return &Repository{db: db, rotateMu: make(chan struct{}, 1)}, nil
}
