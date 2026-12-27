package activities

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"

	"whatsapp-mcp/src/store"
	"whatsapp-mcp/src/whatsapp"
)

// How often the connection activity sends a heartbeat
const heartbeatInterval = 10 * time.Second

// The start of the test message of the page, before the version
const testMessage = "Test message from WhatsApp MCP "

// The answer to a send that the write access or the lists of the chat refuse
var ErrorSendNotAllowed = errors.New("sending to this chat is not allowed: the write access is off on the page of WhatsApp MCP, the chat is in the Read-deny list or the Write-deny list, or the Write-allow list has chats and the chat is not in it")

// The input of the activity that makes a list
type CreateListInput struct {
	// The owner of the phone
	OwnerEmail string `json:"owner_email"`

	// The name of the list of the rules
	ListName string `json:"list_name"`
}

// The input of the activity that adds a chat to a list
type AddChatToListInput struct {
	// The owner of the chat
	OwnerEmail string `json:"owner_email"`

	// The JID of the chat
	ChatJID string `json:"chat_jid"`

	// The name of the list of the rules
	ListName string `json:"list_name"`
}

// The jobs of the worker, on its WhatsApp clients
type Activities struct {
	// The tables of WhatsApp MCP
	Store *store.Store

	// The open WhatsApp clients of the worker
	Clients *whatsapp.Clients

	// The version of the image, which the test message shows
	Version string
}

// Keeps the client of the owner open, with a heartbeat, until the owner logs out or the activity ends
func (activities *Activities) Connect(requestContext context.Context, ownerEmail string) error {
	// The client opens here, and the events of WhatsApp come from now on
	connection, failure := activities.Clients.Open(requestContext, ownerEmail)

	// A purge deleted the device row of the owner, so no later attempt can open the client
	if errors.Is(failure, pgx.ErrNoRows) {
		return temporal.NewNonRetryableApplicationError(failure.Error(), "DevicePurged", nil)
	}

	if failure != nil {
		return failure
	}

	defer activities.Clients.Close(connection)

	// The heartbeat tells Temporal that the client is still open in this worker
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()

	// The activity waits for the first of the ends
	for {
		select {
		case <-requestContext.Done():
			return requestContext.Err()
		case <-activity.GetWorkerStopChannel(requestContext):
			// Temporal starts the next attempt after a short wait, also when the worker stopped many times before
			return temporal.NewApplicationErrorWithOptions("the worker stopped", "WorkerStopped", temporal.ApplicationErrorOptions{
				NextRetryDelay: connectionRetryInterval,
			})
		case <-connection.Done():
			return ConnectionEnd(connection.Failure())
		case <-ticker.C:
			activity.RecordHeartbeat(requestContext)
		}
	}
}

// The end of a connection as Temporal sees it: a pairing with no scan ends the activity, and the next visit of the page starts a new one
func ConnectionEnd(failure error) error {
	// A pairing that nobody finishes does not run again with no end
	if errors.Is(failure, whatsapp.ErrorPairingEnded) {
		return temporal.NewNonRetryableApplicationError(failure.Error(), "PairingEnded", nil)
	}

	// A logout ends the activity with no failure, and Temporal runs any other failure again
	return failure
}

// Makes the list on the phone, after a full sync of the lists, so that a list is never made two times and the store has only the lists of the phone
func (activities *Activities) CreateList(requestContext context.Context, input CreateListInput) error {
	// Only an open client can change the phone
	connection, failure := activities.Clients.Connection(input.OwnerEmail)

	if failure != nil {
		return failure
	}

	// Two lists at the same time would take the same label identifier
	connection.ListCreation.Lock()
	defer connection.ListCreation.Unlock()

	// The full sync stores each list of the phone through the events of the connection
	failure = connection.SyncLists(requestContext)

	if failure != nil {
		return failure
	}

	// The lists as the full sync left them
	missing, failure := activities.Store.MissingLists(requestContext, input.OwnerEmail)

	if failure != nil {
		return failure
	}

	// The phone has the list
	if !slices.Contains(missing, input.ListName) {
		return nil
	}

	// The number that WhatsApp knows the new list by
	labelIdentifier, failure := activities.Store.NextLabelIdentifier(requestContext, input.OwnerEmail)

	if failure != nil {
		return failure
	}

	// The phone shows the list, empty
	failure = connection.CreateList(requestContext, labelIdentifier, input.ListName)

	if failure != nil {
		return failure
	}

	// The store gets the new list only from the phone, so the page shows a list only when the phone has it
	return connection.SyncListChanges(requestContext)
}

