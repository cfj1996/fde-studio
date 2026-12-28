package main

import (
	"bufio"
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultOpsDSN          = "postgresql://fde:fde_dev_password@127.0.0.1:5433/fde_ops?sslmode=disable"
	defaultHubDSN          = "postgresql://fde:fde_dev_password@127.0.0.1:5433/fde_hub?sslmode=disable"
	defaultMasterKeyHex    = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	defaultVendorAdminUser = "admin"
	defaultVendorAdminMail = "admin@fde-platform.local"
	defaultVendorAdminPass = "Admin123456!"
	defaultDevUserPass     = "FdeDev123456!"
	defaultTenantGWKey     = "tgw_dev_fde_studio_local_key_0001"
)

type seedConfig struct {
	OpsDSN           string
	HubDSN           string
	MasterKeyHex     string
	VendorAdminUser  string
	VendorAdminEmail string
	VendorAdminPass  string
	DevUserPass      string
	TenantGatewayKey string
	GeminiAPIKey     string
	DeepSeekAPIKey   string
	HubSchemaPath    string
	Force            bool
	UpdateKeys       bool
}

// loadDotEnv reads KEY=VALUE pairs from path without overriding already-set env vars.
func loadDotEnv(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	loaded := make(map[string]string)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		loaded[key] = val
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, val)
		}
	}
	return loaded, scanner.Err()
}

func findRepoRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	for range 6 {
		if _, err := os.Stat(filepath.Join(dir, "docker-compose.yml")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "."
}

func loadSeedConfig(envFile string, force, updateKeys bool) seedConfig {
	root := findRepoRoot()
	if envFile == "" {
		envFile = filepath.Join(root, ".env")
	}
	if _, err := os.Stat(envFile); err == nil {
		if _, err := loadDotEnv(envFile); err != nil {
			fmt.Fprintf(os.Stderr, "seed-dev: warning reading %s: %v\n", envFile, err)
		}
	}

	return seedConfig{
		OpsDSN:           envOr("PLATFORM_OPS_DATABASE_URL", defaultOpsDSN),
		HubDSN:           envOr("HUB_DATABASE_URL", defaultHubDSN),
		MasterKeyHex:     envOr("PLATFORM_MASTER_KEY_HEX", defaultMasterKeyHex),
		VendorAdminUser:  envOr("VENDOR_ADMIN_USER", defaultVendorAdminUser),
		VendorAdminEmail: envOr("VENDOR_ADMIN_EMAIL", defaultVendorAdminMail),
		VendorAdminPass:  envOr("VENDOR_ADMIN_PASSWORD", defaultVendorAdminPass),
		DevUserPass:      envOr("DEV_USER_PASSWORD", defaultDevUserPass),
		TenantGatewayKey: envOr("DEV_TENANT_GATEWAY_KEY", defaultTenantGWKey),
		GeminiAPIKey:     strings.TrimSpace(os.Getenv("DEV_GEMINI_API_KEY")),
		DeepSeekAPIKey:   strings.TrimSpace(os.Getenv("DEV_DEEPSEEK_API_KEY")),
		HubSchemaPath:    filepath.Join(root, "hub", "internal", "storage", "postgres_schema.sql"),
		Force:            force,
		UpdateKeys:       updateKeys,
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

var validDBName = regexp.MustCompile(`^[a-zA-Z0-9_]+$`)

// ensureDatabaseExists connects to the maintenance "postgres" database derived from dsn
// and creates the target database if it does not already exist.
func ensureDatabaseExists(ctx context.Context, dsn string) (string, bool, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return "", false, fmt.Errorf("parse dsn: %w", err)
	}
	dbName := strings.TrimPrefix(u.Path, "/")
	if !validDBName.MatchString(dbName) {
		return "", false, fmt.Errorf("invalid database name %q", dbName)
	}
	adminURL := *u
	adminURL.Path = "/postgres"

	pool, err := pgxpool.New(ctx, adminURL.String())
	if err != nil {
		return dbName, false, fmt.Errorf("connect maintenance db: %w", err)
	}
	defer pool.Close()

	var exists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_database WHERE datname = $1)`, dbName).Scan(&exists); err != nil {
		return dbName, false, fmt.Errorf("check db %s: %w", dbName, err)
	}
	if exists {
		return dbName, false, nil
	}
	if _, err := pool.Exec(ctx, `CREATE DATABASE "`+dbName+`"`); err != nil {
		return dbName, false, fmt.Errorf("create db %s: %w", dbName, err)
	}
	return dbName, true, nil
}
