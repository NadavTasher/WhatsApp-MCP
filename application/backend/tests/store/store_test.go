package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/require"

	"whatsapp-mcp/src/database"
	"whatsapp-mcp/src/store"
	"whatsapp-mcp/tests"
)

// Two people of one server
const (
	alice = "alice@example.com"
	bob   = "bob@example.com"
)

// Two chats of a phone
const (
	family = "15550001@s.whatsapp.net"
	work   = "15550002@s.whatsapp.net"
)

// Alice, with one message in each of her two chats
func newAlice(test *testing.T) tests.Person {
	test.Helper()
	person := tests.NewPerson(test, tests.Store(test), alice)
	person.Receive(family, "1", "hello family", 0)
	person.Receive(work, "2", "hello work", 1)

	return person
}

// The texts that a search of the person finds, in order, in one chat or one list when it is not empty
func search(person tests.Person, text string, chatJID string, listName string) []string {
	person.Test.Helper()
	messages, failure := person.Store.SearchMessages(person.Test.Context(), person.Email, text, chatJID, listName, 100)
	require.NoError(person.Test, failure)

	return texts(messages)
}

// The texts of the newest messages of the chat, in order
func recent(person tests.Person, chatJID string, limit int32) []string {
	person.Test.Helper()
	messages, failure := person.Store.RecentMessages(person.Test.Context(), person.Email, chatJID, limit)
	require.NoError(person.Test, failure)

	return texts(messages)
}

// The texts of the messages, in order
func texts(messages []database.Message) []string {
	texts := []string{}

	for _, message := range messages {
		texts = append(texts, message.Text)
	}

	return texts
}

// The JIDs of the chats that the person can list, in order, with the query in their name and in the list when it is not empty
func chats(person tests.Person, query string, listName string) []string {
	person.Test.Helper()
	rows, failure := person.Store.Chats(person.Test.Context(), person.Email, query, listName, 100)
	require.NoError(person.Test, failure)
	jids := []string{}

	for _, row := range rows {
		jids = append(jids, row.Jid)
	}

	return jids
}

// Checks that no read gives the family chat, and that no send goes to it, while the work chat stays
func requireFamilyHidden(person tests.Person) {
	person.Test.Helper()
	require.Equal(person.Test, []string{work}, chats(person, "", ""))
	require.Equal(person.Test, []string{"hello work"}, search(person, "hello", "", ""))
	requestContext := person.Test.Context()
	_, failure := person.Store.RecentMessages(requestContext, person.Email, family, 10)
	require.ErrorIs(person.Test, failure, store.ErrorChatNotAvailable)
	_, failure = person.Store.SearchMessages(requestContext, person.Email, "hello", family, "", 10)
	require.ErrorIs(person.Test, failure, store.ErrorChatNotAvailable)
	_, failure = person.Store.ChatWritable(requestContext, person.Email, family)
	require.ErrorIs(person.Test, failure, store.ErrorChatNotAvailable)
}

// Each rule hides a chat, deletes its stored messages and stores no new one, in both orders that WhatsApp sends a list and its members
func TestHiddenChat(test *testing.T) {
	cases := []struct {
		// The name of the case
		name string

		// Hides the family chat with list 1
		hide func(person tests.Person)
	}{
		{name: "in the Read-deny list", hide: func(person tests.Person) {
			person.SaveList("1", store.ReadDenyList, family)
		}},
		{name: "in a list that becomes the Read-deny list", hide: func(person tests.Person) {
			person.SaveList("1", "Friends", family)
			person.SaveList("1", store.ReadDenyList)
		}},
		{name: "outside the Read-allow list", hide: func(person tests.Person) {
			person.SaveList("1", store.ReadAllowList, work)
		}},
		{name: "outside a list that becomes the Read-allow list", hide: func(person tests.Person) {
			person.SaveList("1", "Friends", work)
			person.SaveList("1", store.ReadAllowList)
		}},
	}

	for _, testCase := range cases {
		test.Run(testCase.name, func(test *testing.T) {
			person := newAlice(test)
			testCase.hide(person)
			person.Receive(family, "3", "hello secret", 2)
			requireFamilyHidden(person)

			// With no list the chat comes back empty, so its messages were deleted and not only hidden
			require.NoError(test, person.Store.SaveChatList(test.Context(), alice, "1", "", true))
			require.Empty(test, recent(person, family, 10))
		})
	}
}

// The chat of a person with themselves is hidden from the pairing on
func TestSelfChatIsHidden(test *testing.T) {
	person := newAlice(test)
	require.NoError(test, person.Store.LinkDevice(test.Context(), alice, family, family))
	requireFamilyHidden(person)
}

