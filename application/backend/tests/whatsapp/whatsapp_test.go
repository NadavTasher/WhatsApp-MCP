package whatsapp_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/proto/waWeb"
	whatsmeowstore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"whatsapp-mcp/src/database"
	"whatsapp-mcp/src/whatsapp"
	"whatsapp-mcp/tests"
)

// The owner of the phone
const owner = "owner@example.com"

// The accounts and the group of the tests. WhatsApp names a person by the phone number or by a hidden identifier.
var (
	self          = types.NewJID("15550100", types.DefaultUserServer)
	selfHidden    = types.NewJID("900100", types.HiddenUserServer)
	contact       = types.NewJID("15550001", types.DefaultUserServer)
	contactHidden = types.NewJID("900001", types.HiddenUserServer)
	stranger      = types.NewJID("15550200", types.DefaultUserServer)
	group         = types.NewJID("120363", types.GroupServer)
)

// The open connection of a linked phone, with the person who owns it. A test plays the events of WhatsApp, with no network.
type phone struct {
	tests.Person
	*whatsapp.Connection

	// The clients of the worker, which have the connection
	clients *whatsapp.Clients

	// The session store of whatsmeow
	container *sqlstore.Container

	// The stored session of the phone
	session *whatsmeowstore.Device
}

// A phone that is linked and connected
func newPhone(test *testing.T) phone {
	test.Helper()
	databaseURL := tests.DatabaseURL(test)
	person := tests.NewPerson(test, tests.StoreAt(test, databaseURL), owner)
	container := tests.Sessions(test, databaseURL)
	device := withDevice(self, 5)
	require.NoError(test, person.Store.LinkDevice(test.Context(), owner, self.String(), device.String()))
	clients := whatsapp.NewClients(container, person.Store, "the queue of the worker")
	session := tests.Link(test, container, device, selfHidden)
	connection := clients.NewConnection(test.Context(), owner, session)
	clients.Register(connection)

	return phone{
		Person:     person,
		Connection: connection,
		clients:    clients,
		container:  container,
		session:    session,
	}
}

// The JID of one device of an account
func withDevice(account types.JID, number uint16) types.JID {
	account.Device = number

	return account
}

// The phone puts the chat in the list, which has number 7
func (phone phone) list(name string, chat types.JID) {
	phone.Handle(&events.LabelEdit{
		LabelID: "7",
		Action: &waSyncAction.LabelEditAction{
			Name: new(name),
		},
	})
	phone.member(chat, true)
}

// The phone puts the chat in list 7, or takes it out
func (phone phone) member(chat types.JID, labeled bool) {
	phone.Handle(&events.LabelAssociationChat{
		JID:     chat,
		LabelID: "7",
		Action: &waSyncAction.LabelAssociationAction{
			Labeled: new(labeled),
		},
	})
}

// The texts of every message that is stored, newest first
func (phone phone) texts() []string {
	phone.Test.Helper()
	messages, failure := phone.Store.SearchMessages(phone.Test.Context(), owner, "", "", "", 100)
	require.NoError(phone.Test, failure)
	texts := []string{}

	for _, message := range messages {
		texts = append(texts, message.Text)
	}

	return texts
}

// The stored device of the owner
func (phone phone) device() database.Device {
	phone.Test.Helper()
	device, failure := phone.Store.Device(phone.Test.Context(), owner)
	require.NoError(phone.Test, failure)

	return device
}

// True when the connection ended
func (phone phone) ended() bool {
	select {
	case <-phone.Done():
		return true
	default:
		return false
	}
}

// A plain text
func text(content string) *waE2E.Message {
	return &waE2E.Message{
		Conversation: new(content),
	}
}

// An edit of a message, in the envelope that WhatsApp sends
func edit(identifier string, content string) *waE2E.Message {
	return &waE2E.Message{
		EditedMessage: &waE2E.FutureProofMessage{
			Message: &waE2E.Message{
				ProtocolMessage: &waE2E.ProtocolMessage{
					Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
					Key: &waCommon.MessageKey{
						ID: new(identifier),
					},
					EditedMessage: text(content),
				},
			},
		},
	}
}

