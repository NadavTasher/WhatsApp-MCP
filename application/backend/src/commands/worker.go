package commands

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"

	"whatsapp-mcp/src/activities"
	"whatsapp-mcp/src/configuration"
	"whatsapp-mcp/src/store"
	"whatsapp-mcp/src/whatsapp"
)

// How long a stop waits for the running activities, shorter than the 30 seconds that Kubernetes gives a pod
const workerStopTimeout = 20 * time.Second

// Runs the WhatsApp clients of all owners and the activities
func Work() error {
	// The context of the start, which has no request
	startContext := context.Background()

	// A missing setting stops the process before it starts
	settings, failure := configuration.Read()

	if failure != nil {
		return failure
	}

	// The name of the container, which no other worker has
	hostName, failure := os.Hostname()

	if failure != nil {
		return failure
	}

	// The connections to Postgres, which all activities share
	pool, failure := pgxpool.New(startContext, settings.DatabaseURL)

	if failure != nil {
		return failure
	}

	defer pool.Close()

	// The session store of whatsmeow, with its own tables in the same database, which the migration made. After an update of whatsmeow alone, a worker can start before the migration and update them here.
	container, failure := sqlstore.New(startContext, databaseDriver, settings.DatabaseURL, nil)

	if failure != nil {
		return failure
	}

	// The Temporal client, which gives the worker its tasks
	temporalClient, failure := client.Dial(client.Options{
		HostPort: settings.TemporalAddress,
		Logger:   slog.Default(),
	})

	if failure != nil {
		return failure
	}

	defer temporalClient.Close()

	// The worker runs the activities, with the WhatsApp clients of this process
	sessionStore := store.New(pool)
	workerQueue := settings.TaskQueue + "-" + hostName
	workerActivities := &activities.Activities{
		Store:   sessionStore,
		Clients: whatsapp.NewClients(container, sessionStore, workerQueue),
		Version: settings.Version,
	}

	// The queue of all workers, where Temporal gives each connection to one of them
	sharedWorker := worker.New(temporalClient, settings.TaskQueue, worker.Options{
		WorkerStopTimeout: workerStopTimeout,
	})
	sharedWorker.RegisterActivity(workerActivities)

	// The queue of this worker, for the changes of the phones that it has
	phoneWorker := worker.New(temporalClient, workerQueue, worker.Options{
		WorkerStopTimeout: workerStopTimeout,
	})
	phoneWorker.RegisterActivity(workerActivities)
	failure = phoneWorker.Start()

	if failure != nil {
		return failure
	}

	defer phoneWorker.Stop()

	// A linked phone whose activity is lost connects again, with no visit to the page
	devices, failure := sessionStore.Devices(startContext)

	if failure != nil {
		return failure
	}

	// Starts the connections on the queue of all workers
	activitiesClient := activities.Client{
		Temporal:  temporalClient,
		Store:     sessionStore,
		TaskQueue: settings.TaskQueue,
	}

	// Each person has a connection of their own
	for _, device := range devices {
		// A person with no linked phone pairs on the page
		if !device.Jid.Valid {
			continue
		}

		// The activity of the person, which stays when it runs already
		failure = activitiesClient.Connect(startContext, device.OwnerEmail)

		if failure != nil {
			return failure
		}
	}

	// The worker runs until a signal stops the process
	return sharedWorker.Run(worker.InterruptCh())
}
