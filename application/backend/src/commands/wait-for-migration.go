package commands

import (
	"context"
	"database/sql"
	"log/slog"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"

	"whatsapp-mcp/src/configuration"
)

// The time between two reads of the version
const pollInterval = time.Second

// Waits until the database is at the last migration of this image, for the init containers of the pods
func WaitForMigration() error {
	// The wait has no time limit
	startContext := context.Background()

	// A missing setting stops the process before it waits
	settings, failure := configuration.Read()

	if failure != nil {
		return failure
	}

	// The last migration of the image
	migrations, failure := goose.CollectMigrations(settings.MigrationsDirectory, 0, goose.MaxVersion)

	if failure != nil {
		return failure
	}

	// The migration with the highest version
	lastMigration, failure := migrations.Last()

	if failure != nil {
		return failure
	}

	// The connection closes with the process, which ends after the wait
	connection, failure := sql.Open(databaseDriver, settings.DatabaseURL)

	if failure != nil {
		return failure
	}

	// The table where goose keeps the versions. This store only reads it, so it never makes the table before the migration does
	versions, failure := database.NewStore(goose.DialectPostgres, goose.DefaultTablename)

	if failure != nil {
		return failure
	}

	// Read the version again until the migration ran
	for {
		version, failure := versions.GetLatestVersion(startContext, connection)

		// A newer version is a database that a later release migrated
		if failure == nil && version >= lastMigration.Version {
			return nil
		}

		// The table is missing until the first migration, so a failure also waits
		slog.Info("Waiting for the migration", "version", version, "target", lastMigration.Version, "failure", failure)
		time.Sleep(pollInterval)
	}
}
