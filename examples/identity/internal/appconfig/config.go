// Package appconfig parses the environment used by the runnable Identity example.
package appconfig

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	sqldriver "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/peterydd/tenon/auth/token"
	"github.com/peterydd/tenon/database/migrate"
)

// Mode controls which command-specific environment values are required.
type Mode uint8

const (
	// ModeMigrate loads only database settings.
	ModeMigrate Mode = iota
	// ModeBootstrap loads database and initial administrator settings.
	ModeBootstrap
	// ModeServer loads the complete server configuration.
	ModeServer
)

// Database contains typed database and migration selections.
type Database struct {
	// Dialector is the configured GORM database driver.
	Dialector gorm.Dialector
	// MigrationDialect selects the Goose SQL dialect.
	MigrationDialect migrate.Dialect
	// MigrationDirectory selects the embedded migration directory.
	MigrationDirectory string
}

// Config is the parsed Identity application configuration. Raw DSNs and key
// encodings are intentionally not retained as strings.
type Config struct {
	// Database contains the typed database dependencies.
	Database Database
	// Token contains the validated access-token configuration.
	Token token.Config
	// HTTPAddress is the server listener address.
	HTTPAddress string
	// FamilyTTL is the absolute refresh-token family lifetime.
	FamilyTTL time.Duration
	// ShutdownTimeout bounds each component's graceful stop.
	ShutdownTimeout time.Duration
	// ReadHeaderTimeout bounds HTTP request header reads.
	ReadHeaderTimeout time.Duration
	// ReadTimeout bounds HTTP request reads.
	ReadTimeout time.Duration
	// WriteTimeout bounds HTTP response writes.
	WriteTimeout time.Duration
	// IdleTimeout bounds keep-alive idle connections.
	IdleTimeout time.Duration
	// AdminEmail is the explicit bootstrap administrator email.
	AdminEmail string
	// AdminPassword is the explicit bootstrap administrator password.
	AdminPassword string
}

