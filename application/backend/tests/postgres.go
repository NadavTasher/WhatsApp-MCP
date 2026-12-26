package tests

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"whatsapp-mcp/src/store"
)

// The migrations, from the directory of a package under src/, where go test runs its tests
const migrationsDirectory = "../../migrations"

// The address of a new database with all tables, which goes after the test. TEST_DATABASE_URL is a server where the user can make databases.
func DatabaseURL(test *testing.T) string {
	test.Helper()
	address, failure := url.Parse(os.Getenv("TEST_DATABASE_URL"))
	require.NoError(test, failure)
	require.NotEmpty(test, address.Host, "TEST_DATABASE_URL is not set, run make check-go-test")
	server, failure := sql.Open("pgx", address.String())
	require.NoError(test, failure)

	// One database for each test, so that tests never see the rows of each other
	name := "test-" + uuid.NewString()
	_, failure = server.Exec(`CREATE DATABASE "` + name + `"`)
	require.NoError(test, failure)
	test.Cleanup(func() {
		_, failure := server.Exec(`DROP DATABASE "` + name + `" WITH (FORCE)`)
		require.NoError(test, failure)
		require.NoError(test, server.Close())
	})

	address.Path = "/" + name
	connection, failure := sql.Open("pgx", address.String())
	require.NoError(test, failure)
	provider, failure := goose.NewProvider(goose.DialectPostgres, connection, os.DirFS(migrationsDirectory))
	require.NoError(test, failure)
	_, failure = provider.Up(context.Background())
	require.NoError(test, failure)
	require.NoError(test, connection.Close())

	return address.String()
}

// A store with a new database
func Store(test *testing.T) *store.Store {
	test.Helper()
	return StoreAt(test, DatabaseURL(test))
}

// A store with the database of the address, which a test shares with the session store of whatsmeow
func StoreAt(test *testing.T, databaseURL string) *store.Store {
	test.Helper()
	pool, failure := pgxpool.New(context.Background(), databaseURL)
	require.NoError(test, failure)
	test.Cleanup(pool.Close)

	return store.New(pool)
}
