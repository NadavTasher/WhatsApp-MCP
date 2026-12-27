package store

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5/pgtype"

	"whatsapp-mcp/src/database"
)

// The answer for a list that the phone does not have
var ErrorListMissing = errors.New("the phone has no list with this name, whatsapp_list_chat_lists gives the names")

// Forgets the stored lists that a full sync from the start time did not send again, because the phone no longer has them, with their members
func (store *Store) ForgetChatListsSyncedBefore(requestContext context.Context, ownerEmail string, start pgtype.Timestamptz) error {
	// A list and its members go together
	failure := store.inTransaction(requestContext, func(queries *database.Queries) error {
		// The full sync gave each list that the phone has a new time
		failure := queries.DeleteChatListsSyncedBefore(requestContext, database.DeleteChatListsSyncedBeforeParams{
			OwnerEmail: ownerEmail,
			SyncedAt:   start,
		})

		if failure != nil {
			return failure
		}

		// The members of the lists that went
		return queries.DeleteChatListMembersWithNoList(requestContext, ownerEmail)
	})

	if failure != nil {
		return failure
	}

	// A change of the Read-allow list can hide more chats
	return store.pruneOutsideReadAllowList(requestContext, ownerEmail)
}

// A list was made, renamed or deleted on the phone
func (store *Store) SaveChatList(requestContext context.Context, ownerEmail string, labelIdentifier string, name string, deleted bool) error {
	// The list, its members and the messages change together
	failure := store.inTransaction(requestContext, func(queries *database.Queries) error {
		// A deleted list keeps no row, and its members go with it
		if deleted {
			failure := queries.DeleteChatList(requestContext, database.DeleteChatListParams{
				OwnerEmail:      ownerEmail,
				LabelIdentifier: labelIdentifier,
			})

			if failure != nil {
				return failure
			}

			// A member with no list would keep its rule
			return queries.DeleteChatListMembers(requestContext, database.DeleteChatListMembersParams{
				OwnerEmail:      ownerEmail,
				LabelIdentifier: labelIdentifier,
			})
		}

		// The live events and a full sync can send one list at the same time, so the write is an upsert, which also marks the time of the sync
		failure := queries.UpsertChatList(requestContext, database.UpsertChatListParams{
			OwnerEmail:      ownerEmail,
			LabelIdentifier: labelIdentifier,
			Name:            name,
		})

		if failure != nil {
			return failure
		}

		// Only a list that is the Read-deny list removes the stored messages of its chats
		if name != ReadDenyList {
			return nil
		}

		// A list that got the name Read-deny hides the chats that it has already
		return queries.DeleteMessagesOfList(requestContext, database.DeleteMessagesOfListParams{
			OwnerEmail:      ownerEmail,
			LabelIdentifier: labelIdentifier,
		})
	})

	if failure != nil {
		return failure
	}

	// A list that got the name Read-allow can hide more chats
	return store.pruneOutsideReadAllowList(requestContext, ownerEmail)
}

// A chat was put in a list or taken out of it on the phone
func (store *Store) SaveChatListMember(requestContext context.Context, ownerEmail string, labelIdentifier string, chatJID string, member bool) error {
	// The member and the messages change together
	failure := store.inTransaction(requestContext, func(queries *database.Queries) error {
		// The old row goes, and a chat in the list gets a new one
		failure := queries.DeleteChatListMember(requestContext, database.DeleteChatListMemberParams{
			OwnerEmail:      ownerEmail,
			LabelIdentifier: labelIdentifier,
			ChatJid:         chatJID,
		})

		if failure != nil {
			return failure
		}

		// A chat taken out of the list keeps no row
		if !member {
			return nil
		}

		// The chat joins the list
		failure = queries.InsertChatListMember(requestContext, database.InsertChatListMemberParams{
			OwnerEmail:      ownerEmail,
			LabelIdentifier: labelIdentifier,
			ChatJid:         chatJID,
		})

		if failure != nil {
			return failure
		}

		// The lists of the chat, with the new one
		listNames, failure := queries.ChatListNames(requestContext, database.ChatListNamesParams{
			OwnerEmail: ownerEmail,
			ChatJid:    chatJID,
		})

		if failure != nil {
			return failure
		}

		// Only a chat that joins the Read-deny list loses its stored messages
		if !slices.Contains(listNames, ReadDenyList) {
			return nil
		}

		// Nothing of a Read-deny chat stays stored
		return queries.DeleteMessagesOfChat(requestContext, database.DeleteMessagesOfChatParams{
			OwnerEmail: ownerEmail,
			ChatJid:    chatJID,
		})
	})

	if failure != nil {
		return failure
	}

	// A chat that joins or leaves the Read-allow list changes which chats the MCP may see
	return store.pruneOutsideReadAllowList(requestContext, ownerEmail)
}

// Moves a chat from its old JID to its new JID in each of its lists, with the rules of the lists
func (store *Store) MoveChatLists(requestContext context.Context, ownerEmail string, oldChatJID string, newChatJID string) error {
	// The lists that hold the old JID
	labelIdentifiers, failure := store.queries.ChatListIdentifiersOfChat(requestContext, database.ChatListIdentifiersOfChatParams{
		OwnerEmail: ownerEmail,
		ChatJid:    oldChatJID,
	})

	if failure != nil {
		return failure
	}

	// One list after the other
	for _, labelIdentifier := range labelIdentifiers {
		// The new JID joins first, so that the chat is never outside the list
		failure = store.SaveChatListMember(requestContext, ownerEmail, labelIdentifier, newChatJID, true)

		if failure != nil {
			return failure
		}

		// The old JID has no more use
		failure = store.SaveChatListMember(requestContext, ownerEmail, labelIdentifier, oldChatJID, false)

		if failure != nil {
			return failure
		}
	}

	return nil
}

