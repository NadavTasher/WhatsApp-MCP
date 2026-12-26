package whatsapp

import (
	"errors"
	"log/slog"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"whatsapp-mcp/src/database"
	"whatsapp-mcp/src/store"
)

// Turns each event of the client into rows
func (connection *Connection) Handle(rawEvent any) {
	// An event with no case changes no row
	switch event := rawEvent.(type) {
	case *events.PairSuccess:
		connection.logFailure("link the device", connection.store.LinkDevice(connection.connectionContext, connection.ownerEmail, event.ID.ToNonAD().String(), event.ID.String()))
	case *events.StreamReplaced:
		connection.end(ErrorStreamReplaced)
	case *events.Connected:
		connection.onConnected()
	case *events.Disconnected:
		connection.logFailure("mark the device disconnected", connection.store.SetConnected(connection.connectionContext, connection.ownerEmail, false))
	case *events.LoggedOut:
		connection.stopWrites()
		connection.logFailure("log out", connection.store.LogOut(connection.connectionContext, connection.ownerEmail))
		connection.end(nil)
	case *events.LabelEdit:
		connection.onLabelEdit(event)
	case *events.LabelAssociationChat:
		connection.write("save a list member", func() error {
			return connection.store.SaveChatListMember(connection.connectionContext, connection.ownerEmail, event.LabelID, connection.phoneJID(event.JID, types.EmptyJID).String(), event.Action.GetLabeled())
		})
	case *events.Message:
		connection.onMessage(event)
	case *events.HistorySync:
		connection.onHistorySync(event)
	case events.PermanentDisconnect:
		// whatsmeow gives up, for example after a ban for some time, and the next attempt of the activity connects again
		connection.logFailure("mark the device disconnected", connection.store.SetConnected(connection.connectionContext, connection.ownerEmail, false))
		connection.end(errors.New(event.PermanentDisconnectDescription()))
	}

	// The rows of the event are written, so the page can show its time
	connection.markSynced(rawEvent)
}

// Keeps the time of the last event that came from WhatsApp, for the page
func (connection *Connection) markSynced(rawEvent any) {
	switch rawEvent.(type) {
	case *events.Disconnected, *events.KeepAliveTimeout, events.PermanentDisconnect:
		// The connection ended or does not answer, so nothing came from WhatsApp
		return
	}

	// After a logout the time stays empty
	connection.write("save the time of the sync", func() error {
		return connection.store.SetSynced(connection.connectionContext, connection.ownerEmail)
	})
}

// The connection opened: the device is linked, and the group names are read again
func (connection *Connection) onConnected() {
	// The account that the phone linked
	selfJID, failure := connection.SelfJID()

	if failure != nil {
		connection.logFailure("read the account", failure)
		return
	}

	// The store marks the device linked and connected
	failure = connection.store.LinkDevice(connection.connectionContext, connection.ownerEmail, selfJID.String(), connection.client.Store.ID.String())

	// Another owner can have the account, so the connection ends before it removes a session of that owner
	if failure != nil {
		connection.logFailure("link the device", failure)
		connection.end(failure)
		return
	}

	// A failed removal does not end the connection
	connection.logFailure("remove the old sessions", connection.RemoveOldSessions())

	// The first connect of the connection reads every list of the phone again, once, so that a stored list that the phone does not have goes.
	// It runs apart, so that the events of the client do not wait for it, and a reconnect does not run it again.
	if !connection.listsSynced.Load() && connection.syncingLists.CompareAndSwap(false, true) {
		go connection.syncListsOnce()
	}

	// A live group message has no group name, so the names come from the list of groups at each connect
	groups, failure := connection.client.GetJoinedGroups(connection.connectionContext)

	if failure != nil {
		connection.logFailure("read the groups", failure)
		return
	}

	// A chat of a group with no name shows only its JID
	for _, group := range groups {
		connection.write("save a group name", func() error {
			return connection.store.SaveChatName(connection.connectionContext, connection.ownerEmail, group.JID.String(), group.Name, true)
		})
	}
}

