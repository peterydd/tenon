package identityhttp

import (
	"errors"

	"github.com/gin-gonic/gin"
)

// RegisterRoutes registers the complete versioned Identity API.
func (h *Handler) RegisterRoutes(routes gin.IRoutes) error {
	if h == nil {
		return errors.New("identity handler is nil")
	}
	if routes == nil {
		return errors.New("identity routes are required")
	}
	usersRead, err := h.middleware.RequirePermissions("users.read")
	if err != nil {
		return err
	}
	usersWrite, err := h.middleware.RequirePermissions("users.write")
	if err != nil {
		return err
	}
	rolesRead, err := h.middleware.RequirePermissions("roles.read")
	if err != nil {
		return err
	}
	permissionsRead, err := h.middleware.RequirePermissions("permissions.read")
	if err != nil {
		return err
	}

	routes.POST("/v1/auth/login", h.login)
	routes.POST("/v1/auth/refresh", h.refresh)
	routes.POST("/v1/auth/logout", h.logout)
	routes.POST("/v1/auth/logout-all", h.middleware.Authenticate(), h.logoutAll)
	routes.GET("/v1/auth/me", h.middleware.Authenticate(), h.currentUser)

	routes.GET("/v1/users", h.middleware.Authenticate(), usersRead, h.listUsers)
	routes.POST("/v1/users", h.middleware.Authenticate(), usersWrite, h.createUser)
	routes.GET("/v1/users/:id", h.middleware.Authenticate(), usersRead, h.getUser)
	routes.PATCH("/v1/users/:id", h.middleware.Authenticate(), usersWrite, h.updateUser)
	routes.POST("/v1/users/:id/disable", h.middleware.Authenticate(), usersWrite, h.disableUser)
	routes.PUT("/v1/users/:id/roles", h.middleware.Authenticate(), usersWrite, h.replaceRoles)
	routes.GET("/v1/roles", h.middleware.Authenticate(), rolesRead, h.listRoles)
	routes.GET("/v1/permissions", h.middleware.Authenticate(), permissionsRead, h.listPermissions)
	return nil
}