// A live message of the contact, as whatsmeow gives it: from one of their devices, with the hidden identifier and the phone number
func fromContact(identifier string, message *waE2E.Message) *events.Message {
	event := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{
				Chat:      contactHidden,
				Sender:    withDevice(contactHidden, 12),
				SenderAlt: withDevice(contact, 12),
			},
			ID:        identifier,
			PushName:  "Dana",
			Timestamp: tests.Start,
		},
		RawMessage: message,
	}

	return event.UnwrapRaw()
}

// A live message of the owner to the contact, from the phone
func toContact(identifier string, message *waE2E.Message) *events.Message {
	event := fromContact(identifier, message)
	event.Info.MessageSource = types.MessageSource{
		Chat:         contactHidden,
		Sender:       selfHidden,
		RecipientAlt: contact,
		IsFromMe:     true,
	}
	event.Info.PushName = "The owner"

	return event
}

// A live message of the contact in the group
func inGroup(identifier string, message *waE2E.Message) *events.Message {
	event := fromContact(identifier, message)
	event.Info.Chat, event.Info.IsGroup = group, true

	return event
}

// One message of the history, from the sender in a group, or from the other person when the sender is empty
func historyMessage(identifier string, sender string, message *waE2E.Message) *waHistorySync.HistorySyncMsg {
	return &waHistorySync.HistorySyncMsg{
		Message: &waWeb.WebMessageInfo{
			Key: &waCommon.MessageKey{
				ID: new(identifier),
			},
			Participant:      new(sender),
			MessageTimestamp: new(uint64(tests.Start.Unix())),
			Message:          message,
		},
	}
}

// The history of one chat
func history(conversation *waHistorySync.Conversation) *events.HistorySync {
	return &events.HistorySync{
		Data: &waHistorySync.HistorySync{
			Conversations: []*waHistorySync.Conversation{conversation},
		},
	}
}

// The messages of two people are one chat, by the phone number of the contact, also from each device and in both directions
func TestPrivateChat(test *testing.T) {
	phone := newPhone(test)
	require.NoError(test, phone.session.Contacts.PutContactName(test.Context(), contact, "Dana", "Dana of the address book"))
	phone.Handle(fromContact("1", text("a question")))
	phone.Handle(toContact("2", text("an answer")))

	chat, failure := phone.Store.ReadableChat(test.Context(), owner, contact.String())
	require.NoError(test, failure)
	require.Equal(test, "Dana of the address book", chat.Name)
	require.False(test, chat.IsGroup)
	messages, failure := phone.Store.RecentMessages(test.Context(), owner, contact.String(), 10)
	require.NoError(test, failure)
	require.Len(test, messages, 2)
	require.Equal(test, "Dana of the address book", messages[0].SenderName)
	require.False(test, messages[0].FromMe)
	require.Equal(test, self.String(), messages[1].SenderJid)
	require.True(test, messages[1].FromMe)
}

// A photo with no caption is still a message
func TestPhotoWithNoCaption(test *testing.T) {
	phone := newPhone(test)
	phone.Handle(fromContact("1", &waE2E.Message{
		ImageMessage: &waE2E.ImageMessage{},
	}))
	require.Equal(test, []string{""}, phone.texts())
}

// A group keeps its own name, not the name of a sender
func TestGroupChat(test *testing.T) {
	phone := newPhone(test)
	phone.Handle(inGroup("1", text("hello all")))

	chat, failure := phone.Store.ReadableChat(test.Context(), owner, group.String())
	require.NoError(test, failure)
	require.True(test, chat.IsGroup)
	require.Empty(test, chat.Name)
	messages, failure := phone.Store.RecentMessages(test.Context(), owner, group.String(), 10)
	require.NoError(test, failure)
	require.Equal(test, contact.String(), messages[0].SenderJid)
	require.Equal(test, "Dana", messages[0].SenderName)
}

