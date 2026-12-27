package store

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"whatsapp-mcp/src/database"
)

// The answer to an outgoing message that does not exist
var ErrorNoSuchOutgoingMessage = errors.New("no such outgoing message")

// Stores a message and its chat, unless the chat is in the Read-deny list. A message that is stored already stays as it is.
func (store *Store) StoreMessage(requestContext context.Context, message database.InsertMessageParams, chatName string, isGroup bool) error {
	// The rules come before the write
	chatAccess, failure := store.Access(requestContext, message.OwnerEmail, message.ChatJid)

	if failure != nil {
		return failure
	}

	// A Read-deny chat is never read, so nothing of it is stored. WhatsApp MCP never shows the self-chat.
	if !chatAccess.Readable() {
		return nil
	}

	// A message is never stored without its chat
	return store.inTransaction(requestContext, func(queries *database.Queries) error {
		// The chat gets the time of its newest message
		failure := queries.UpsertChat(requestContext, database.UpsertChatParams{
			OwnerEmail:    message.OwnerEmail,
			Jid:           message.ChatJid,
			Name:          chatName,
			IsGroup:       isGroup,
			LastMessageAt: message.SentAt,
		})

		if failure != nil {
			return failure
		}

		// WhatsApp can send a message again, for example in the history
		return queries.InsertMessage(requestContext, message)
	})
}

// The sender deleted the message for everyone, so its text goes too
func (store *Store) RevokeMessage(requestContext context.Context, ownerEmail string, chatJID string, whatsAppIdentifier string) error {
	return store.queries.DeleteMessage(requestContext, database.DeleteMessageParams{
		OwnerEmail:         ownerEmail,
		ChatJid:            chatJID,
		WhatsappIdentifier: whatsAppIdentifier,
	})
}

// The newest messages of a chat that the MCP may see, oldest first
func (store *Store) RecentMessages(requestContext context.Context, ownerEmail string, chatJID string, limit int32) ([]database.Message, error) {
	// A hidden chat fails here, as a chat that does not exist
	_, failure := store.ReadableChat(requestContext, ownerEmail, chatJID)

	if failure != nil {
		return nil, failure
	}

	// The newest messages, up to the limit
	messages, failure := store.queries.RecentMessages(requestContext, database.RecentMessagesParams{
		OwnerEmail: ownerEmail,
		ChatJid:    chatJID,
		RowLimit:   limit,
	})

	if failure != nil {
		return nil, failure
	}

	// The query gives the newest first, and a person reads the oldest first
	slices.Reverse(messages)

	return messages, nil
}

// The newest messages with the text, in the chats that the MCP may see, or in one of them when the chat is not empty
func (store *Store) SearchMessages(requestContext context.Context, ownerEmail string, text string, chatJID string, listName string, limit int32) ([]database.Message, error) {
	// No chat searches every chat
	chatFilter := pgtype.Text{}

	// A search in one chat checks that the MCP may see it, so that a hidden chat answers as a missing one
	if chatJID != "" {
		_, failure := store.ReadableChat(requestContext, ownerEmail, chatJID)

		if failure != nil {
			return nil, failure
		}

		// The query reads only this chat
		chatFilter = pgtype.Text{String: chatJID, Valid: true}
	}

	// The chats that the search leaves out
	hiddenJIDs, failure := store.hiddenJIDs(requestContext, ownerEmail)

	if failure != nil {
		return nil, failure
	}

	// The chats that the search is limited to
	onlyJIDs, failure := store.onlyJIDs(requestContext, ownerEmail, listName)

	if failure != nil {
		return nil, failure
	}

	// The database filters, so that the limit counts only messages that the MCP may see
	return store.queries.SearchMessages(requestContext, database.SearchMessagesParams{
		OwnerEmail:  ownerEmail,
		TextPattern: "%" + escapeLike(text) + "%",
		HiddenJids:  hiddenJIDs,
		OnlyJids:    onlyJIDs,
		ChatJid:     chatFilter,
		RowLimit:    limit,
	})
}

// A new message that waits for its send
func (store *Store) CreateOutgoingMessage(requestContext context.Context, ownerEmail string, chatJID string, text string) (database.OutgoingMessage, error) {
	return store.queries.InsertOutgoingMessage(requestContext, database.InsertOutgoingMessageParams{
		OwnerEmail: ownerEmail,
		ChatJid:    chatJID,
		Text:       text,
	})
}

// One outgoing message by its key
func (store *Store) OutgoingMessage(requestContext context.Context, identifier int64) (database.OutgoingMessage, error) {
	// The text and the chat of the message
	outgoingMessage, failure := store.queries.GetOutgoingMessage(requestContext, identifier)

	// The send of a message that is gone
	if errors.Is(failure, pgx.ErrNoRows) {
		return database.OutgoingMessage{}, ErrorNoSuchOutgoingMessage
	}

	return outgoingMessage, failure
}

// Marks an outgoing message as sent, with the identifier that WhatsApp gave it
func (store *Store) SetSent(requestContext context.Context, identifier int64, whatsAppIdentifier string) error {
	return store.queries.SetSent(requestContext, database.SetSentParams{
		Identifier:         identifier,
		WhatsappIdentifier: pgtype.Text{String: whatsAppIdentifier, Valid: true},
	})
}
