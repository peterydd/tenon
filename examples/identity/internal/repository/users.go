package repository

import (
	"context"
	"errors"
	"strings"
	"time"

	gormdb "github.com/peterydd/tenon/database/gorm"
	"github.com/peterydd/tenon/examples/identity/internal/model"
	"github.com/peterydd/tenon/examples/identity/internal/service"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const maxRepositoryPageLimit = 100

// CreateUser persists a normalized active or disabled account without exposing
// its password hash in the returned DTO.
func (r *Repository) CreateUser(ctx context.Context, record service.UserCreateRecord) (service.User, error) {
	if err := validContext(ctx); err != nil {
		return service.User{}, err
	}
	record.Email = normalizeRepositoryEmail(record.Email)
	if record.ID == "" || record.Email == "" || record.PasswordHash == "" || record.Status == "" || record.CreatedAt.IsZero() || record.UpdatedAt.IsZero() {
		return service.User{}, opError("create user", errors.New("invalid user record"))
	}
	row := model.User{ID: record.ID, Email: record.Email, PasswordHash: record.PasswordHash, Status: record.Status, CreatedAt: record.CreatedAt, UpdatedAt: record.UpdatedAt}
	if err := r.db.WithContext(ctx).Create(&row).Error; err != nil {
		return service.User{}, opError("create user", err)
	}
	return userDTO(row, nil), nil
}

// GetUser loads one account with its current role assignments.
func (r *Repository) GetUser(ctx context.Context, id string) (service.User, error) {
	if err := validContext(ctx); err != nil {
		return service.User{}, err
	}
	var row model.User
	if err := r.db.WithContext(ctx).Where("id = ?", id).First(&row).Error; err != nil {
		return service.User{}, opError("get user", err)
	}
	roles, err := r.rolesForUser(ctx, id)
	if err != nil {
		return service.User{}, opError("get user", err)
	}
	return userDTO(row, roles), nil
}

// ListUsers returns accounts ordered by creation time and ID.
func (r *Repository) ListUsers(ctx context.Context, page service.Page) ([]service.User, error) {
	if err := validContext(ctx); err != nil {
		return nil, err
	}
	page, err := normalizeRepositoryPage(page)
	if err != nil {
		return nil, opError("list users", err)
	}
	var rows []model.User
	if err := r.db.WithContext(ctx).Order("created_at ASC, id ASC").Limit(page.Limit).Offset(page.Offset).Find(&rows).Error; err != nil {
		return nil, opError("list users", err)
	}
	users := make([]service.User, 0, len(rows))
	for _, row := range rows {
		roles, roleErr := r.rolesForUser(ctx, row.ID)
		if roleErr != nil {
			return nil, opError("list users", roleErr)
		}
		users = append(users, userDTO(row, roles))
	}
	return users, nil
}

// UpdateEmail atomically updates one account's normalized email.
func (r *Repository) UpdateEmail(ctx context.Context, id, email string, now time.Time) (service.User, error) {
	if err := validContext(ctx); err != nil {
		return service.User{}, err
	}
	var result service.User
	err := gormdb.WithTransaction(ctx, r.db, nil, func(tx *gorm.DB) error {
		var row model.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).First(&row).Error; err != nil {
			return err
		}
		row.Email = normalizeRepositoryEmail(email)
		row.UpdatedAt = now
		if err := tx.Model(&row).Select("email", "updated_at").Updates(&row).Error; err != nil {
			return err
		}
		roles, err := rolesForUserTx(tx, id)
		if err != nil {
			return err
		}
		result = userDTO(row, roles)
		return nil
	})
	if err != nil {
		return service.User{}, opError("update user email", err)
	}
	return result, nil
}

// DisableUser disables an account and revokes every currently-live token
// family in one transaction. The user row is retained for auditability.
func (r *Repository) DisableUser(ctx context.Context, id string, now time.Time) error {
	if err := validContext(ctx); err != nil {
		return err
	}
	err := gormdb.WithTransaction(ctx, r.db, nil, func(tx *gorm.DB) error {
		var row model.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).First(&row).Error; err != nil {
			return err
		}
		if row.Status == "active" {
			row.Status = "disabled"
			row.UpdatedAt = now
			if err := tx.Model(&row).Select("status", "updated_at").Updates(&row).Error; err != nil {
				return err
			}
		}
		reason := "user_disabled"
		return tx.Model(&model.TokenFamily{}).Where("user_id = ? AND revoked_at IS NULL", id).Updates(map[string]any{"revoked_at": now, "revoke_reason": reason}).Error
	})
	if err != nil {
		return opError("disable user", err)
	}
	return nil
}

// ReplaceRoles validates every role before replacing the complete assignment
// set, so invalid input leaves existing assignments unchanged.
func (r *Repository) ReplaceRoles(ctx context.Context, userID string, roleIDs []string, now time.Time) error {
	if err := validContext(ctx); err != nil {
		return err
	}
	err := gormdb.WithTransaction(ctx, r.db, nil, func(tx *gorm.DB) error {
		var user model.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", userID).First(&user).Error; err != nil {
			return err
		}
		unique := uniqueStrings(roleIDs)
		if len(unique) > 0 {
			var count int64
			if err := tx.Model(&model.Role{}).Where("id IN ?", unique).Count(&count).Error; err != nil {
				return err
			}
			if count != int64(len(unique)) {
				return gorm.ErrRecordNotFound
			}
		}
		if err := tx.Where("user_id = ?", userID).Delete(&model.UserRole{}).Error; err != nil {
			return err
		}
		for _, roleID := range unique {
			if err := tx.Create(&model.UserRole{UserID: userID, RoleID: roleID}).Error; err != nil {
				return err
			}
		}
		_ = now
		return nil
	})
	if err != nil {
		return opError("replace user roles", err)
	}
	return nil
}