// A delete for everyone removes the message, and an edit keeps the first text
func TestChangedMessage(test *testing.T) {
	phone := newPhone(test)
	phone.Handle(fromContact("1", text("the first text")))
	phone.Handle(fromContact("2", edit("1", "the second text")))
	require.Equal(test, []string{"the first text"}, phone.texts())

	phone.Handle(fromContact("3", &waE2E.Message{
		ProtocolMessage: &waE2E.ProtocolMessage{
			Type: waE2E.ProtocolMessage_REVOKE.Enum(),
			Key: &waCommon.MessageKey{
				ID: new("1"),
			},
		},
	}))
	require.Empty(test, phone.texts())
}

// Chats that are not for the assistant, and messages that nobody reads, are not stored
func TestIgnoredMessages(test *testing.T) {
	selfChat := toContact("1", text("a note"))
	selfChat.Info.Chat, selfChat.Info.RecipientAlt = selfHidden, types.EmptyJID
	status := fromContact("1", text("a status update"))
	status.Info.Chat = types.StatusBroadcastJID
	channel := fromContact("1", text("a channel"))
	channel.Info.Chat = types.NewJID("1", types.NewsletterServer)

	for name, event := range map[string]*events.Message{
		"the self-chat":   selfChat,
		"a status update": status,
		"a channel":       channel,
		"a key exchange": fromContact("1", &waE2E.Message{
			SenderKeyDistributionMessage: &waE2E.SenderKeyDistributionMessage{},
		}),
	} {
		test.Run(name, func(test *testing.T) {
			phone := newPhone(test)
			phone.Handle(event)
			require.Empty(test, phone.texts())
		})
	}
}

// The history gives the name of a group and its messages, also after one that whatsmeow cannot read, and the last text of an edited one
func TestHistory(test *testing.T) {
	phone := newPhone(test)
	phone.Handle(history(&waHistorySync.Conversation{
		ID:   new(group.String()),
		Name: new("Family"),
		Messages: []*waHistorySync.HistorySyncMsg{
			historyMessage("1", "", text("no sender")),
			historyMessage("2", contact.String(), text("a text")),
			historyMessage("3", contact.String(), edit("3", "an edited text")),
		},
	}))

	require.ElementsMatch(test, []string{"a text", "an edited text"}, phone.texts())
	chat, failure := phone.Store.ReadableChat(test.Context(), owner, group.String())
	require.NoError(test, failure)
	require.Equal(test, "Family", chat.Name)
}

// A Read-deny chat stays hidden, whichever of its two names WhatsApp uses for the list and for the messages, and when it learns that they are one person
func TestReadDenyListWithBothNames(test *testing.T) {
	learn := func(phone phone) {
		require.NoError(test, phone.container.LIDMap.PutLIDMapping(test.Context(), contactHidden, contact))
	}
	privateHistory := history(&waHistorySync.Conversation{
		ID:       new(contactHidden.String()),
		PnJID:    new(contact.String()),
		Messages: []*waHistorySync.HistorySyncMsg{historyMessage("1", "", text("secret"))},
	})

	for name, play := range map[string]func(phone phone){
		"known before the list": func(phone phone) {
			learn(phone)
			phone.Handle(fromContact("0", text("secret")))
			phone.list("Read-deny", contactHidden)
			phone.Handle(fromContact("1", text("secret")))
		},
		"known after the list": func(phone phone) {
			phone.list("Read-deny", contactHidden)
			learn(phone)
			phone.Handle(fromContact("1", text("secret")))
		},
		"the history tells it": func(phone phone) {
			phone.list("Read-deny", contact)
			phone.Handle(privateHistory)
		},
		"the history tells it after the list": func(phone phone) {
			phone.list("Read-deny", contactHidden)
			phone.Handle(privateHistory)
		},
	} {
		test.Run(name, func(test *testing.T) {
			phone := newPhone(test)
			play(phone)
			require.Empty(test, phone.texts())

			// Out of the list, the chat is stored again
			phone.member(contactHidden, false)
			phone.Handle(fromContact("2", text("not secret")))
			require.Equal(test, []string{"not secret"}, phone.texts())
		})
	}
}