// The history that the phone sends after the pairing, about 3 months of messages
func (connection *Connection) onHistorySync(event *events.HistorySync) {
	// whatsmeow saves the phone numbers of the history at the same time, so they can come too late for its messages
	for _, mapping := range event.Data.GetPhoneNumberToLidMappings() {
		connection.savePhoneNumber(mapping.GetLidJID(), mapping.GetPnJID())
	}

	// One conversation for each chat of the phone
	for _, conversation := range event.Data.GetConversations() {
		chat, failure := types.ParseJID(conversation.GetID())

		// A conversation with a broken identifier has nothing to store
		if failure != nil {
			continue
		}

		// The conversation can give the phone number too
		connection.savePhoneNumber(conversation.GetID(), conversation.GetPnJID())

		// The history gives the names of the groups
		if chat.Server == types.GroupServer && conversation.GetName() != "" {
			connection.write("save a group name", func() error {
				return connection.store.SaveChatName(connection.connectionContext, connection.ownerEmail, chat.String(), conversation.GetName(), true)
			})
		}

		// The history goes the same way as a live message
		for _, historyMessage := range conversation.GetMessages() {
			message, failure := connection.client.ParseWebMessage(chat, historyMessage.GetMessage())

			// A history message that whatsmeow cannot read is not stored
			if failure != nil {
				continue
			}

			// The rules of the chat apply here too
			connection.onMessage(message)
		}
	}

	// The log shows that the history came, with no names and no text
	slog.Info("History sync", "owner", connection.ownerEmail, "conversations", len(event.Data.GetConversations()))
}

// A message, a reaction or a delete for everyone
func (connection *Connection) onMessage(event *events.Message) {
	// The chat, the sender and the time of the message
	info := event.Info

	// Status updates, broadcast lists and channels are not chats
	if info.Chat.Server == types.BroadcastServer || info.Chat.Server == types.NewsletterServer {
		return
	}

	// A private chat keeps the JID of the other person, with the phone number
	alternative := info.SenderAlt

	// A message of the owner names the other person as the recipient
	if info.IsFromMe {
		alternative = info.RecipientAlt
	}

	// The JID that the store keeps the chat by
	chatJID := connection.phoneJID(info.Chat, alternative).String()

	// A reaction is not stored
	if event.Message.GetReactionMessage() != nil {
		return
	}

	// A delete for everyone removes the stored message, and another protocol message changes nothing
	if event.Message.GetProtocolMessage() != nil {
		connection.onProtocolMessage(chatJID, event.Message.GetProtocolMessage())
		return
	}

	// The text and the kind of media
	content := FromMessage(event.Message)

	// A key exchange or another message with no content
	if content.Empty() {
		return
	}

	// The sender, who in a group is not the chat
	senderJID := connection.phoneJID(info.Sender, info.SenderAlt)
	senderName := connection.contactName(senderJID, info.PushName)
	isGroup := info.Chat.Server == types.GroupServer

	// A group keeps its stored name, a private chat gets the name of the contact
	chatName := ""

	// The sender is the owner, so the name comes from the chat
	if !isGroup && info.IsFromMe {
		chatName = connection.contactName(connection.phoneJID(info.Chat, alternative), "")
	}

	// The sender is the chat
	if !isGroup && !info.IsFromMe {
		chatName = senderName
	}

	// The row of the message
	message := database.InsertMessageParams{
		OwnerEmail:         connection.ownerEmail,
		ChatJid:            chatJID,
		WhatsappIdentifier: info.ID,
		SenderJid:          senderJID.String(),
		SenderName:         senderName,
		Text:               content.Text,
		MediaType:          content.MediaType,
		SentAt:             store.Timestamp(info.Timestamp),
		FromMe:             info.IsFromMe,
	}
	connection.write("store a message", func() error {
		// The rules of the chat come first, so that a failure stores nothing
		failure := connection.moveListsToPhoneNumber(chatJID)

		if failure != nil {
			return failure
		}

		return connection.store.StoreMessage(connection.connectionContext, message, chatName, isGroup)
	})
}

