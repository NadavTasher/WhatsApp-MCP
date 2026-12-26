package tests

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"whatsapp-mcp/src/database"
	"whatsapp-mcp/src/store"
)

// The time of the first message of each test
var Start = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

// One person of the server, whose phone a test plays
type Person struct {
	// The test that fails when a step fails
	Test *testing.T

	// The tables, which all people share
	Store *store.Store

	// The email of the person
	Email string
}

// A person who opened the page for the first time
func NewPerson(test *testing.T, sessionStore *store.Store, email string) Person {
	test.Helper()
	require.NoError(test, sessionStore.EnsureDevice(test.Context(), email))

	return Person{
		Test:  test,
		Store: sessionStore,
		Email: email,
	}
}

// The phone gets a text in the chat, some minutes after the first message of the test
func (person Person) Receive(chatJID string, identifier string, text string, minutes int) {
	person.Test.Helper()
	require.NoError(person.Test, person.Store.StoreMessage(person.Test.Context(), database.InsertMessageParams{
		OwnerEmail:         person.Email,
		ChatJid:            chatJID,
		WhatsappIdentifier: identifier,
		SenderJid:          chatJID,
		SenderName:         "Sender",
		Text:               text,
		SentAt:             store.Timestamp(Start.Add(time.Duration(minutes) * time.Minute)),
	}, "Chat "+chatJID, false))
}

// The phone has a list with the name, and puts the chats in it
func (person Person) SaveList(labelIdentifier string, name string, chatJIDs ...string) {
	person.Test.Helper()
	require.NoError(person.Test, person.Store.SaveChatList(person.Test.Context(), person.Email, labelIdentifier, name, false))

	for _, chatJID := range chatJIDs {
		require.NoError(person.Test, person.Store.SaveChatListMember(person.Test.Context(), person.Email, labelIdentifier, chatJID, true))
	}
}

// The phone takes the chat out of the list
func (person Person) LeaveList(labelIdentifier string, chatJID string) {
	person.Test.Helper()
	require.NoError(person.Test, person.Store.SaveChatListMember(person.Test.Context(), person.Email, labelIdentifier, chatJID, false))
}

// The person turns the write access on
func (person Person) AllowWrites() {
	person.Test.Helper()
	require.NoError(person.Test, person.Store.SetWriteAllowed(person.Test.Context(), person.Email, true))
}