// A logout on the phone deletes the messages, ends the connection with no error, and stores nothing of a history that still comes
func TestLogoutOnThePhone(test *testing.T) {
	phone := newPhone(test)
	phone.Handle(fromContact("1", text("before the logout")))
	require.True(test, phone.device().SyncedAt.Valid)
	phone.Handle(&events.LoggedOut{})
	phone.Handle(history(&waHistorySync.Conversation{
		ID:   new(group.String()),
		Name: new("Family"),
		Messages: []*waHistorySync.HistorySyncMsg{
			historyMessage("2", contact.String(), text("after the logout")),
		},
	}))

	chats, failure := phone.Store.Chats(test.Context(), owner, "", "", 10)
	require.NoError(test, failure)
	require.Empty(test, chats)
	require.Empty(test, phone.texts())
	require.False(test, phone.device().Jid.Valid)
	require.False(test, phone.device().SyncedAt.Valid)
	require.True(test, phone.ended())
	require.NoError(test, phone.Failure())
}

// A lost connection that whatsmeow opens again stays, and one that it gives up ends with an error, so that Temporal opens a new one
func TestLostConnection(test *testing.T) {
	cases := []struct {
		// The name of the case
		name string

		// The event of whatsmeow
		event any

		// True when the connection ends
		ends bool
	}{
		{name: "the network is down", event: &events.Disconnected{}},
		{name: "a ban for some time", event: &events.TemporaryBan{}, ends: true},
		{name: "an old client", event: &events.ClientOutdated{}, ends: true},
		{name: "a refused connection", event: &events.ConnectFailure{Reason: events.ConnectFailureGeneric}, ends: true},
	}

	for _, testCase := range cases {
		test.Run(testCase.name, func(test *testing.T) {
			phone := newPhone(test)
			require.True(test, phone.device().Connected)
			phone.Handle(testCase.event)
			require.False(test, phone.device().Connected)
			require.False(test, phone.device().SyncedAt.Valid)
			require.Equal(test, testCase.ends, phone.ended())
			require.Equal(test, testCase.ends, phone.Failure() != nil)
		})
	}
}

// Another client of the same device ends the connection with its own error, and keeps the messages
func TestReplacedConnection(test *testing.T) {
	phone := newPhone(test)
	phone.Handle(fromContact("1", text("a text")))
	phone.Handle(&events.StreamReplaced{})
	require.True(test, phone.ended())
	require.ErrorIs(test, phone.Failure(), whatsapp.ErrorStreamReplaced)
	require.Equal(test, []string{"a text"}, phone.texts())
}

// A pairing with no scan ends the connection and takes the dead code off the page, and a scan ends nothing
func TestPairing(test *testing.T) {
	for _, last := range []whatsmeow.QRChannelItem{whatsmeow.QRChannelSuccess, whatsmeow.QRChannelTimeout} {
		test.Run(last.Event, func(test *testing.T) {
			phone := newPhone(test)
			codes := make(chan whatsmeow.QRChannelItem, 2)
			codes <- whatsmeow.QRChannelItem{Event: "code", Code: "the code"}
			codes <- last
			close(codes)
			phone.WatchQRCodes(codes)

			if last == whatsmeow.QRChannelSuccess {
				require.False(test, phone.ended())
				require.Equal(test, "the code", phone.device().QrCode.String)
				return
			}

			require.ErrorIs(test, phone.Failure(), whatsapp.ErrorPairingEnded)
			require.False(test, phone.device().QrCode.Valid)
		})
	}
}

// A scan saves the account, and the device that a later start opens
func TestScan(test *testing.T) {
	phone := newPhone(test)
	phone.Handle(&events.PairSuccess{ID: withDevice(stranger, 8)})
	require.Equal(test, stranger.String(), phone.device().Jid.String)
	require.Equal(test, withDevice(stranger, 8).String(), phone.device().DeviceJid.String)
}