// Nothing of a hidden chat is stored, also not its name
func TestHiddenChatKeepsNoName(test *testing.T) {
	person := tests.NewPerson(test, tests.Store(test), alice)
	person.SaveList("1", store.ReadDenyList, family)
	require.NoError(test, person.Store.SaveChatName(test.Context(), alice, family, "Family", true))
	person.LeaveList("1", family)
	require.Empty(test, chats(person, "", ""))
}

// A Read-allow list with no chat hides nothing
func TestEmptyReadAllowList(test *testing.T) {
	person := newAlice(test)
	person.SaveList("1", store.ReadAllowList)
	require.Equal(test, []string{"hello work", "hello family"}, search(person, "hello", "", ""))
	require.Equal(test, []string{work, family}, chats(person, "", ""))
}

// A chat that leaves one list stays in its other lists
func TestLeaveOneList(test *testing.T) {
	person := newAlice(test)
	person.SaveList("1", store.ReadDenyList, family)
	person.SaveList("2", "Friends", family)
	person.LeaveList("2", family)
	requireFamilyHidden(person)
}

// WhatsApp uses the number of a deleted list again, and the new list starts with no chats
func TestReusedListNumber(test *testing.T) {
	person := newAlice(test)
	person.SaveList("1", "Friends", family)
	require.NoError(test, person.Store.SaveChatList(test.Context(), alice, "1", "", true))
	person.SaveList("1", store.ReadDenyList)
	require.Equal(test, []string{work, family}, chats(person, "", ""))
}

// A full sync removes the lists that the phone did not send again
func TestFullSyncForgetsMissingLists(test *testing.T) {
	person := newAlice(test)
	person.SaveList("1", store.ReadDenyList, family)
	person.SaveList("2", "Friends", work)
	syncStart, failure := person.Store.DatabaseTime(test.Context())
	require.NoError(test, failure)

	// The phone sends only one of the lists
	person.SaveList("2", "Friends")
	require.NoError(test, person.Store.ForgetChatListsSyncedBefore(test.Context(), alice, syncStart))
	listNames, failure := person.Store.ChatListNamesOfOwner(test.Context(), alice)
	require.NoError(test, failure)
	require.Equal(test, map[string][]string{work: {"Friends"}}, listNames)
	require.Equal(test, []string{work, family}, chats(person, "", ""))
}

// Every row that a person has, as the store gives it
type everything struct {
	// The device, with the write access
	device database.Device

	// The chats, and the messages of all of them
	chats, messages []string

	// The names of the lists
	lists []string

	// The names of the lists of each chat
	members map[string][]string
}

// Reads every row of the person
func readEverything(person tests.Person) everything {
	person.Test.Helper()
	device, failure := person.Store.Device(person.Test.Context(), person.Email)
	require.NoError(person.Test, failure)

	// The time of the first visit says nothing about the person
	device.CreatedAt = pgtype.Timestamptz{}
	lists, failure := person.Store.ListNames(person.Test.Context(), person.Email)
	require.NoError(person.Test, failure)
	members, failure := person.Store.ChatListNamesOfOwner(person.Test.Context(), person.Email)
	require.NoError(person.Test, failure)

	return everything{
		device:   device,
		chats:    chats(person, "", ""),
		messages: search(person, "", "", ""),
		lists:    lists,
		members:  members,
	}
}

