// Package identityhttp exposes the reference Identity JSON API.
package identityhttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/peterydd/tenon/apperr"
	coreauth "github.com/peterydd/tenon/auth"
	"github.com/peterydd/tenon/examples/identity/internal/service"
	gintransport "github.com/peterydd/tenon/transport/gin"
)

const maxJSONBody = 64 << 10

// AuthService is the minimal authentication service surface used by handlers.
type AuthService interface {
	Login(context.Context, string, string, string) (service.TokenPair, error)
	Refresh(context.Context, string) (service.TokenPair, error)
	Logout(context.Context, string) error
	LogoutAll(context.Context, string) error
}

// UserService is the minimal management service surface used by handlers.
type UserService interface {
	Get(context.Context, string) (service.User, error)
	List(context.Context, service.Page) ([]service.User, error)
	Create(context.Context, string, string) (service.User, error)
	UpdateEmail(context.Context, string, string) (service.User, error)
	Disable(context.Context, string) error
	ReplaceRoles(context.Context, string, []string) error
	ListRoles(context.Context) ([]service.Role, error)
	ListPermissions(context.Context) ([]service.Permission, error)
}

// Handler contains transport-only Identity request handling.
type Handler struct {
	auth       AuthService
	users      UserService
	middleware *gintransport.AuthMiddleware
}

