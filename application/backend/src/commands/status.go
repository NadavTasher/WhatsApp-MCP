package commands

import (
	"context"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/jackc/pgx/v5/pgxpool"

	"whatsapp-mcp/src/configuration"
	"whatsapp-mcp/src/database"
	"whatsapp-mcp/src/store"
)

// The space between two columns of the table
const columnPadding = 2

// Prints the phone number and the WhatsApp state of each person, for the whatsapp-mcp command on the host
func PrintStatus() error {
	// The command has no request, so its context has no end
	startContext := context.Background()

	// A missing setting stops the process before it reads
	settings, failure := configuration.Read()

	if failure != nil {
		return failure
	}

	// The connections to Postgres
	pool, failure := pgxpool.New(startContext, settings.DatabaseURL)

	if failure != nil {
		return failure
	}

	defer pool.Close()

	// One device for each person who visited the page
	devices, failure := store.New(pool).Devices(startContext)

	if failure != nil {
		return failure
	}

	// The writer aligns the columns of the table
	table := tabwriter.NewWriter(os.Stdout, 0, 0, columnPadding, ' ', 0)
	_, failure = fmt.Fprintln(table, "PERSON\tPHONE\tSTATE")

	if failure != nil {
		return failure
	}

	// One row for each person
	for _, device := range devices {
		_, failure = fmt.Fprintf(table, "%s\t%s\t%s\n", device.OwnerEmail, store.Phone(device), deviceState(device))

		if failure != nil {
			return failure
		}
	}

	// The writer prints only now, when it knows the width of each column
	return table.Flush()
}

// The state of the WhatsApp connection of one person
func deviceState(device database.Device) string {
	// The WhatsApp client is open
	if device.Connected {
		return "connected"
	}

	// The page shows a code that no phone scanned yet
	if device.QrCode.Valid {
		return "pairing, the QR code waits for a scan"
	}

	// The phone is linked, but the client is closed, for example after a crash of the worker
	if device.Jid.Valid {
		return "linked, not connected"
	}

	// No pairing started, or the person logged out
	return "not linked"
}