// The names of the lists of the rules that the owner does not have on the phone
func (store *Store) MissingLists(requestContext context.Context, ownerEmail string) ([]string, error) {
	// The lists that the phone has
	names, failure := store.ListNames(requestContext, ownerEmail)

	if failure != nil {
		return nil, failure
	}

	// Never nil, because the page reads a JSON list
	missing := []string{}

	// Each list of the rules
	for _, name := range ListNames {
		// A list that the phone has stays as it is
		if slices.Contains(names, name) {
			continue
		}

		missing = append(missing, name)
	}

	return missing, nil
}

// The names of the lists on the phone, in order
func (store *Store) ListNames(requestContext context.Context, ownerEmail string) ([]string, error) {
	// The lists from the last sync
	chatLists, failure := store.queries.ChatListsOfOwner(requestContext, ownerEmail)

	if failure != nil {
		return nil, failure
	}

	// Never nil, because the tools return a JSON list
	names := []string{}

	// Only the names, the label identifiers stay inside
	for _, chatList := range chatLists {
		names = append(names, chatList.Name)
	}

	// The same order in each answer
	slices.Sort(names)

	return names, nil
}

// The label identifier of the list with the name, or ErrorListMissing when the phone does not have the list
func (store *Store) ChatListIdentifier(requestContext context.Context, ownerEmail string, name string) (string, error) {
	// The lists from the last sync
	chatLists, failure := store.queries.ChatListsOfOwner(requestContext, ownerEmail)

	if failure != nil {
		return "", failure
	}

	// WhatsApp changes a list by its label identifier, and a person knows only its name
	for _, chatList := range chatLists {
		if chatList.Name == name {
			return chatList.LabelIdentifier, nil
		}
	}

	// No list has the name
	return "", ErrorListMissing
}

// The next free label identifier of the owner: WhatsApp gives each list a number, and a new list takes the next one
func (store *Store) NextLabelIdentifier(requestContext context.Context, ownerEmail string) (int, error) {
	// The lists from the last sync
	chatLists, failure := store.queries.ChatListsOfOwner(requestContext, ownerEmail)

	if failure != nil {
		return 0, failure
	}

	// The first list of a phone with no list
	next := 1

	// The highest number that is in use
	for _, chatList := range chatLists {
		identifier, failure := strconv.Atoi(chatList.LabelIdentifier)

		// A label with an identifier that is not a number takes no number
		if failure != nil {
			continue
		}

		// One more than the highest number so far
		next = max(next, identifier+1)
	}

	return next, nil
}

// The names of the lists of each chat of the owner, by the JID of the chat
func (store *Store) ChatListNamesOfOwner(requestContext context.Context, ownerEmail string) (map[string][]string, error) {
	// One row for each chat in each list
	members, failure := store.queries.ChatListMembersOfOwner(requestContext, ownerEmail)

	if failure != nil {
		return nil, failure
	}

	// One query for all chats, so that a long chat list needs no query for each chat
	listNames := map[string][]string{}

	// A chat can be in more than one list
	for _, member := range members {
		listNames[member.ChatJid] = append(listNames[member.ChatJid], member.Name)
	}

	return listNames, nil
}

// The chats in the Read-allow list of the owner, empty when the Read-allow list has none
func (store *Store) readAllowListJIDs(requestContext context.Context, ownerEmail string) ([]string, error) {
	return store.queries.ChatJIDsOfListName(requestContext, database.ChatJIDsOfListNameParams{
		OwnerEmail: ownerEmail,
		Name:       ReadAllowList,
	})
}

// True when the Write-allow list of the owner has chats
func (store *Store) WriteAllowListUsed(requestContext context.Context, ownerEmail string) (bool, error) {
	// The chats in the list, none for an empty list
	writeAllowListJIDs, failure := store.queries.ChatJIDsOfListName(requestContext, database.ChatJIDsOfListNameParams{
		OwnerEmail: ownerEmail,
		Name:       WriteAllowList,
	})

	if failure != nil {
		return false, failure
	}

	return len(writeAllowListJIDs) > 0, nil
}

// Removes the stored messages of the chats outside the Read-allow list, after each change of the lists, because WhatsApp MCP never stores them
func (store *Store) pruneOutsideReadAllowList(requestContext context.Context, ownerEmail string) error {
	// The Read-allow list after the change
	readAllowListJIDs, failure := store.readAllowListJIDs(requestContext, ownerEmail)

	if failure != nil {
		return failure
	}

	// An empty Read-allow list changes nothing, and the delete would remove every message
	if len(readAllowListJIDs) == 0 {
		return nil
	}

	// The messages of every other chat
	return store.queries.DeleteMessagesOutsideChats(requestContext, database.DeleteMessagesOutsideChatsParams{
		OwnerEmail: ownerEmail,
		ChatJids:   readAllowListJIDs,
	})
}