// Puts the chat in the list on the phone, and in the store at once, so that the rule applies before the next sync
func (activities *Activities) AddChatToList(requestContext context.Context, input AddChatToListInput) error {
	// The number that WhatsApp knows the list by
	labelIdentifier, failure := activities.Store.ChatListIdentifier(requestContext, input.OwnerEmail, input.ListName)

	if failure != nil {
		return failure
	}

	// Only an open client can change the phone
	connection, failure := activities.Clients.Connection(input.OwnerEmail)

	if failure != nil {
		return failure
	}

	// The phone comes first, so that the store never has a rule that the phone does not have
	failure = connection.AddChatToList(requestContext, labelIdentifier, input.ChatJID)

	if failure != nil {
		return failure
	}

	// The rule applies to the next call of the assistant
	return activities.Store.SaveChatListMember(requestContext, input.OwnerEmail, labelIdentifier, input.ChatJID, true)
}

// Logs the owner out of WhatsApp, then deletes the rows, so that the connection never writes a row after the delete
func (activities *Activities) Purge(requestContext context.Context, ownerEmail string) error {
	// The logout also stops the writes of the connection
	failure := activities.Clients.LogOut(requestContext, ownerEmail)

	if failure != nil {
		return failure
	}

	// Nothing of the owner stays
	return activities.Store.Purge(requestContext, ownerEmail)
}

// Sends the message
func (activities *Activities) Send(requestContext context.Context, outgoingMessageIdentifier int64) error {
	// The text and the chat of the message
	outgoingMessage, failure := activities.Store.OutgoingMessage(requestContext, outgoingMessageIdentifier)

	if failure != nil {
		return failure
	}

	// The rules of the chat as they are now
	writable, failure := activities.Store.ChatWritable(requestContext, outgoingMessage.OwnerEmail, outgoingMessage.ChatJid)

	if failure != nil {
		return failure
	}

	// The owner turned the write access off, or moved the chat to a list, while the message waited
	if !writable {
		return temporal.NewNonRetryableApplicationError(ErrorSendNotAllowed.Error(), "PermissionError", nil)
	}

	// Only an open client can send
	connection, failure := activities.Clients.Connection(outgoingMessage.OwnerEmail)

	if failure != nil {
		return failure
	}

	// The message goes out here
	whatsAppIdentifier, failure := connection.Send(requestContext, outgoingMessage.ChatJid, outgoingMessage.Text)

	if failure != nil {
		return failure
	}

	// The row keeps the identifier that WhatsApp gave the message
	failure = activities.Store.SetSent(requestContext, outgoingMessageIdentifier, whatsAppIdentifier)

	// The message is out, and an error here would make the assistant send it again
	if failure != nil {
		slog.Error("Sent message not marked", "outgoing_message", outgoingMessageIdentifier, "error", failure)
	}

	return nil
}

// Sends the test message to the own chat of the owner. The press of the button is the permission, so it needs no write access.
func (activities *Activities) SendTest(requestContext context.Context, ownerEmail string) error {
	// Only an open client can send
	connection, failure := activities.Clients.Connection(ownerEmail)

	if failure != nil {
		return failure
	}

	// The chat of the owner with themselves
	selfJID, failure := connection.SelfJID()

	if failure != nil {
		return failure
	}

	// The message goes out here
	_, failure = connection.Send(requestContext, selfJID.String(), testMessage+activities.Version)

	return failure
}
