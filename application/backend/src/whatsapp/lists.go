package whatsapp

import (
	"context"
	"errors"
	"strconv"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// The version of the label edit mutation, the same as whatsmeow writes
const labelEditVersion = 3

// Reads every list of the phone again, so that the store has exactly the lists of the phone. A list that the store has, but the phone does not, goes.
func (connection *Connection) SyncLists(requestContext context.Context) error {
	// The clock of the database, because the rows get their sync time from it
	start, failure := connection.store.DatabaseTime(requestContext)

	if failure != nil {
		return failure
	}

	// The count shows later if the sync sent a list
	listsBefore := connection.fullSyncLists.Load()

	// The full sync sends each list of the phone again as an event, which stores it with a new sync time
	failure = connection.client.FetchAppState(requestContext, appstate.WAPatchRegular, true, false)

	// The snapshot of the server has a wrong hash, so the phone sends its own copy of the lists, which comes later as the events of a full sync.
	// The sync still fails, so that no caller works on the old lists.
	if errors.Is(failure, appstate.ErrMismatchingLTHash) {
		_, recoveryFailure := connection.client.SendPeerMessage(requestContext, whatsmeow.BuildAppStateRecoveryRequest(appstate.WAPatchRegular))
		connection.logFailure("ask the phone for the lists", recoveryFailure)
	}

	// A failed sync forgets nothing, for example right after a pairing, before the phone sent the keys of the settings
	if failure != nil {
		return failure
	}

	// A sync that sent no list forgets nothing, because a phone with no list at all is less likely than a sync that went wrong
	if connection.fullSyncLists.Load() == listsBefore {
		return nil
	}

	// A list with an older sync time is gone from the phone
	return connection.store.ForgetChatListsSyncedBefore(requestContext, connection.ownerEmail, start)
}

// Reads the changes of the lists since the last sync, also the lists that this connection made
func (connection *Connection) SyncListChanges(requestContext context.Context) error {
	return connection.client.FetchAppState(requestContext, appstate.WAPatchRegular, false, false)
}

// Makes an empty custom list on the phone, the way WhatsApp Web does. An inactive list is hidden on the phone.
func (connection *Connection) CreateList(requestContext context.Context, labelIdentifier int, name string) error {
	return connection.client.SendAppState(requestContext, appstate.PatchInfo{
		Type: appstate.WAPatchRegular,
		Mutations: []appstate.MutationInfo{
			{
				Index:   []string{appstate.IndexLabelEdit, strconv.Itoa(labelIdentifier)},
				Version: labelEditVersion,
				Value: &waSyncAction.SyncActionValue{
					LabelEditAction: &waSyncAction.LabelEditAction{
						Name:       &name,
						Deleted:    new(false),
						IsActive:   new(true),
						OrderIndex: new(int32(labelIdentifier)),
						Type:       waSyncAction.LabelEditAction_CUSTOM.Enum(),
					},
				},
			},
		},
	})
}

// Puts the chat in the list on the phone
func (connection *Connection) AddChatToList(requestContext context.Context, labelIdentifier string, chatJID string) error {
	// The chat of the change
	chat, failure := types.ParseJID(chatJID)

	if failure != nil {
		return failure
	}

	// The phone gets the change the next time that it is online
	return connection.client.SendAppState(requestContext, appstate.BuildLabelChat(chat, labelIdentifier, true))
}

// The full sync of the lists of a connection, which a later connect runs again until it works
func (connection *Connection) syncListsOnce() {
	// One sync at a time, and a failed one can run again
	defer connection.syncingLists.Store(false)
	failure := connection.SyncLists(connection.connectionContext)

	if failure != nil {
		connection.logFailure("sync the lists", failure)
		return
	}

	// A reconnect does not read the lists again
	connection.listsSynced.Store(true)
}

// A list was made, renamed or deleted on the phone
func (connection *Connection) onLabelEdit(event *events.LabelEdit) {
	// A full sync that sent a list is a full sync that worked
	if event.FromFullSync {
		connection.fullSyncLists.Add(1)
	}

	// The store follows the phone
	connection.write("save a list", func() error {
		return connection.store.SaveChatList(connection.connectionContext, connection.ownerEmail, event.LabelID, event.Action.GetName(), event.Action.GetDeleted())
	})
}
