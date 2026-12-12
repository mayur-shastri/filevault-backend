// Package testutil holds helpers shared by DB-backed tests. Tests that need
// Postgres read their server from TEST_DATABASE_URL (a DSN to any existing
// database, e.g. the maintenance DB) and get a freshly created, fully
// migrated database per call. They skip when the variable is unset; CI
// provides it via a postgres service container.
package testutil

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"testing"

	"github.com/bhavyajaix/BalkanID-filevault/internal/database"
	"github.com/bhavyajaix/BalkanID-filevault/internal/middleware"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

var dbNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// TestDB recreates dbname from scratch and migrates the full schema,
// including the closure-table triggers.
func TestDB(t *testing.T, dbname string) *gorm.DB {
	t.Helper()
	if !dbNamePattern.MatchString(dbname) {
		t.Fatalf("invalid test db name %q", dbname)
	}
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping DB-backed test")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("connect scratch postgres: %v", err)
	}
	for _, stmt := range []string{
		fmt.Sprintf("DROP DATABASE IF EXISTS %s", dbname),
		fmt.Sprintf("CREATE DATABASE %s", dbname),
	} {
		if err := admin.Exec(stmt).Error; err != nil {
			t.Fatalf("reset test db: %v", err)
		}
	}
	if sqlDB, err := admin.DB(); err == nil {
		_ = sqlDB.Close()
	}

	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	u.Path = "/" + dbname
	db, err := gorm.Open(postgres.Open(u.String()), &gorm.Config{})
	if err != nil {
		t.Fatalf("connect test db: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	database.Migrate(db)
	return db
}

// UserCtx returns a context carrying userID as the auth middleware would.
func UserCtx(userID uint) context.Context {
	return context.WithValue(context.Background(), middleware.UserContextKey, userID)
}
