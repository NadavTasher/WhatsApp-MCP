package whatsapp

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"

	"whatsapp-mcp/src/store"
)

// The answer of a connection whose pairing ended with no scan. The connection ends, and the next visit of the page starts a new one.
var ErrorPairingEnded = errors.New("the pairing ended with no scan")

// The answer of a connection that another client of the same device replaced, so that the next attempt connects again
var ErrorStreamReplaced = errors.New("another client of the same device replaced the connection")

// One open WhatsApp client of one owner
type Connection struct {
	// The email of the owner, from the sign-in proxy
	ownerEmail string

	// The context of the client and its event handlers. It ends only when the connection closes, so that a handler that runs at the end of the activity finishes its write.
	connectionContext context.Context

	// Ends the context of the connection
	cancel context.CancelFunc

	// The session store of whatsmeow, where the old sessions of the account are removed
	container *sqlstore.Container

	// True after the first full sync of the lists of this connection worked
	listsSynced atomic.Bool

	// True while a full sync of the lists runs
	syncingLists atomic.Bool

	// The lists that full syncs sent, so that a sync that sent none forgets nothing
	fullSyncLists atomic.Int64

	// Held while a list is made, so that two lists never take the same label identifier
	ListCreation sync.Mutex

	// The WhatsApp client
	client *whatsmeow.Client

	// The tables of WhatsApp MCP
	store *store.Store

	// Held while an event writes rows, so that a stop waits for the write that runs
	writing sync.Mutex

	// True after a logout, when a late event of the history must write nothing
	writesStopped bool

	// Closed when the connection ends: a logout, or a pairing with no scan
	done chan struct{}

	// Closes done once
	endOnce sync.Once

	// Why the connection ended, nil for a logout
	failure error
}

// Closed when the connection ends
func (connection *Connection) Done() <-chan struct{} {
	return connection.done
}

// Why the connection ended, nil for a logout
func (connection *Connection) Failure() error {
	return connection.failure
}

// The phone number JID of the account, the JID of the self-chat
func (connection *Connection) SelfJID() (types.JID, error) {
	// A device that is not paired has no account
	if connection.client.Store.ID == nil {
		return types.JID{}, ErrorNotConnected
	}

	// The JID of the account has no device number
	return connection.client.Store.ID.ToNonAD(), nil
}

// Sends a text message, and gives its WhatsApp identifier
func (connection *Connection) Send(requestContext context.Context, chatJID string, text string) (string, error) {
	// A chat JID that is not valid never reaches WhatsApp
	jid, failure := types.ParseJID(chatJID)

	if failure != nil {
		return "", failure
	}

	// WhatsApp answers when its server has the message
	response, failure := connection.client.SendMessage(requestContext, jid, &waE2E.Message{
		Conversation: new(text),
	})

	if failure != nil {
		return "", failure
	}

	return response.ID, nil
}

// Disconnects the client, then ends the context of its event handlers
func (connection *Connection) close() {
	// The client stops before the context of its handlers ends
	connection.client.Disconnect()
	connection.cancel()
}

// Ends the connection once, with the reason
func (connection *Connection) end(failure error) {
	// More than one event can end the connection, and only the first reason counts
	connection.endOnce.Do(func() {
		connection.failure = failure
		close(connection.done)
	})
}

// Shows each new pairing code, and ends the connection when the pairing ends with no scan
func (connection *Connection) WatchQRCodes(qrChannel <-chan whatsmeow.QRChannelItem) {
	// whatsmeow closes the channel after the pairing
	for item := range qrChannel {
		// A new code, about every 20 seconds
		if item.Event == "code" {
			connection.logFailure("show the QR code", connection.store.ShowQRCode(connection.connectionContext, connection.ownerEmail, item.Code))
			continue
		}

		// The phone scanned the code, and the PairSuccess event links the device
		if item == whatsmeow.QRChannelSuccess {
			continue
		}

		// The codes ran out, or the pairing failed: the page shows no dead code, and the next visit starts a new pairing
		slog.Warn("Pairing ended", "owner", connection.ownerEmail, "event", item.Event, "error", item.Error)
		connection.logFailure("clear the QR code", connection.store.ClearQRCode(connection.connectionContext, connection.ownerEmail))
		connection.end(ErrorPairingEnded)
	}
}

// False for an account that another owner has, which ends the pairing
func (connection *Connection) MayPair(deviceJID types.JID, _ string, _ string) bool {
	// One person for each phone number
	taken, failure := connection.store.LinkedToAnotherOwner(connection.connectionContext, connection.ownerEmail, deviceJID.ToNonAD().String())

	// With no answer of the database, the account can have another owner
	if failure != nil {
		connection.logFailure("read the owner of the account", failure)
		return false
	}

	// The page tells the person why the pairing ended
	connection.logFailure("save the answer to the scan", connection.store.SetAccountTaken(connection.connectionContext, connection.ownerEmail, taken))

	// whatsmeow refuses the scan for false
	return !taken
}

// Removes the other sessions of the account in the session store, which older pairings left, so that a restart never resumes one of them
func (connection *Connection) RemoveOldSessions() error {
	// Each session of the account, also the one of this connection
	sessions, failure := sessionsOfAccount(connection.connectionContext, connection.container, *connection.client.Store.ID)

	if failure != nil {
		return failure
	}

	// Only the session of this connection stays
	for _, session := range sessions {
		// The session of this connection
		if *session.ID == *connection.client.Store.ID {
			continue
		}

		// A session of an older pairing
		failure = session.Delete(connection.connectionContext)

		if failure != nil {
			return failure
		}
	}

	return nil
}

// Runs a write of an event, unless the owner logged out
func (connection *Connection) write(step string, run func() error) {
	// A logout waits for this write, so that no row comes after its delete
	connection.writing.Lock()
	defer connection.writing.Unlock()

	// The rows of the owner are gone, and stay gone
	if connection.writesStopped {
		return
	}

	// The connection goes on after a failed write
	connection.logFailure(step, run())
}

// Waits for the write that runs, and refuses every later one
func (connection *Connection) stopWrites() {
	// The lock is free only when no write runs
	connection.writing.Lock()
	defer connection.writing.Unlock()

	// Each later write sees this first
	connection.writesStopped = true
}

// Logs a failure of an event handler, which has no caller to return it to
func (connection *Connection) logFailure(step string, failure error) {
	// A step that worked logs nothing
	if failure == nil {
		return
	}

	// The step tells which write failed
	slog.Error("Event handler failed", "owner", connection.ownerEmail, "step", step, "error", failure)
}