// An account has one owner: another person cannot pair it, and a connection of theirs ends and leaves the session of the owner
func TestOneOwnerForEachAccount(test *testing.T) {
	phone := newPhone(test)
	other := tests.NewPerson(test, phone.Store, "other@example.com")
	connection := phone.clients.NewConnection(test.Context(), other.Email, tests.Link(test, phone.container, withDevice(self, 6), selfHidden))
	require.False(test, connection.MayPair(withDevice(self, 6), "", ""))
	device, failure := phone.Store.Device(test.Context(), other.Email)
	require.NoError(test, failure)
	require.True(test, device.AccountTaken)
	require.False(test, phone.device().AccountTaken)

	// Each person can pair their own phone
	require.True(test, connection.MayPair(withDevice(stranger, 6), "", ""))
	require.True(test, phone.MayPair(withDevice(self, 6), "", ""))

	connection.Handle(&events.Connected{})
	<-connection.Done()
	require.Error(test, connection.Failure())
	session, failure := phone.container.GetDevice(test.Context(), withDevice(self, 5))
	require.NoError(test, failure)
	require.NotNil(test, session)

	// After a disconnect of the owner, the other person can pair the account
	require.NoError(test, phone.Store.LogOut(test.Context(), owner))
	require.True(test, connection.MayPair(withDevice(self, 6), "", ""))
}

// A disconnect on the page also ends a pairing that nobody finished
func TestLogOutInPairing(test *testing.T) {
	phone := newPhone(test)
	phone.Connection = phone.clients.NewConnection(test.Context(), owner, phone.container.NewDevice())
	phone.clients.Register(phone.Connection)
	require.NoError(test, phone.clients.LogOut(test.Context(), owner))
	require.True(test, phone.ended())
}

// A disconnect on the page works with no network: the session goes, the connection ends, and nothing is stored after it
func TestLogOutWithNoNetwork(test *testing.T) {
	phone := newPhone(test)
	require.NoError(test, phone.clients.LogOut(test.Context(), owner))

	require.True(test, phone.ended())
	require.NoError(test, phone.Failure())
	devices, failure := phone.container.GetAllDevices(test.Context())
	require.NoError(test, failure)
	require.Empty(test, devices)
	phone.Handle(fromContact("1", text("after the disconnect")))
	require.Empty(test, phone.texts())
}

// A start opens the session of the owner, never one of another account, and starts empty when the session is gone
func TestResumeDevice(test *testing.T) {
	phone := newPhone(test)
	newest := withDevice(self, 9)
	tests.Link(test, phone.container, withDevice(self, 2), selfHidden)
	tests.Link(test, phone.container, newest, selfHidden)
	tests.Link(test, phone.container, withDevice(stranger, 30), types.EmptyJID)
	device := phone.device()
	resumed, failure := phone.clients.ResumeDevice(test.Context(), owner, device)
	require.NoError(test, failure)
	require.Equal(test, withDevice(self, 5), *resumed.ID)

	// A row with no device number takes the newest session of the account
	device.DeviceJid.Valid = false
	resumed, failure = phone.clients.ResumeDevice(test.Context(), owner, device)
	require.NoError(test, failure)
	require.Equal(test, newest, *resumed.ID)

	// The connection removes the other sessions of the account, and keeps the other account
	require.NoError(test, phone.RemoveOldSessions())
	sessions, failure := phone.container.GetAllDevices(test.Context())
	require.NoError(test, failure)
	left := []types.JID{}

	for _, session := range sessions {
		left = append(left, *session.ID)
	}

	require.ElementsMatch(test, []types.JID{withDevice(self, 5), withDevice(stranger, 30)}, left)

	// With no session the owner pairs again, and the messages of the old pairing go
	phone.Handle(fromContact("1", text("a text")))
	require.NoError(test, phone.session.Delete(test.Context()))
	resumed, failure = phone.clients.ResumeDevice(test.Context(), owner, phone.device())
	require.NoError(test, failure)
	require.Nil(test, resumed.ID)
	require.Empty(test, phone.texts())
}

// An old connection that closes late does not take away the new one of the same owner
func TestCloseKeepsANewerConnection(test *testing.T) {
	phone := newPhone(test)
	newer := phone.clients.NewConnection(test.Context(), owner, phone.session)
	phone.clients.Register(newer)
	phone.clients.Close(phone.Connection)
	found, failure := phone.clients.Connection(owner)
	require.NoError(test, failure)
	require.Same(test, newer, found)
}