// Saves the phone number of a hidden identifier, when WhatsApp gives both
func (connection *Connection) savePhoneNumber(hiddenIdentifier string, phoneNumber string) {
	// The identifier that WhatsApp shows in place of the phone number
	hiddenJID, failure := types.ParseJID(hiddenIdentifier)

	if failure != nil {
		connection.logFailure("read a hidden identifier", failure)
		return
	}

	// A group, or a chat that already has its phone number
	if hiddenJID.Server != types.HiddenUserServer {
		return
	}

	// The phone number of the same person
	phoneJID, failure := types.ParseJID(phoneNumber)

	if failure != nil {
		connection.logFailure("read a phone number", failure)
		return
	}

	// WhatsApp does not know the phone number
	if phoneJID.Server != types.DefaultUserServer {
		return
	}

	// whatsmeow keeps the pairs, and phoneJID reads them
	connection.logFailure("save a phone number", connection.client.Store.LIDs.PutLIDMapping(connection.connectionContext, hiddenJID.ToNonAD(), phoneJID.ToNonAD()))
}

// Moves the lists of a chat from its hidden identifier to its phone number. A list can come before WhatsApp gives the phone number, and its rule must hold.
func (connection *Connection) moveListsToPhoneNumber(chatJID string) error {
	// The chat, by its phone number
	phoneJID, failure := types.ParseJID(chatJID)

	if failure != nil {
		return failure
	}

	// A group has one identifier
	if phoneJID.Server != types.DefaultUserServer {
		return nil
	}

	// The hidden identifier that a list can still hold
	hiddenJID, failure := connection.client.Store.LIDs.GetLIDForPN(connection.connectionContext, phoneJID)

	if failure != nil {
		return failure
	}

	// A chat with no hidden identifier
	if hiddenJID.IsEmpty() {
		return nil
	}

	// From now on the rules of the lists apply to the phone number
	return connection.store.MoveChatLists(connection.connectionContext, connection.ownerEmail, hiddenJID.ToNonAD().String(), chatJID)
}

// A delete for everyone removes the stored message
func (connection *Connection) onProtocolMessage(chatJID string, protocolMessage *waE2E.ProtocolMessage) {
	// Only a delete for everyone changes a stored message
	if protocolMessage.GetType() != waE2E.ProtocolMessage_REVOKE {
		return
	}

	// The key names the message that the sender deleted
	connection.logFailure("delete a message", connection.store.RevokeMessage(connection.connectionContext, connection.ownerEmail, chatJID, protocolMessage.GetKey().GetID()))
}

// The JID with the phone number, so that a chat keeps one JID. WhatsApp sends some chats with a hidden user identifier.
func (connection *Connection) phoneJID(jid types.JID, alternative types.JID) types.JID {
	// A chat is the same on each device of a person
	jid = jid.ToNonAD()

	// A JID with a phone number or a group stays as it is
	if jid.Server != types.HiddenUserServer {
		return jid
	}

	// The hidden identifier of the account itself is the self-chat, which the store keeps with the phone number
	if connection.client.Store.ID != nil && jid.User == connection.client.Store.GetLID().User {
		return connection.client.Store.ID.ToNonAD()
	}

	// The event gives the phone number of a hidden identifier
	if alternative.Server == types.DefaultUserServer {
		return alternative.ToNonAD()
	}

	// A phone number that an older event or the history gave
	phoneJID, failure := connection.client.Store.LIDs.GetPNForLID(connection.connectionContext, jid)

	// A hidden identifier with no known phone number stays hidden
	if failure != nil || phoneJID.IsEmpty() {
		return jid
	}

	// The phone number is known
	return phoneJID.ToNonAD()
}

// The name of the contact in the address book, else its business name, else the name that it gave itself
func (connection *Connection) contactName(jid types.JID, pushName string) string {
	// The address book that the phone synced
	contact, failure := connection.client.Store.Contacts.GetContact(connection.connectionContext, jid)

	// A contact that whatsmeow does not know has only the name of the event
	if failure != nil {
		return pushName
	}

	// The best name comes first
	for _, name := range []string{contact.FullName, contact.BusinessName, contact.PushName, pushName} {
		// The first name that the contact has
		if name != "" {
			return name
		}
	}

	// The contact has no name at all
	return ""
}