// ListRoles returns the fixed role catalog in stable key order.
func (r *Repository) ListRoles(ctx context.Context) ([]service.Role, error) {
	if err := validContext(ctx); err != nil {
		return nil, err
	}
	var rows []model.Role
	if err := r.db.WithContext(ctx).
		Order(clause.OrderByColumn{Column: clause.Column{Name: "key"}}).
		Order(clause.OrderByColumn{Column: clause.Column{Name: "id"}}).
		Find(&rows).Error; err != nil {
		return nil, opError("list roles", err)
	}
	roles := make([]service.Role, 0, len(rows))
	for _, row := range rows {
		roles = append(roles, service.Role{ID: row.ID, Key: row.Key, Name: row.Name, Description: row.Description})
	}
	return roles, nil
}

// ListPermissions returns the fixed permission catalog in stable key order.
func (r *Repository) ListPermissions(ctx context.Context) ([]service.Permission, error) {
	if err := validContext(ctx); err != nil {
		return nil, err
	}
	var rows []model.Permission
	if err := r.db.WithContext(ctx).
		Order(clause.OrderByColumn{Column: clause.Column{Name: "key"}}).
		Order(clause.OrderByColumn{Column: clause.Column{Name: "id"}}).
		Find(&rows).Error; err != nil {
		return nil, opError("list permissions", err)
	}
	permissions := make([]service.Permission, 0, len(rows))
	for _, row := range rows {
		permissions = append(permissions, service.Permission{ID: row.ID, Key: row.Key, Description: row.Description})
	}
	return permissions, nil
}

// BootstrapAdmin creates an account and assigns the fixed admin role in one
// transaction. It never changes credentials for an existing email.
func (r *Repository) BootstrapAdmin(ctx context.Context, record service.UserCreateRecord, role string) (service.User, error) {
	if err := validContext(ctx); err != nil {
		return service.User{}, err
	}
	record.Email = normalizeRepositoryEmail(record.Email)
	var result service.User
	err := gormdb.WithTransaction(ctx, r.db, nil, func(tx *gorm.DB) error {
		var existing model.User
		if err := tx.Where("email = ?", record.Email).First(&existing).Error; err == nil {
			return gorm.ErrDuplicatedKey
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var admin model.Role
		roleKey := clause.Eq{Column: clause.Column{Table: "roles", Name: "key"}, Value: role}
		query := tx.Where(roleKey)
		if role != "admin" {
			query = tx.Where(clause.Or(
				clause.Eq{Column: clause.Column{Table: "roles", Name: "id"}, Value: role},
				roleKey,
			))
		}
		if err := query.First(&admin).Error; err != nil {
			return err
		}
		row := model.User{ID: record.ID, Email: record.Email, PasswordHash: record.PasswordHash, Status: record.Status, CreatedAt: record.CreatedAt, UpdatedAt: record.UpdatedAt}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		if err := tx.Create(&model.UserRole{UserID: row.ID, RoleID: admin.ID}).Error; err != nil {
			return err
		}
		result = userDTO(row, []service.Role{{ID: admin.ID, Key: admin.Key, Name: admin.Name, Description: admin.Description}})
		return nil
	})
	if err != nil {
		return service.User{}, opError("bootstrap admin", err)
	}
	return result, nil
}

func normalizeRepositoryEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

func normalizeRepositoryPage(page service.Page) (service.Page, error) {
	if page.Limit == 0 {
		page.Limit = 50
	}
	if page.Limit < 1 || page.Limit > maxRepositoryPageLimit || page.Offset < 0 {
		return service.Page{}, errors.New("invalid user page")
	}
	return page, nil
}

func uniqueStrings(values []string) []string {
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func (r *Repository) rolesForUser(ctx context.Context, userID string) ([]service.Role, error) {
	return rolesForUserTx(r.db.WithContext(ctx), userID)
}

func rolesForUserTx(tx *gorm.DB, userID string) ([]service.Role, error) {
	var rows []model.Role
	err := tx.Table("roles").
		Joins("JOIN user_roles ON user_roles.role_id = roles.id").
		Where("user_roles.user_id = ?", userID).
		Order(clause.OrderByColumn{Column: clause.Column{Table: "roles", Name: "key"}}).
		Order(clause.OrderByColumn{Column: clause.Column{Table: "roles", Name: "id"}}).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	roles := make([]service.Role, 0, len(rows))
	for _, row := range rows {
		roles = append(roles, service.Role{ID: row.ID, Key: row.Key, Name: row.Name, Description: row.Description})
	}
	return roles, nil
}

func userDTO(row model.User, roles []service.Role) service.User {
	return service.User{ID: row.ID, Email: row.Email, Status: row.Status, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, Roles: append([]service.Role(nil), roles...)}
}

var _ service.UserRepository = (*Repository)(nil)
