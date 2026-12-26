package commands

import (
	"context"
	"database/sql"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"go.mau.fi/whatsmeow/store/sqlstore"

	"whatsapp-mcp/src/configuration"
)

// The database/sql driver of pgx, which goose and the session store of whatsmeow open
const databaseDriver = "pgx"

// Updates the session tables of whatsmeow, and runs the goose migrations that the database does not have
func Migrate() error {
	// The command has no request, so its context has no end
	startContext := context.Background()

	// A missing setting stops the migration before it starts
	settings, failure := configuration.Read()

	if failure != nil {
		return failure
	}

	// The connection closes with the process, which ends after the migrations
	database, failure := sql.Open(databaseDriver, settings.DatabaseURL)

	if failure != nil {
		return failure
	}

	// goose writes its own table in the SQL of Postgres
	failure = goose.SetDialect("postgres")

	if failure != nil {
		return failure
	}

	// The session tables of whatsmeow, which it makes or updates itself. They come first, because the wait of the pods looks only at the goose migrations.
	failure = sqlstore.NewWithDB(database, databaseDriver, nil).Upgrade(startContext)

	if failure != nil {
		return failure
	}

	// Each migration that did not run yet, in order
	return goose.UpContext(startContext, database, settings.MigrationsDirectory)
}