// New validates dependencies and constructs an Identity HTTP handler.
func New(authService AuthService, userService UserService, middleware *gintransport.AuthMiddleware) (*Handler, error) {
	if nilInterface(authService) {
		return nil, errors.New("identity auth service is required")
	}
	if nilInterface(userService) {
		return nil, errors.New("identity user service is required")
	}
	if middleware == nil {
		return nil, errors.New("identity auth middleware is required")
	}
	return &Handler{auth: authService, users: userService, middleware: middleware}, nil
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

type userCreateRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type userUpdateRequest struct {
	Email string `json:"email"`
}

type roleReplaceRequest struct {
	RoleIDs []string `json:"role_ids"`
}

type tokenResponse struct {
	TokenType        string    `json:"token_type"`
	AccessToken      string    `json:"access_token"`
	AccessExpiresAt  time.Time `json:"access_expires_at"`
	RefreshToken     string    `json:"refresh_token"`
	RefreshExpiresAt time.Time `json:"refresh_expires_at"`
}

type roleResponse struct {
	ID          string `json:"id"`
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type permissionResponse struct {
	ID          string `json:"id"`
	Key         string `json:"key"`
	Description string `json:"description"`
}

type userResponse struct {
	ID        string         `json:"id"`
	Email     string         `json:"email"`
	Status    string         `json:"status"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	Roles     []roleResponse `json:"roles"`
}

func (h *Handler) login(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var request loginRequest
	if err := decodeJSON(c, &request); err != nil {
		h.abort(c, err)
		return
	}
	pair, err := h.auth.Login(c.Request.Context(), request.Email, request.Password, c.ClientIP())
	if err != nil {
		h.abort(c, err)
		return
	}
	h.writeToken(c, pair)
}

func (h *Handler) refresh(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var request refreshRequest
	if err := decodeJSON(c, &request); err != nil {
		h.abort(c, err)
		return
	}
	pair, err := h.auth.Refresh(c.Request.Context(), request.RefreshToken)
	if err != nil {
		h.abort(c, err)
		return
	}
	h.writeToken(c, pair)
}

func (h *Handler) logout(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var request refreshRequest
	if err := decodeJSON(c, &request); err != nil {
		h.abort(c, err)
		return
	}
	if err := h.auth.Logout(c.Request.Context(), request.RefreshToken); err != nil {
		h.abort(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) logoutAll(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if err := requireAccept(c); err != nil {
		h.abort(c, err)
		return
	}
	identity, ok := requestIdentity(c)
	if !ok {
		h.abort(c, unauthenticated())
		return
	}
	if err := h.auth.LogoutAll(c.Request.Context(), identity.SubjectID()); err != nil {
		h.abort(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) currentUser(c *gin.Context) {
	if err := requireAccept(c); err != nil {
		h.abort(c, err)
		return
	}
	identity, ok := requestIdentity(c)
	if !ok {
		h.abort(c, unauthenticated())
		return
	}
	user, err := h.users.Get(c.Request.Context(), identity.SubjectID())
	if err != nil {
		h.abort(c, err)
		return
	}
	c.JSON(http.StatusOK, toUserResponse(user))
}

func (h *Handler) listUsers(c *gin.Context) {
	if err := requireAccept(c); err != nil {
		h.abort(c, err)
		return
	}
	page, err := parsePage(c)
	if err != nil {
		h.abort(c, err)
		return
	}
	users, err := h.users.List(c.Request.Context(), page)
	if err != nil {
		h.abort(c, err)
		return
	}
	result := make([]userResponse, len(users))
	for i := range users {
		result[i] = toUserResponse(users[i])
	}
	c.JSON(http.StatusOK, result)
}

func (h *Handler) createUser(c *gin.Context) {
	var request userCreateRequest
	if err := decodeJSON(c, &request); err != nil {
		h.abort(c, err)
		return
	}
	user, err := h.users.Create(c.Request.Context(), request.Email, request.Password)
	if err != nil {
		h.abort(c, err)
		return
	}
	c.JSON(http.StatusCreated, toUserResponse(user))
}

func (h *Handler) getUser(c *gin.Context) {
	if err := requireAccept(c); err != nil {
		h.abort(c, err)
		return
	}
	user, err := h.users.Get(c.Request.Context(), c.Param("id"))
	if err != nil {
		h.abort(c, err)
		return
	}
	c.JSON(http.StatusOK, toUserResponse(user))
}

func (h *Handler) updateUser(c *gin.Context) {
	var request userUpdateRequest
	if err := decodeJSON(c, &request); err != nil {
		h.abort(c, err)
		return
	}
	user, err := h.users.UpdateEmail(c.Request.Context(), c.Param("id"), request.Email)
	if err != nil {
		h.abort(c, err)
		return
	}
	c.JSON(http.StatusOK, toUserResponse(user))
}

func (h *Handler) disableUser(c *gin.Context) {
	if err := requireAccept(c); err != nil {
		h.abort(c, err)
		return
	}
	if err := h.users.Disable(c.Request.Context(), c.Param("id")); err != nil {
		h.abort(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) replaceRoles(c *gin.Context) {
	var request roleReplaceRequest
	if err := decodeJSON(c, &request); err != nil {
		h.abort(c, err)
		return
	}
	if err := h.users.ReplaceRoles(c.Request.Context(), c.Param("id"), request.RoleIDs); err != nil {
		h.abort(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) listRoles(c *gin.Context) {
	if err := requireAccept(c); err != nil {
		h.abort(c, err)
		return
	}
	roles, err := h.users.ListRoles(c.Request.Context())
	if err != nil {
		h.abort(c, err)
		return
	}
	result := make([]roleResponse, len(roles))
	for i, role := range roles {
		result[i] = roleResponse{ID: role.ID, Key: role.Key, Name: role.Name, Description: role.Description}
	}
	c.JSON(http.StatusOK, result)
}

func (h *Handler) listPermissions(c *gin.Context) {
	if err := requireAccept(c); err != nil {
		h.abort(c, err)
		return
	}
	permissions, err := h.users.ListPermissions(c.Request.Context())
	if err != nil {
		h.abort(c, err)
		return
	}
	result := make([]permissionResponse, len(permissions))
	for i, permission := range permissions {
		result[i] = permissionResponse{ID: permission.ID, Key: permission.Key, Description: permission.Description}
	}
	c.JSON(http.StatusOK, result)
}

func (h *Handler) writeToken(c *gin.Context, pair service.TokenPair) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, tokenResponse{
		TokenType: pair.TokenType, AccessToken: pair.AccessToken, AccessExpiresAt: pair.AccessExpiresAt,
		RefreshToken: pair.RefreshToken, RefreshExpiresAt: pair.RefreshExpiresAt,
	})
}

func (h *Handler) abort(c *gin.Context, err error) {
	if err == nil {
		err = internalError()
	}
	if application, ok := apperr.As(err); ok {
		if application.Status == http.StatusUnauthorized {
			c.Header("WWW-Authenticate", "Bearer")
		}
		if application.Code == "rate_limited" {
			var retry interface{ RetryAfterDuration() time.Duration }
			if errors.As(err, &retry) {
				seconds := int64((retry.RetryAfterDuration() + time.Second - 1) / time.Second)
				if seconds < 1 {
					seconds = 1
				}
				c.Header("Retry-After", strconv.FormatInt(seconds, 10))
			}
		}
	}
	gintransport.Abort(c, err)
}

func decodeJSON(c *gin.Context, destination any) error {
	if !acceptsJSON(c) {
		return newHTTPError("not_acceptable", http.StatusNotAcceptable, "Not acceptable", "The requested representation is not supported")
	}
	contentType := c.GetHeader("Content-Type")
	if !isJSONContentType(contentType) {
		return newHTTPError("unsupported_media_type", http.StatusUnsupportedMediaType, "Unsupported media type", "Content-Type must be application/json")
	}
	if c.Request == nil || c.Request.Body == nil {
		return validation("request body is required")
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxJSONBody)
	decoder := json.NewDecoder(c.Request.Body)
	var raw json.RawMessage
	if err := decoder.Decode(&raw); err != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return validation("request body is invalid")
	}
	strict := json.NewDecoder(bytes.NewReader(raw))
	strict.DisallowUnknownFields()
	if err := strict.Decode(destination); err != nil {
		return validation("request body is invalid")
	}
	var strictTrailing any
	if err := strict.Decode(&strictTrailing); !errors.Is(err, io.EOF) {
		return validation("request body must contain one JSON value")
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return validation("request body must contain one JSON value")
	}
	return nil
}

func acceptsJSON(c *gin.Context) bool {
	value := strings.TrimSpace(c.GetHeader("Accept"))
	if value == "" || value == "*/*" {
		return true
	}
	for _, part := range strings.Split(value, ",") {
		pieces := strings.Split(part, ";")
		media := strings.TrimSpace(pieces[0])
		quality := "1"
		for _, parameter := range pieces[1:] {
			nameValue := strings.SplitN(strings.TrimSpace(parameter), "=", 2)
			if len(nameValue) == 2 && strings.EqualFold(strings.TrimSpace(nameValue[0]), "q") {
				quality = strings.TrimSpace(nameValue[1])
			}
		}
		if quality == "0" || quality == "0.0" || quality == "0.00" || quality == "0.000" {
			continue
		}
		if strings.EqualFold(media, "application/json") || media == "*/*" {
			return true
		}
	}
	return false
}

func isJSONContentType(value string) bool {
	media := strings.TrimSpace(strings.SplitN(value, ";", 2)[0])
	return strings.EqualFold(media, "application/json")
}

func parsePage(c *gin.Context) (service.Page, error) {
	page := service.Page{Limit: 50}
	if value := c.Query("limit"); value != "" {
		limit, err := strconv.Atoi(value)
		if err != nil || limit < 1 || limit > 100 {
			return service.Page{}, validation("limit is invalid")
		}
		page.Limit = limit
	}
	if value := c.Query("offset"); value != "" {
		offset, err := strconv.Atoi(value)
		if err != nil || offset < 0 {
			return service.Page{}, validation("offset is invalid")
		}
		page.Offset = offset
	}
	return page, nil
}

func requireAccept(c *gin.Context) error {
	if acceptsJSON(c) {
		return nil
	}
	return newHTTPError("not_acceptable", http.StatusNotAcceptable, "Not acceptable", "The requested representation is not supported")
}

func requestIdentity(c *gin.Context) (*coreauth.Identity, bool) {
	if c == nil || c.Request == nil {
		return nil, false
	}
	identity, ok := coreauth.IdentityFromContext(c.Request.Context())
	return identity, ok && identity != nil
}

func toUserResponse(user service.User) userResponse {
	roles := make([]roleResponse, len(user.Roles))
	for i, role := range user.Roles {
		roles[i] = roleResponse{ID: role.ID, Key: role.Key, Name: role.Name, Description: role.Description}
	}
	return userResponse{ID: user.ID, Email: user.Email, Status: user.Status, CreatedAt: user.CreatedAt, UpdatedAt: user.UpdatedAt, Roles: roles}
}

func validation(detail string) error {
	return newHTTPError("validation_error", http.StatusBadRequest, "Validation error", detail)
}

func unauthenticated() error {
	return newHTTPError("unauthenticated", http.StatusUnauthorized, "Unauthenticated", "Authentication is required")
}

func internalError() error {
	return newHTTPError("internal_error", http.StatusInternalServerError, "Internal error", "The request could not be completed")
}

func newHTTPError(code string, status int, title, detail string) error {
	problem, err := apperr.New(code, status, title, detail)
	if err != nil {
		return errors.New("build HTTP error")
	}
	return problem
}

func nilInterface(value any) bool {
	if value == nil {
		return true
	}
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}
