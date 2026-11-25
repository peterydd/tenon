package repository

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/peterydd/tenon/auth"
	gormdb "github.com/peterydd/tenon/database/gorm"
	"github.com/peterydd/tenon/examples/identity/internal/model"
	"github.com/peterydd/tenon/examples/identity/internal/service"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var errInvalidSession = errors.New("invalid identity session")

type operationError struct {
	op   string
	base error
}

func (e *operationError) Error() string { return e.op }
func (e *operationError) Unwrap() error { return e.base }

func opError(op string, err error) error {
	if err == nil {
		return &operationError{op: op}
	}
	return &operationError{op: op, base: err}
}

func validContext(ctx context.Context) error {
	if ctx == nil {
		return errors.New("identity repository context is required")
	}
	return nil
}

// FindLoginUser loads the normalized email's current login state.
func (r *Repository) FindLoginUser(ctx context.Context, email string) (service.LoginUser, error) {
	if err := validContext(ctx); err != nil {
		return service.LoginUser{}, err
	}
	var user model.User
	query := strings.ToLower(strings.TrimSpace(email))
	if err := r.db.WithContext(ctx).Where("email = ?", query).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return service.LoginUser{}, opError("find login user", err)
		}
		return service.LoginUser{}, opError("find login user", err)
	}
	return service.LoginUser{ID: user.ID, PasswordHash: user.PasswordHash, Status: user.Status}, nil
}

// CreateLoginSession atomically revalidates the user and creates a token family.
func (r *Repository) CreateLoginSession(ctx context.Context, email, expectedHash string, upgradedHash *string, family service.FamilyInput, token service.RefreshInput) error {
	if err := validContext(ctx); err != nil {
		return err
	}
	if family.ID == "" || token.ID == "" || family.ExpiresAt.IsZero() || family.CreatedAt.IsZero() || token.CreatedAt.IsZero() {
		return opError("create login session", errInvalidSession)
	}
	err := gormdb.WithTransaction(ctx, r.db, nil, func(tx *gorm.DB) error {
		var user model.User
		query := strings.ToLower(strings.TrimSpace(email))
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("email = ?", query).First(&user).Error; err != nil {
			return err
		}
		if user.Status != "active" || user.PasswordHash != expectedHash {
			return errInvalidSession
		}
		if upgradedHash != nil {
			user.PasswordHash = *upgradedHash
			user.UpdatedAt = token.CreatedAt
			if err := tx.Model(&user).Select("password_hash", "updated_at").Updates(&user).Error; err != nil {
				return err
			}
		}
		persistedFamily := model.TokenFamily{ID: family.ID, UserID: user.ID, ExpiresAt: family.ExpiresAt, CreatedAt: family.CreatedAt}
		if err := tx.Create(&persistedFamily).Error; err != nil {
			return err
		}
		persistedToken := model.RefreshToken{ID: token.ID, FamilyID: family.ID, TokenDigest: append([]byte(nil), token.Digest[:]...), ExpiresAt: family.ExpiresAt, CreatedAt: token.CreatedAt}
		return tx.Create(&persistedToken).Error
	})
	if err != nil {
		return opError("create login session", err)
	}
	return nil
}

// RotateRefresh atomically consumes a refresh token and invokes prepare before mutation.
func (r *Repository) RotateRefresh(ctx context.Context, digest [32]byte, child service.RefreshInput, now time.Time, prepare func(string, string) error) (service.RotationResult, error) {
	if err := validContext(ctx); err != nil {
		return service.RotationResult{}, err
	}
	if child.ID == "" || child.CreatedAt.IsZero() {
		return service.RotationResult{Outcome: service.RotationInvalid}, nil
	}
	select {
	case r.rotateMu <- struct{}{}:
	case <-ctx.Done():
		return service.RotationResult{}, ctx.Err()
	}
	defer func() { <-r.rotateMu }()
	result := service.RotationResult{Outcome: service.RotationInvalid}
	err := gormdb.WithTransaction(ctx, r.db, nil, func(tx *gorm.DB) error {
		var token model.RefreshToken
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("token_digest = ?", digest[:]).First(&token).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		var family model.TokenFamily
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&family, "id = ?", token.FamilyID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		result.UserID, result.FamilyID, result.FamilyExpiresAt = family.UserID, family.ID, family.ExpiresAt
		var user model.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&user, "id = ?", family.UserID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if token.UsedAt != nil {
			if family.RevokedAt == nil {
				stamp := now
				reason := "refresh_replay"
				if err := tx.Model(&family).Updates(map[string]any{"revoked_at": &stamp, "revoke_reason": &reason}).Error; err != nil {
					return err
				}
			}
			result.Outcome = service.RotationReplay
			return nil
		}
		if user.Status != "active" || family.RevokedAt != nil || !family.ExpiresAt.After(now) || token.RevokedAt != nil || !token.ExpiresAt.After(now) {
			return nil
		}
		if prepare != nil {
			if err := prepare(family.UserID, family.ID); err != nil {
				return err
			}
		}
		used := now
		if err := tx.Model(&token).Updates(map[string]any{"used_at": &used}).Error; err != nil {
			return err
		}
		if err := tx.Model(&family).Updates(map[string]any{"last_used_at": &used}).Error; err != nil {
			return err
		}
		persistedChild := model.RefreshToken{ID: child.ID, FamilyID: family.ID, ParentID: &token.ID, TokenDigest: append([]byte(nil), child.Digest[:]...), ExpiresAt: family.ExpiresAt, CreatedAt: child.CreatedAt}
		if err := tx.Create(&persistedChild).Error; err != nil {
			return err
		}
		result.Outcome = service.RotationRotated
		return nil
	})
	if err != nil {
		return result, opError("rotate refresh", err)
	}
	return result, nil
}

