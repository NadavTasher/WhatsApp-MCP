package configuration

import (
	"errors"
	"os"
)

// The settings of the processes, read once at start. Each process of the image reads all of them.
type Configuration struct {
	// The Postgres of WhatsApp MCP, as a postgres:// URL, also for the session store of whatsmeow
	DatabaseURL string

	// The address of the Temporal server, host:port
	TemporalAddress string

	// The task queue of the activities, which the worker reads
	TaskQueue string

	// The public address of WhatsApp MCP, https://<host> with no slash at the end, the issuer of the OAuth tokens
	PublicURL string

	// The build of the page, which the server serves at /
	StaticDirectory string

	// The goose migrations, which the migrate process runs
	MigrationsDirectory string

	// The version of the image, which the test message shows
	Version string
}

// Reads the settings, and fails for a missing one
func Read() (Configuration, error) {
	// The value of each setting, by its name
	values := map[string]string{}

	// The same settings for each process, so that a missing one shows at the first start
	for _, name := range []string{"DATABASE_URL", "TEMPORAL_ADDRESS", "TASK_QUEUE", "PUBLIC_URL", "STATIC_DIRECTORY", "MIGRATIONS_DIRECTORY", "VERSION"} {
		value, found := os.LookupEnv(name)

		// Each setting is required
		if !found {
			// Every setting has a value
			return Configuration{}, errors.New(name + " is not set")
		}

		values[name] = value
	}

	return Configuration{
		DatabaseURL:         values["DATABASE_URL"],
		TemporalAddress:     values["TEMPORAL_ADDRESS"],
		TaskQueue:           values["TASK_QUEUE"],
		PublicURL:           values["PUBLIC_URL"],
		StaticDirectory:     values["STATIC_DIRECTORY"],
		MigrationsDirectory: values["MIGRATIONS_DIRECTORY"],
		Version:             values["VERSION"],
	}, nil
}