// Load parses environment values for a command mode.
func Load(getenv func(string) string, mode Mode) (*Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	database, err := LoadDatabase(getenv)
	if err != nil {
		return nil, err
	}
	cfg := &Config{Database: database, FamilyTTL: 30 * 24 * time.Hour, ShutdownTimeout: 10 * time.Second, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	if mode == ModeMigrate {
		return cfg, nil
	}
	if mode == ModeBootstrap {
		cfg.AdminEmail, cfg.AdminPassword = getenv("TENON_BOOTSTRAP_ADMIN_EMAIL"), getenv("TENON_BOOTSTRAP_ADMIN_PASSWORD")
		if strings.TrimSpace(cfg.AdminEmail) == "" || cfg.AdminPassword == "" {
			return nil, errors.New("bootstrap administrator email and password are required")
		}
		if len(cfg.AdminPassword) < 12 || len(cfg.AdminPassword) > 128 {
			return nil, errors.New("bootstrap administrator password is invalid")
		}
		return cfg, nil
	}
	if mode != ModeServer {
		return nil, errors.New("invalid application configuration mode")
	}
	issuer, audience, kid := getenv("TENON_AUTH_ISSUER"), getenv("TENON_AUTH_AUDIENCE"), getenv("TENON_AUTH_ACTIVE_KID")
	privateRaw, err := decodeBase64(getenv("TENON_AUTH_PRIVATE_KEY_BASE64"), ed25519.PrivateKeySize)
	if err != nil {
		return nil, errors.New("TENON_AUTH_PRIVATE_KEY_BASE64 is invalid")
	}
	publicKeys, err := decodePublicKeys(getenv("TENON_AUTH_PUBLIC_KEYS_JSON"))
	if err != nil {
		return nil, errors.New("TENON_AUTH_PUBLIC_KEYS_JSON is invalid")
	}
	cfg.Token = token.Config{Issuer: issuer, Audiences: []string{audience}, ActiveKeyID: kid, PrivateKey: ed25519.PrivateKey(privateRaw), PublicKeys: publicKeys}
	cfg.Token.TTL = 15 * time.Minute
	cfg.Token.Leeway = 30 * time.Second
	if err := validateTokenConfig(&cfg.Token); err != nil {
		return nil, err
	}
	cfg.HTTPAddress = getenv("TENON_HTTP_ADDR")
	if cfg.HTTPAddress == "" {
		cfg.HTTPAddress = "127.0.0.1:8080"
	}
	if err := validateAddress(cfg.HTTPAddress); err != nil {
		return nil, errors.New("TENON_HTTP_ADDR is invalid")
	}
	for name, target := range map[string]*time.Duration{
		"TENON_AUTH_ACCESS_TTL":          &cfg.Token.TTL,
		"TENON_AUTH_LEEWAY":              &cfg.Token.Leeway,
		"TENON_AUTH_REFRESH_TTL":         &cfg.FamilyTTL,
		"TENON_HTTP_SHUTDOWN_TIMEOUT":    &cfg.ShutdownTimeout,
		"TENON_HTTP_READ_HEADER_TIMEOUT": &cfg.ReadHeaderTimeout,
		"TENON_HTTP_READ_TIMEOUT":        &cfg.ReadTimeout,
		"TENON_HTTP_WRITE_TIMEOUT":       &cfg.WriteTimeout,
		"TENON_HTTP_IDLE_TIMEOUT":        &cfg.IdleTimeout,
	} {
		if value := getenv(name); value != "" {
			parsed, parseErr := time.ParseDuration(value)
			if parseErr != nil || parsed <= 0 || (name == "TENON_AUTH_LEEWAY" && parsed > 5*time.Minute) {
				return nil, fmt.Errorf("%s is invalid", name)
			}
			*target = parsed
		}
	}
	if err := validateTokenConfig(&cfg.Token); err != nil {
		return nil, err
	}
	if cfg.FamilyTTL < time.Hour || cfg.FamilyTTL > 365*24*time.Hour {
		return nil, errors.New("TENON_AUTH_REFRESH_TTL is invalid")
	}
	return cfg, nil
}

// LoadDatabase parses only database settings, as used by migrate/bootstrap.
func LoadDatabase(getenv func(string) string) (Database, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	dsn := getenv("TENON_DATABASE_DSN")
	if dsn == "" {
		return Database{}, errors.New("TENON_DATABASE_DSN is required")
	}
	dialect := getenv("TENON_DATABASE_DIALECT")
	if dialect == "" {
		dialect = "mysql"
	}
	var database Database
	switch dialect {
	case "mysql":
		if _, err := sqldriver.ParseDSN(dsn); err != nil {
			return Database{}, errors.New("database configuration is invalid")
		}
		database.Dialector = mysqlDialector(dsn)
		database.MigrationDialect, database.MigrationDirectory = migrate.DialectMySQL, "mysql"
	case "postgres":
		if _, err := pgx.ParseConfig(dsn); err != nil {
			return Database{}, errors.New("database configuration is invalid")
		}
		database.Dialector = postgres.Open(dsn)
		database.MigrationDialect, database.MigrationDirectory = migrate.DialectPostgres, "postgres"
	case "sqlite":
		if strings.TrimSpace(dsn) == "" || strings.ContainsAny(dsn, "\x00\r\n") {
			return Database{}, errors.New("database configuration is invalid")
		}
		database.Dialector = sqlite.Open(sqliteDSNWithForeignKeys(dsn))
		database.MigrationDialect, database.MigrationDirectory = migrate.DialectSQLite, "sqlite"
	default:
		return Database{}, errors.New("TENON_DATABASE_DIALECT must be mysql, postgres or sqlite")
	}
	return database, nil
}

func sqliteDSNWithForeignKeys(dsn string) string {
	separator := "?"
	if strings.Contains(dsn, "?") {
		separator = "&"
		if strings.HasSuffix(dsn, "?") || strings.HasSuffix(dsn, "&") {
			separator = ""
		}
	}
	return dsn + separator + "_pragma=foreign_keys(1)"
}

func mysqlDialector(dsn string) gorm.Dialector {
	return gormmysql.New(gormmysql.Config{DSN: dsn, SkipInitializeWithVersion: true})
}

func decodeBase64(value string, size int) ([]byte, error) {
	if value == "" {
		return nil, errors.New("missing value")
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(value)
	if err != nil || len(decoded) != size {
		return nil, errors.New("invalid value")
	}
	return decoded, nil
}

func decodePublicKeys(value string) (map[string]ed25519.PublicKey, error) {
	if value == "" {
		return nil, errors.New("missing keys")
	}
	decoder := json.NewDecoder(strings.NewReader(value))
	decoder.DisallowUnknownFields()
	var encoded map[string]string
	if err := decoder.Decode(&encoded); err != nil || len(encoded) == 0 {
		return nil, errors.New("invalid keys")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, errors.New("trailing keys")
	}
	result := make(map[string]ed25519.PublicKey, len(encoded))
	for kid, raw := range encoded {
		decoded, err := decodeBase64(raw, ed25519.PublicKeySize)
		if err != nil {
			return nil, errors.New("invalid key")
		}
		result[kid] = ed25519.PublicKey(decoded)
	}
	return result, nil
}

func validateTokenConfig(config *token.Config) error {
	if config.Issuer == "" || len(config.Audiences) != 1 || config.Audiences[0] == "" || config.ActiveKeyID == "" {
		return errors.New("authentication issuer, audience and active key are required")
	}
	if _, ok := config.PublicKeys[config.ActiveKeyID]; !ok {
		return errors.New("authentication active key is not trusted")
	}
	if err := tokenConfigValidate(config); err != nil {
		return errors.New("authentication configuration is invalid")
	}
	return nil
}

// Use token.New's validation without constructing a long-lived manager.
func tokenConfigValidate(config *token.Config) error {
	_, err := token.New(*config)
	return err
}

func validateAddress(address string) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil || strings.ContainsAny(host, "\r\n") || port == "" {
		return errors.New("invalid address")
	}
	parsed, err := strconv.Atoi(port)
	if err != nil || parsed < 0 || parsed > 65535 {
		return errors.New("invalid address")
	}
	return nil
}