// Nothing that one person or their phone does changes a row of another, also with the same chats, messages and list numbers
func TestPeopleAreApart(test *testing.T) {
	writes := map[string]func(requestContext context.Context, sessionStore *store.Store) error{
		"delete a message for everyone": func(requestContext context.Context, sessionStore *store.Store) error {
			return sessionStore.RevokeMessage(requestContext, alice, family, "1")
		},
		"rename a list to Read-deny": func(requestContext context.Context, sessionStore *store.Store) error {
			return sessionStore.SaveChatList(requestContext, alice, "1", store.ReadDenyList, false)
		},
		"rename a list to Read-allow": func(requestContext context.Context, sessionStore *store.Store) error {
			return sessionStore.SaveChatList(requestContext, alice, "1", store.ReadAllowList, false)
		},
		"delete a list": func(requestContext context.Context, sessionStore *store.Store) error {
			return sessionStore.SaveChatList(requestContext, alice, "1", "", true)
		},
		"take a chat out of a list": func(requestContext context.Context, sessionStore *store.Store) error {
			return sessionStore.SaveChatListMember(requestContext, alice, "2", family, false)
		},
		"put a chat in the Read-deny list": func(requestContext context.Context, sessionStore *store.Store) error {
			failure := sessionStore.SaveChatList(requestContext, alice, "3", store.ReadDenyList, false)

			if failure != nil {
				return failure
			}

			return sessionStore.SaveChatListMember(requestContext, alice, "3", family, true)
		},
		"sync with no list left": func(requestContext context.Context, sessionStore *store.Store) error {
			syncStart, failure := sessionStore.DatabaseTime(requestContext)

			if failure != nil {
				return failure
			}

			return sessionStore.ForgetChatListsSyncedBefore(requestContext, alice, syncStart)
		},
		"link a phone": func(requestContext context.Context, sessionStore *store.Store) error {
			return sessionStore.LinkDevice(requestContext, alice, work, work)
		},
		"connect": func(requestContext context.Context, sessionStore *store.Store) error {
			return sessionStore.SetConnected(requestContext, alice, true)
		},
		"show a QR code": func(requestContext context.Context, sessionStore *store.Store) error {
			return sessionStore.ShowQRCode(requestContext, alice, "the code of Alice")
		},
		"scan the phone of another person": func(requestContext context.Context, sessionStore *store.Store) error {
			return sessionStore.SetAccountTaken(requestContext, alice, true)
		},
		"open the client in a worker": func(requestContext context.Context, sessionStore *store.Store) error {
			return sessionStore.ClaimDevice(requestContext, alice, "the queue of another worker")
		},
		"close the client in a worker": func(requestContext context.Context, sessionStore *store.Store) error {
			return errors.Join(sessionStore.ClaimDevice(requestContext, alice, "the queue"), sessionStore.ReleaseDevice(requestContext, alice, "the queue"))
		},
		"get an event of WhatsApp": func(requestContext context.Context, sessionStore *store.Store) error {
			return sessionStore.SetSynced(requestContext, alice)
		},
		"clear a QR code": func(requestContext context.Context, sessionStore *store.Store) error {
			return sessionStore.ClearQRCode(requestContext, alice)
		},
		"allow writes": func(requestContext context.Context, sessionStore *store.Store) error {
			return sessionStore.SetWriteAllowed(requestContext, alice, true)
		},
		"log out on the phone": func(requestContext context.Context, sessionStore *store.Store) error {
			return sessionStore.LogOut(requestContext, alice)
		},
		"disconnect on the page": func(requestContext context.Context, sessionStore *store.Store) error {
			return sessionStore.Purge(requestContext, alice)
		},
	}

	for name, write := range writes {
		test.Run(name, func(test *testing.T) {
			// List 1 has another chat for each person, and list 2 has the same chats, so that each mix of the two shows
			person := newAlice(test)
			person.SaveList("1", "Friends of Alice", family)
			person.SaveList("2", "All of Alice", family, work)

			other := tests.NewPerson(test, person.Store, bob)
			other.Receive(family, "1", "family of Bob", 0)
			other.Receive(work, "2", "work of Bob", 1)
			other.SaveList("1", "Friends of Bob", work)
			other.SaveList("2", "All of Bob", family, work)
			require.NoError(test, other.Store.ShowQRCode(test.Context(), bob, "the code of Bob"))
			outgoing, failure := other.Store.CreateOutgoingMessage(test.Context(), bob, family, "an answer of Bob")
			require.NoError(test, failure)
			require.NoError(test, other.Store.ClaimDevice(test.Context(), bob, "the queue"))
			before := readEverything(other)
			require.Equal(test, []string{"work of Bob", "family of Bob"}, before.messages)
			require.ElementsMatch(test, []string{"Friends of Bob", "All of Bob"}, before.members[work])
			require.Equal(test, []string{"All of Bob"}, before.members[family])

			require.NoError(test, write(test.Context(), person.Store))
			require.Equal(test, before, readEverything(other))
			require.Equal(test, []string{"family of Bob"}, recent(other, family, 10))
			require.Equal(test, []string{"work of Bob"}, recent(other, work, 10))
			_, failure = other.Store.OutgoingMessage(test.Context(), outgoing.Identifier)
			require.NoError(test, failure)
		})
	}
}

// A chat that only another person has does not exist
func TestChatOfAnotherPerson(test *testing.T) {
	other := tests.NewPerson(test, newAlice(test).Store, bob)
	_, failure := other.Store.ReadableChat(test.Context(), bob, family)
	require.ErrorIs(test, failure, store.ErrorChatNotAvailable)
}

// The page offers only the lists that the phone does not have, and a new list takes a number after the highest one
func TestNewList(test *testing.T) {
	person := newAlice(test)
	next, failure := person.Store.NextLabelIdentifier(test.Context(), alice)
	require.NoError(test, failure)
	require.Equal(test, 1, next)

	person.SaveList("9", store.ReadDenyList)
	person.SaveList("10", "Friends")
	next, failure = person.Store.NextLabelIdentifier(test.Context(), alice)
	require.NoError(test, failure)
	require.Equal(test, 11, next)
	missing, failure := person.Store.MissingLists(test.Context(), alice)
	require.NoError(test, failure)
	require.Equal(test, []string{store.WriteDenyList, store.ReadAllowList, store.WriteAllowList}, missing)
}

