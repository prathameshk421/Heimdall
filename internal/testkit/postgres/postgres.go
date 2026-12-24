// Package postgres starts a real, throwaway PostgreSQL in Docker for component tests (L2).
// It is test code only (D121). It fails the test when Docker is not available: a skipped
// database test would let a missing check pass.
//
// When HEIMDALL_TEST_PG_DSN is set (for example, pointing to a shared Postgres 16 service
// container in CI), Start creates a fresh isolated database per call on that server instead
// of booting a new Docker container per test, keeping full per-test isolation at a fraction
// of the wall-clock time.
package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

// image is the server version the product targets; component tests run against exactly this.
const image = "postgres:16-alpine"

// Start returns a connection string to a fresh, isolated PostgreSQL 16 database and cleans it up when t ends.
func Start(t testing.TB) string {
	t.Helper()
	if baseDSN := os.Getenv("HEIMDALL_TEST_PG_DSN"); baseDSN != "" {
		return startIsolatedDB(t, baseDSN)
	}
	ctx := context.Background()
	ctr, err := tcpostgres.Run(ctx, image,
		tcpostgres.WithDatabase("heimdall"),
		tcpostgres.WithUsername("heimdall"),
		tcpostgres.WithPassword("heimdall"),
		tcpostgres.BasicWaitStrategies(),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(90*time.Second)),
		testcontainers.WithCmdArgs("-c", "fsync=off", "-c", "synchronous_commit=off", "-c", "full_page_writes=off", "-c", "max_connections=200"),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err, "start PostgreSQL in Docker (a component test never skips for a missing Docker)")
	dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	return dsn
}

func startIsolatedDB(t testing.TB, baseDSN string) string {
	t.Helper()
	ctx := context.Background()
	var suffix [6]byte
	_, err := rand.Read(suffix[:])
	require.NoError(t, err)
	dbName := "heimdall_t_" + hex.EncodeToString(suffix[:])

	admin, err := pgx.Connect(ctx, baseDSN)
	require.NoError(t, err, "connect to HEIMDALL_TEST_PG_DSN")
	_, err = admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{dbName}.Sanitize())
	require.NoError(t, err)
	require.NoError(t, admin.Close(ctx))

	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		conn, cerr := pgx.Connect(cleanCtx, baseDSN)
		if cerr != nil {
			return
		}
		_, _ = conn.Exec(cleanCtx, "DROP DATABASE IF EXISTS "+pgx.Identifier{dbName}.Sanitize()+" WITH (FORCE)")
		_ = conn.Close(cleanCtx)
	})

	u, err := url.Parse(baseDSN)
	require.NoError(t, err)
	u.Path = "/" + dbName
	return u.String()
}
