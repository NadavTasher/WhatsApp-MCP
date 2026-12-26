package store

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"whatsapp-mcp/src/database"
)

// Makes the device row of the owner, on the first visit of the page
func (store *Store) EnsureDevice(requestContext context.Context, ownerEmail string) error {
	return store.queries.EnsureDevice(requestContext, ownerEmail)
}

// The linked device of the owner
func (store *Store) Device(requestContext context.Context, ownerEmail string) (database.Device, error) {
	return store.queries.GetDevice(requestContext, ownerEmail)
}

// Allows or refuses the messages of the assistant of the owner
func (store *Store) SetWriteAllowed(requestContext context.Context, ownerEmail string, writeAllowed bool) error {
	return store.queries.SetWriteAllowed(requestContext, database.SetWriteAllowedParams{
		OwnerEmail:   ownerEmail,
		WriteAllowed: writeAllowed,
	})
}

// The devices of all people, for the status of the host and the start of the worker
func (store *Store) Devices(requestContext context.Context) ([]database.Device, error) {
	return store.queries.ListDevices(requestContext)
}

// The phone number of the linked account, empty before the pairing. The phone number is the user part of the JID.
func Phone(device database.Device) string {
	// No account is linked
	if !device.Jid.Valid {
		return ""
	}

	// The JID is <phone number>@s.whatsapp.net
	return "+" + strings.SplitN(device.Jid.String, "@", 2)[0]
}

// A new pairing code, which the page shows until the phone scans it
func (store *Store) ShowQRCode(requestContext context.Context, ownerEmail string, qrCode string) error {
	return store.queries.SetQRCode(requestContext, database.SetQRCodeParams{
		OwnerEmail: ownerEmail,
		QrCode:     pgtype.Text{String: qrCode, Valid: true},
	})
}

// The phone scanned the code, or the client connected, with the phone number JID of the account and the JID of the linked device
func (store *Store) LinkDevice(requestContext context.Context, ownerEmail string, jid string, deviceJID string) error {
	return store.queries.LinkDevice(requestContext, database.LinkDeviceParams{
		OwnerEmail: ownerEmail,
		Jid:        pgtype.Text{String: jid, Valid: true},
		DeviceJid:  pgtype.Text{String: deviceJID, Valid: true},
	})
}

// True when another owner has the account, which only one owner can link
func (store *Store) LinkedToAnotherOwner(requestContext context.Context, ownerEmail string, jid string) (bool, error) {
	return store.queries.LinkedToAnotherOwner(requestContext, database.LinkedToAnotherOwnerParams{
		OwnerEmail: ownerEmail,
		Jid:        pgtype.Text{String: jid, Valid: true},
	})
}

// Keeps if the last scan was of an account that another owner has, for the page
func (store *Store) SetAccountTaken(requestContext context.Context, ownerEmail string, accountTaken bool) error {
	return store.queries.SetAccountTaken(requestContext, database.SetAccountTakenParams{
		OwnerEmail:   ownerEmail,
		AccountTaken: accountTaken,
	})
}

// The pairing ended with no scan, so the page shows no code that no longer works
func (store *Store) ClearQRCode(requestContext context.Context, ownerEmail string) error {
	return store.queries.ClearQRCode(requestContext, ownerEmail)
}

// The connection to WhatsApp opened or closed
func (store *Store) SetConnected(requestContext context.Context, ownerEmail string, connected bool) error {
	return store.queries.SetConnected(requestContext, database.SetConnectedParams{
		OwnerEmail: ownerEmail,
		Connected:  connected,
	})
}

// WhatsApp sent an event, so the page shows this moment as the last sync
func (store *Store) SetSynced(requestContext context.Context, ownerEmail string) error {
	return store.queries.SetSynced(requestContext, ownerEmail)
}

// A worker opened the client of the owner, so the changes of the phone go to its task queue
func (store *Store) ClaimDevice(requestContext context.Context, ownerEmail string, workerQueue string) error {
	return store.queries.ClaimDevice(requestContext, database.ClaimDeviceParams{
		OwnerEmail:  ownerEmail,
		WorkerQueue: pgtype.Text{String: workerQueue, Valid: true},
	})
}

// A worker closed the client of the owner. Another worker that opened it since then keeps it.
func (store *Store) ReleaseDevice(requestContext context.Context, ownerEmail string, workerQueue string) error {
	return store.queries.ReleaseDevice(requestContext, database.ReleaseDeviceParams{
		OwnerEmail:  ownerEmail,
		WorkerQueue: pgtype.Text{String: workerQueue, Valid: true},
	})
}
