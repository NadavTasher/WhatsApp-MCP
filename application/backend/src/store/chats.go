package store

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"whatsapp-mcp/src/database"
)

// The answer to a chat that does not exist, and to a chat that the MCP may not see, so that the two look the same
var ErrorChatNotAvailable = errors.New("chat not available")

// What the MCP may do with the chat, from its lists and from the linked account
func (store *Store) Access(requestContext context.Context, ownerEmail string, chatJID string) (Access, error) {
	// The lists set most of the rules
	listNames, failure := store.queries.ChatListNames(requestContext, database.ChatListNamesParams{
		OwnerEmail: ownerEmail,
		ChatJid:    chatJID,
	})

	if failure != nil {
		return Access{}, failure
	}

	// The self-chat is the chat of the linked account
	device, failure := store.queries.GetDevice(requestContext, ownerEmail)

	if failure != nil {
		return Access{}, failure
	}

	// One chat in the Read-allow list hides every chat outside it
	readAllowListJIDs, failure := store.readAllowListJIDs(requestContext, ownerEmail)

	if failure != nil {
		return Access{}, failure
	}

	// One chat in the Write-allow list refuses the writes to every chat outside it
	writeAllowListUsed, failure := store.WriteAllowListUsed(requestContext, ownerEmail)

	if failure != nil {
		return Access{}, failure
	}

	// The rules decide from these values, with no more queries
	return Access{
		ListNames:          listNames,
		SelfChat:           device.Jid.Valid && device.Jid.String == chatJID,
		ReadAllowListUsed:  len(readAllowListJIDs) > 0,
		WriteAllowListUsed: writeAllowListUsed,
		WriteAllowed:       device.WriteAllowed,
	}, nil
}

// Keeps the name of a chat that has no new message, unless the chat is in the Read-deny list
func (store *Store) SaveChatName(requestContext context.Context, ownerEmail string, chatJID string, name string, isGroup bool) error {
	// The rules come before the write
	chatAccess, failure := store.Access(requestContext, ownerEmail, chatJID)

	if failure != nil {
		return failure
	}

	// Nothing of a Read-deny chat is stored, also not its name
	if !chatAccess.Readable() {
		return nil
	}

	// The upsert gives a chat that is stored already its new name
	return store.queries.UpsertChat(requestContext, database.UpsertChatParams{
		OwnerEmail: ownerEmail,
		Jid:        chatJID,
		Name:       name,
		IsGroup:    isGroup,
	})
}

// The chats that the MCP may see, newest first, with the query in their name, and only of the list when it has a name
func (store *Store) Chats(requestContext context.Context, ownerEmail string, query string, listName string, limit int32) ([]database.Chat, error) {
	// The chats that the query leaves out
	hiddenJIDs, failure := store.hiddenJIDs(requestContext, ownerEmail)

	if failure != nil {
		return nil, failure
	}

	// The chats that the query is limited to
	onlyJIDs, failure := store.onlyJIDs(requestContext, ownerEmail, listName)

	if failure != nil {
		return nil, failure
	}

	// The database filters, so that the limit counts only chats that the MCP may see
	return store.queries.ListChats(requestContext, database.ListChatsParams{
		OwnerEmail:  ownerEmail,
		NamePattern: "%" + escapeLike(query) + "%",
		HiddenJids:  hiddenJIDs,
		OnlyJids:    onlyJIDs,
		RowLimit:    limit,
	})
}

// The chat, or ErrorChatNotAvailable for a chat that does not exist or that the MCP may not see
func (store *Store) ReadableChat(requestContext context.Context, ownerEmail string, chatJID string) (database.Chat, error) {
	// The chat of this owner, never of another one
	chat, failure := store.queries.GetChat(requestContext, database.GetChatParams{
		OwnerEmail: ownerEmail,
		Jid:        chatJID,
	})

	// A chat that WhatsApp never sent
	if errors.Is(failure, pgx.ErrNoRows) {
		return database.Chat{}, ErrorChatNotAvailable
	}

	if failure != nil {
		return database.Chat{}, failure
	}

	// The lists can hide a chat that is stored
	chatAccess, failure := store.Access(requestContext, ownerEmail, chatJID)

	if failure != nil {
		return database.Chat{}, failure
	}

	// A hidden chat answers as a chat that does not exist
	if !chatAccess.Readable() {
		return database.Chat{}, ErrorChatNotAvailable
	}

	return chat, nil
}

// True when the MCP may send to the chat now
func (store *Store) ChatWritable(requestContext context.Context, ownerEmail string, chatJID string) (bool, error) {
	// A hidden chat fails here, as a chat that does not exist
	_, failure := store.ReadableChat(requestContext, ownerEmail, chatJID)

	if failure != nil {
		return false, failure
	}

	// The lists and the write access as they are now
	chatAccess, failure := store.Access(requestContext, ownerEmail, chatJID)

	if failure != nil {
		return false, failure
	}

	return chatAccess.Writable(), nil
}

// The chats that the MCP may not see: the Read-deny chats and the self-chat
func (store *Store) hiddenJIDs(requestContext context.Context, ownerEmail string) ([]string, error) {
	// The chats that the owner hid
	readDenyListJIDs, failure := store.queries.ChatJIDsOfListName(requestContext, database.ChatJIDsOfListNameParams{
		OwnerEmail: ownerEmail,
		Name:       ReadDenyList,
	})

	if failure != nil {
		return nil, failure
	}

	// Never nil: pgx sends a nil slice as NULL, and NOT (jid = ANY(NULL)) drops every row
	hiddenJIDs := append([]string{}, readDenyListJIDs...)

	// The account of the owner, for its self-chat
	device, failure := store.queries.GetDevice(requestContext, ownerEmail)

	if failure != nil {
		return nil, failure
	}

	// Before the pairing there is no self-chat
	if device.Jid.Valid {
		hiddenJIDs = append(hiddenJIDs, device.Jid.String)
	}

	return hiddenJIDs, nil
}

// The only chats that the queries may give: the chats of the Read-allow list, and of the list when it has a name. Nil turns the filter off.
func (store *Store) onlyJIDs(requestContext context.Context, ownerEmail string, listName string) ([]string, error) {
	// The Read-allow list limits every query
	readAllowListJIDs, failure := store.readAllowListJIDs(requestContext, ownerEmail)

	if failure != nil {
		return nil, failure
	}

	// No list: an empty Read-allow list changes nothing
	if listName == "" && len(readAllowListJIDs) == 0 {
		return nil, nil
	}

	// No list, and only the Read-allow list limits the chats
	if listName == "" {
		return readAllowListJIDs, nil
	}

	// A list that the phone does not have is an error, not a list with no chats
	_, failure = store.ChatListIdentifier(requestContext, ownerEmail, listName)

	if failure != nil {
		return nil, failure
	}

	// The chats of the list
	listJIDs, failure := store.queries.ChatJIDsOfListName(requestContext, database.ChatJIDsOfListNameParams{
		OwnerEmail: ownerEmail,
		Name:       listName,
	})

	if failure != nil {
		return nil, failure
	}

	// Never nil: a list with no chats gives no chats, not every chat
	onlyJIDs := []string{}

	// A list does not open a chat outside the Read-allow list
	for _, chatJID := range listJIDs {
		// With a Read-allow list, only its chats of the list
		if len(readAllowListJIDs) > 0 && !slices.Contains(readAllowListJIDs, chatJID) {
			continue
		}

		onlyJIDs = append(onlyJIDs, chatJID)
	}

	return onlyJIDs, nil
}
