package commands

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.temporal.io/sdk/client"

	"whatsapp-mcp/src/configuration"
	"whatsapp-mcp/src/server"
	"whatsapp-mcp/src/store"
)

// The address of the page, the OAuth sign-in and the MCP server
const listenAddress = ":8080"

// How long a client may take to send the headers of a request
const readHeaderTimeout = 10 * time.Second

// Serves the page, the OAuth sign-in of the assistants and the MCP server
func Serve() error {
	// The context of the start, which has no request
	startContext := context.Background()

	// A missing setting stops the process before it serves
	settings, failure := configuration.Read()

	if failure != nil {
		return failure
	}

	// The connections to Postgres, which all requests share
	pool, failure := pgxpool.New(startContext, settings.DatabaseURL)

	if failure != nil {
		return failure
	}

	defer pool.Close()

	// The tables of WhatsApp MCP
	sessionStore := store.New(pool)

	// The key of the OAuth tokens, which the first start makes
	signingKey, failure := sessionStore.SigningKey(startContext)

	if failure != nil {
		return failure
	}

	// The Temporal client, which starts the connections and the sends
	temporalClient, failure := client.Dial(client.Options{
		HostPort: settings.TemporalAddress,
		Logger:   slog.Default(),
	})

	if failure != nil {
		return failure
	}

	defer temporalClient.Close()

	// The server answers requests until the process stops
	httpServer := &http.Server{
		Addr:              listenAddress,
		Handler:           server.New(settings, signingKey, sessionStore, temporalClient).Handler(),
		ReadHeaderTimeout: readHeaderTimeout,
	}
	slog.Info("Serving", "address", listenAddress)
	return httpServer.ListenAndServe()
}