// A person who disconnects, or who logs out on the phone, leaves nothing, so that the next phone starts empty and with no write access
func TestNothingStaysAfterTheDevice(test *testing.T) {
	for name, remove := range map[string]func(sessionStore *store.Store, requestContext context.Context, ownerEmail string) error{
		"disconnect on the page": (*store.Store).Purge,
		"log out on the phone":   (*store.Store).LogOut,
	} {
		test.Run(name, func(test *testing.T) {
			person := newAlice(test)
			person.AllowWrites()
			person.SaveList("1", "Friends", family)
			require.NoError(test, person.Store.LinkDevice(test.Context(), alice, "15550100@s.whatsapp.net", "15550100:5@s.whatsapp.net"))
			outgoing, failure := person.Store.CreateOutgoingMessage(test.Context(), alice, family, "a private answer")
			require.NoError(test, failure)

			require.NoError(test, remove(person.Store, test.Context(), alice))
			require.NoError(test, person.Store.EnsureDevice(test.Context(), alice))
			require.Equal(test, everything{
				device:   database.Device{OwnerEmail: alice},
				chats:    []string{},
				messages: []string{},
				lists:    []string{},
				members:  map[string][]string{},
			}, readEverything(person))
			_, failure = person.Store.OutgoingMessage(test.Context(), outgoing.Identifier)
			require.ErrorIs(test, failure, store.ErrorNoSuchOutgoingMessage)
		})
	}
}

// A search finds the newest first, in any case, and only in the chat or the list that it names
func TestSearch(test *testing.T) {
	person := newAlice(test)
	person.SaveList("1", "Friends", family)
	person.SaveList("2", "Empty")

	require.Equal(test, []string{"hello work", "hello family"}, search(person, "HELLO", "", ""))
	require.Equal(test, []string{"hello family"}, search(person, "hello", family, ""))
	require.Equal(test, []string{"hello family"}, search(person, "hello", "", "Friends"))
	require.Empty(test, search(person, "hello", "", "Empty"))
	_, failure := person.Store.SearchMessages(test.Context(), alice, "hello", "", "No such list", 10)
	require.ErrorIs(test, failure, store.ErrorListMissing)
}

// The wildcards of LIKE in a search are plain characters
func TestSearchTakesWildcardsAsText(test *testing.T) {
	person := tests.NewPerson(test, tests.Store(test), alice)

	for identifier, text := range []string{"50% off", "500 people", "new_file", "new file", `C:\files`} {
		person.Receive(family, string(rune('a'+identifier)), text, identifier)
	}

	require.Equal(test, []string{"50% off"}, search(person, "50%", "", ""))
	require.Equal(test, []string{"new_file"}, search(person, "new_", "", ""))
	require.Equal(test, []string{`C:\files`}, search(person, `:\`, "", ""))
}

// The chats come newest first, by their name and their list, and a list never shows a chat outside the Read-allow list
func TestChats(test *testing.T) {
	person := newAlice(test)
	person.SaveList("1", "Friends", family, work)
	require.Equal(test, []string{work, family}, chats(person, "", ""))
	require.Equal(test, []string{family}, chats(person, "chat 15550001", ""))
	require.Equal(test, []string{work, family}, chats(person, "", "Friends"))

	person.SaveList("2", store.ReadAllowList, family)
	require.Equal(test, []string{family}, chats(person, "", "Friends"))
}

// The newest messages come oldest first, a message that comes two times stays as it was first, and one that its sender deleted goes
func TestRecentMessages(test *testing.T) {
	person := newAlice(test)
	person.Receive(family, "3", "second", 5)
	person.Receive(family, "4", "third", 6)
	person.Receive(family, "4", "third again", 7)
	require.Equal(test, []string{"second", "third"}, recent(person, family, 2))

	require.NoError(test, person.Store.RevokeMessage(test.Context(), alice, family, "4"))
	require.Equal(test, []string{"hello family", "second"}, recent(person, family, 2))
}

// The history comes after live messages, and neither moves a chat back in time nor takes its name away
func TestOldMessageKeepsTheChat(test *testing.T) {
	person := newAlice(test)
	require.NoError(test, person.Store.StoreMessage(test.Context(), database.InsertMessageParams{
		OwnerEmail:         alice,
		ChatJid:            work,
		WhatsappIdentifier: "0",
		Text:               "an old message",
		SentAt:             store.Timestamp(tests.Start.AddDate(0, -1, 0)),
	}, "", false))
	require.Equal(test, []string{work, family}, chats(person, "chat", ""))
}

// Every start gives the key of the first start, so that a restart signs out nobody
func TestSigningKeyStays(test *testing.T) {
	sessionStore := tests.Store(test)
	first, failure := sessionStore.SigningKey(test.Context())
	require.NoError(test, failure)
	require.Len(test, first, 32)
	second, failure := sessionStore.SigningKey(test.Context())
	require.NoError(test, failure)
	require.Equal(test, first, second)
}