// RevokeByDigest idempotently revokes the family containing a refresh token.
func (r *Repository) RevokeByDigest(ctx context.Context, digest [32]byte, now time.Time, reason string) error {
	if err := validContext(ctx); err != nil {
		return err
	}
	err := gormdb.WithTransaction(ctx, r.db, nil, func(tx *gorm.DB) error {
		var token model.RefreshToken
		if err := tx.Where("token_digest = ?", digest[:]).First(&token).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		var family model.TokenFamily
		if err := tx.First(&family, "id = ?", token.FamilyID).Error; err != nil {
			return err
		}
		if family.RevokedAt != nil {
			return nil
		}
		stamp := now
		return tx.Model(&family).Updates(map[string]any{"revoked_at": &stamp, "revoke_reason": &reason}).Error
	})
	if err != nil {
		return opError("revoke session", err)
	}
	return nil
}

// RevokeAll idempotently revokes every family belonging to a user.
func (r *Repository) RevokeAll(ctx context.Context, userID string, now time.Time, reason string) error {
	if err := validContext(ctx); err != nil {
		return err
	}
	err := gormdb.WithTransaction(ctx, r.db, nil, func(tx *gorm.DB) error {
		stamp := now
		return tx.Model(&model.TokenFamily{}).Where("user_id = ? AND revoked_at IS NULL", userID).Updates(map[string]any{"revoked_at": &stamp, "revoke_reason": &reason}).Error
	})
	if err != nil {
		return opError("revoke all sessions", err)
	}
	return nil
}

// PurgeExpired removes families expired at or before cutoff and their refresh tokens.
func (r *Repository) PurgeExpired(ctx context.Context, cutoff time.Time) (int64, error) {
	if err := validContext(ctx); err != nil {
		return 0, err
	}
	var deleted int64
	err := gormdb.WithTransaction(ctx, r.db, nil, func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM refresh_tokens WHERE family_id IN (SELECT id FROM token_families WHERE expires_at <= ?)", cutoff).Error; err != nil {
			return err
		}
		result := tx.Where("expires_at <= ?", cutoff).Delete(&model.TokenFamily{})
		deleted = result.RowsAffected
		return result.Error
	})
	if err != nil {
		return 0, opError("purge expired sessions", err)
	}
	return deleted, nil
}

// Resolve loads current user, family, role, and permission state for a session.
func (r *Repository) Resolve(ctx context.Context, subjectID, sessionID string) (*auth.Identity, error) {
	if err := validContext(ctx); err != nil {
		return nil, err
	}
	if subjectID == "" || sessionID == "" {
		return nil, opError("resolve identity", errInvalidSession)
	}
	type resolveRow struct {
		FamilyID      string  `gorm:"column:family_id"`
		PermissionKey *string `gorm:"column:permission_key"`
	}
	var rows []resolveRow
	query := `SELECT f.id AS family_id, p.key AS permission_key
FROM users AS u
JOIN token_families AS f ON f.user_id = u.id
LEFT JOIN user_roles AS ur ON ur.user_id = u.id
LEFT JOIN role_permissions AS rp ON rp.role_id = ur.role_id
LEFT JOIN permissions AS p ON p.id = rp.permission_id
WHERE u.id = ? AND u.status = 'active'
  AND f.id = ? AND f.revoked_at IS NULL AND f.expires_at > ?
ORDER BY p.key`
	err := gormdb.WithTransaction(ctx, r.db, nil, func(tx *gorm.DB) error {
		return tx.Raw(query, subjectID, sessionID, time.Now().UTC()).Scan(&rows).Error
	})
	if err != nil {
		return nil, opError("resolve identity", err)
	}
	if len(rows) == 0 {
		return nil, opError("resolve identity", errInvalidSession)
	}
	permissions := make([]string, 0, len(rows))
	seen := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		if row.PermissionKey == nil || *row.PermissionKey == "" {
			continue
		}
		if _, ok := seen[*row.PermissionKey]; ok {
			continue
		}
		seen[*row.PermissionKey] = struct{}{}
		permissions = append(permissions, *row.PermissionKey)
	}
	identity, err := auth.NewIdentity(subjectID, rows[0].FamilyID, permissions)
	if err != nil {
		return nil, opError("resolve identity", err)
	}
	return identity, nil
}

// Compile-time assertion that Repository implements the service port.
var _ service.AuthRepository = (*Repository)(nil)
