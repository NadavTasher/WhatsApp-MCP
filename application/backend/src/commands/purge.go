package commands

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.temporal.io/sdk/client"

	"whatsapp-mcp/src/activities"
	"whatsapp-mcp/src/configuration"
	"whatsapp-mcp/src/store"
)

// Logs one person out of WhatsApp and deletes their rows, for the whatsapp-mcp command on the host.
func Purge(ownerEmail string) error {
	// The command has no request, so its context has no end
	startContext := context.Background()

	// A missing setting stops the process before it starts
	settings, failure := configuration.Read()

	if failure != nil {
		return failure
	}

	// The connections to Postgres, which knows the worker of the person
	pool, failure := pgxpool.New(startContext, settings.DatabaseURL)

	if failure != nil {
		return failure
	}

	defer pool.Close()

	// The Temporal client, which starts the purge
	temporalClient, failure := client.Dial(client.Options{
		HostPort: settings.TemporalAddress,
		Logger:   slog.Default(),
	})

	if failure != nil {
		return failure
	}

	defer temporalClient.Close()

	// The worker holds the WhatsApp client of the person, so the purge runs there
	activitiesClient := activities.Client{
		Temporal:  temporalClient,
		Store:     store.New(pool),
		TaskQueue: settings.TaskQueue,
	}
	run, failure := activitiesClient.Purge(startContext, ownerEmail)

	if failure != nil {
		return failure
	}

	// The command ends with the purge, so that the person at the host sees its result
	failure = run.Get(startContext, nil)

	if failure != nil {
		return failure
	}

	// The rows are gone and the phone is unlinked
	slog.Info("Purged", "owner", ownerEmail)

	return nil
}
