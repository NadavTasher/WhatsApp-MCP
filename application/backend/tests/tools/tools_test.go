package tools_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/mocks"

	"whatsapp-mcp/src/activities"
	"whatsapp-mcp/src/database"
	"whatsapp-mcp/src/store"
	"whatsapp-mcp/src/tools"
	"whatsapp-mcp/tests"
)

// The owner of the assistant
const owner = "owner@example.com"

// Two chats of the phone
const (
	family = "15550001@s.whatsapp.net"
	work   = "15550002@s.whatsapp.net"
)

// The text of the message in the family chat
const familyText = "שלום לכולם"

// An assistant that is connected to the tools of its owner
type assistant struct {
	tests.Person

	// The MCP session of the assistant
	session *mcp.ClientSession

	// The Temporal client behind the tools, which records the started activities
	temporalClient *mocks.Client
}

// An assistant whose owner has one message in each of the two chats, and whose activities end with the failure
func newAssistant(test *testing.T, activityFailure error) assistant {
	test.Helper()
	person := tests.NewPerson(test, tests.Store(test), owner)
	person.Receive(family, "1", familyText, 0)
	person.Receive(work, "2", "hello work", 1)
	temporalClient := tests.TemporalClient(activityFailure)

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	_, failure := tools.NewServer(owner, person.Store, &activities.Client{
		Temporal: temporalClient,
		Store:    person.Store,
	}, "https://whatsapp-mcp.example.com").Connect(test.Context(), serverTransport, nil)
	require.NoError(test, failure)
	session, failure := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(test.Context(), clientTransport, nil)
	require.NoError(test, failure)
	test.Cleanup(func() {
		require.NoError(test, session.Close())
	})

	return assistant{
		Person:         person,
		session:        session,
		temporalClient: temporalClient,
	}
}

// The arguments of a tool
type arguments map[string]any

// Calls the tool, reads its answer into the output, and gives true when the tool refused
func (assistant assistant) call(tool string, input arguments, output any) bool {
	assistant.Test.Helper()
	result, failure := assistant.session.CallTool(assistant.Test.Context(), &mcp.CallToolParams{
		Name:      tool,
		Arguments: input,
	})
	require.NoError(assistant.Test, failure)

	if result.IsError {
		return true
	}

	answer, failure := json.Marshal(result.StructuredContent)
	require.NoError(assistant.Test, failure)
	require.NoError(assistant.Test, json.Unmarshal(answer, output))

	return false
}

// True when the tool refuses the arguments
func (assistant assistant) refuses(tool string, input arguments) bool {
	assistant.Test.Helper()
	return assistant.call(tool, input, &map[string]any{})
}

// The JIDs of the chats of a tool that lists chats
func (assistant assistant) chats(tool string, input arguments) []string {
	assistant.Test.Helper()
	output := tools.ListChatsOutput{}
	require.False(assistant.Test, assistant.call(tool, input, &output))
	jids := []string{}

	for _, chat := range output.Chats {
		jids = append(jids, chat.ChatJID)
	}

	return jids
}

// The texts of the messages of a tool that gives messages
func (assistant assistant) texts(tool string, input arguments) []string {
	assistant.Test.Helper()
	output := tools.MessagesOutput{}
	require.False(assistant.Test, assistant.call(tool, input, &output))
	texts := []string{}

	for _, message := range output.Messages {
		texts = append(texts, message.Text)
	}

	return texts
}

// A message goes out only with the write access on, to a chat that no list blocks, with a text that is not empty or too long
func TestSendMessage(test *testing.T) {
	cases := []struct {
		// The name of the case
		name string

		// True when the owner turned the write access on
		writeAllowed bool

		// The list that holds the chat, or empty
		list string

		// The text of the message
		text string

		// True when the message goes out
		sent bool
	}{
		{name: "write access is off for a new owner", text: "hello"},
		{name: "write access is on", writeAllowed: true, text: "hello", sent: true},
		{name: "a Write-deny chat", writeAllowed: true, list: store.WriteDenyList, text: "hello"},
		{name: "a Read-deny chat", writeAllowed: true, list: store.ReadDenyList, text: "hello"},
		{name: "an empty text", writeAllowed: true},
		{name: "4000 characters of 2 bytes", writeAllowed: true, text: strings.Repeat("ש", 4000), sent: true},
		{name: "4001 characters", writeAllowed: true, text: strings.Repeat("a", 4001)},
	}

	for _, testCase := range cases {
		test.Run(testCase.name, func(test *testing.T) {
			assistant := newAssistant(test, nil)

			if testCase.writeAllowed {
				assistant.AllowWrites()
			}

			if testCase.list != "" {
				assistant.SaveList("1", testCase.list, family)
			}

			refused := assistant.refuses("whatsapp_send_message", arguments{"chat_jid": family, "text": testCase.text})
			require.Equal(test, !testCase.sent, refused)

			if !testCase.sent {
				require.Empty(test, assistant.temporalClient.Calls)
				return
			}

			// The activity gets the key of the stored message
			require.Len(test, assistant.temporalClient.Calls, 1)
			call := assistant.temporalClient.Calls[0].Arguments
			outgoing, failure := assistant.Store.OutgoingMessage(test.Context(), call.Get(3).(int64))
			require.NoError(test, failure)
			require.Equal(test, owner, outgoing.OwnerEmail)
			require.Equal(test, family, outgoing.ChatJid)
			require.Equal(test, testCase.text, outgoing.Text)
		})
	}
}

// The assistant can only block itself from a chat that it sees. It cannot use the Read-allow or the Write-allow list, where a chat could open itself.
func TestAddChatToList(test *testing.T) {
	cases := []struct {
		// The name of the case
		name string

		// The list that the assistant names
		list string

		// The chat that the assistant names
		chatJID string

		// True when the chat is added
		added bool
	}{
		{name: "Read-deny", list: store.ReadDenyList, chatJID: family, added: true},
		{name: "Write-deny", list: store.WriteDenyList, chatJID: family, added: true},
		{name: "Read-allow", list: store.ReadAllowList, chatJID: family},
		{name: "Write-allow", list: store.WriteAllowList, chatJID: family},
		{name: "a list of the person", list: "Friends", chatJID: family},
		{name: "a hidden chat", list: store.WriteDenyList, chatJID: work},
	}

	for _, testCase := range cases {
		test.Run(testCase.name, func(test *testing.T) {
			assistant := newAssistant(test, nil)
			assistant.SaveList("1", store.ReadDenyList, work)
			assistant.SaveList("2", "Friends")
			refused := assistant.refuses("whatsapp_add_chat_to_list", arguments{"chat_jid": testCase.chatJID, "list": testCase.list})
			require.Equal(test, !testCase.added, refused)

			if !testCase.added {
				require.Empty(test, assistant.temporalClient.Calls)
				return
			}

			require.Len(test, assistant.temporalClient.Calls, 1)
			require.Equal(test, activities.AddChatToListInput{
				OwnerEmail: owner,
				ChatJID:    family,
				ListName:   testCase.list,
			}, assistant.temporalClient.Calls[0].Arguments.Get(3))
		})
	}
}

// A write that failed is an error, and one that still runs is pending, so that the assistant never sends a message two times
func TestUnfinishedWrite(test *testing.T) {
	writes := map[string]arguments{
		"whatsapp_send_message":     {"chat_jid": family, "text": "hello"},
		"whatsapp_add_chat_to_list": {"chat_jid": family, "list": store.ReadDenyList},
	}

	for tool, input := range writes {
		test.Run(tool, func(test *testing.T) {
			failed := newAssistant(test, errors.New("whatsapp is not connected"))
			failed.AllowWrites()
			require.True(test, failed.refuses(tool, input))

			waiting := newAssistant(test, serviceerror.NewDeadlineExceeded("context deadline exceeded"))
			waiting.AllowWrites()
			output := struct {
				State string `json:"state"`
			}{}
			require.False(test, waiting.call(tool, input, &output))
			require.Contains(test, output.State, "pending")
		})
	}
}

// No tool that reads gives a hidden chat or its message, and each one gives a chat that is not hidden
func TestReadToolsHideChats(test *testing.T) {
	reads := []struct {
		// The name of the tool
		tool string

		// The arguments, which find the family chat
		input arguments
	}{
		{tool: "whatsapp_list_chats", input: arguments{}},
		{tool: "whatsapp_get_chats_in_list", input: arguments{"list": "Friends"}},
		{tool: "whatsapp_get_recent_messages", input: arguments{"chat_jid": family}},
		{tool: "whatsapp_search_messages", input: arguments{"query": familyText}},
		{tool: "search", input: arguments{"query": familyText}},
		{tool: "fetch", input: arguments{"id": family}},
	}

	for _, read := range reads {
		test.Run(read.tool, func(test *testing.T) {
			assistant := newAssistant(test, nil)
			assistant.SaveList("1", "Friends", family)
			answer := map[string]any{}
			require.False(test, assistant.call(read.tool, read.input, &answer))
			text, failure := json.Marshal(answer)
			require.NoError(test, failure)
			require.Contains(test, string(text), family)

			// The self-chat keeps its messages in the store, so only the tool hides it
			require.NoError(test, assistant.Store.LinkDevice(test.Context(), owner, family, family))
			answer = map[string]any{}
			assistant.call(read.tool, read.input, &answer)
			text, failure = json.Marshal(answer)
			require.NoError(test, failure)
			require.NotContains(test, string(text), family)
			require.NotContains(test, string(text), familyText)
		})
	}
}

// Each filter of the tools gives only the chats and the messages that it names
func TestFilters(test *testing.T) {
	assistant := newAssistant(test, nil)
	assistant.SaveList("1", "Friends", family)

	require.Equal(test, []string{work, family}, assistant.chats("whatsapp_list_chats", arguments{}))
	require.Equal(test, []string{family}, assistant.chats("whatsapp_list_chats", arguments{"query": "15550001"}))
	require.Equal(test, []string{family}, assistant.chats("whatsapp_get_chats_in_list", arguments{"list": "Friends"}))
	require.True(test, assistant.refuses("whatsapp_get_chats_in_list", arguments{"list": ""}))

	assistant.Receive(family, "3", "hello family", 2)
	require.Equal(test, []string{"hello family", "hello work"}, assistant.texts("whatsapp_search_messages", arguments{"query": "hello"}))
	require.Equal(test, []string{"hello work"}, assistant.texts("whatsapp_search_messages", arguments{"query": "hello", "chat_jid": work}))
	require.Equal(test, []string{"hello family"}, assistant.texts("whatsapp_search_messages", arguments{"query": "hello", "list": "Friends"}))
}

// The access of a chat says what a send to it does
func TestChatAccess(test *testing.T) {
	assistant := newAssistant(test, nil)
	assistant.SaveList("1", store.WriteDenyList, family)
	access := func() map[string]string {
		output := tools.ListChatsOutput{}
		require.False(test, assistant.call("whatsapp_list_chats", arguments{}, &output))
		access := map[string]string{}

		for _, chat := range output.Chats {
			access[chat.ChatJID] = chat.Access
		}

		return access
	}

	require.Equal(test, map[string]string{family: "read-only", work: "read-only"}, access())
	assistant.AllowWrites()
	require.Equal(test, map[string]string{family: "read-only", work: "send"}, access())

	// An empty Write-allow list changes nothing, and one chat in it refuses the writes to the others
	assistant.SaveList("1", "Friends", family)
	assistant.SaveList("2", store.WriteAllowList)
	require.Equal(test, map[string]string{family: "send", work: "send"}, access())
	assistant.SaveList("2", store.WriteAllowList, family)
	require.Equal(test, map[string]string{family: "send", work: "read-only"}, access())
	require.True(test, assistant.refuses("whatsapp_send_message", arguments{"chat_jid": work, "text": "hello"}))
	require.False(test, assistant.refuses("whatsapp_send_message", arguments{"chat_jid": family, "text": "hello"}))
}

// The limits of a search count characters, not bytes, so that a text in Hebrew gets the same limit
func TestSearchTextLimits(test *testing.T) {
	assistant := newAssistant(test, nil)

	for _, tool := range []string{"whatsapp_search_messages", "search"} {
		require.True(test, assistant.refuses(tool, arguments{"query": "ש"}), tool)
		require.False(test, assistant.refuses(tool, arguments{"query": "של"}), tool)
		require.False(test, assistant.refuses(tool, arguments{"query": strings.Repeat("ש", 100)}), tool)
		require.True(test, assistant.refuses(tool, arguments{"query": strings.Repeat("a", 101)}), tool)
	}
}

// The number of messages is 1 to 500
func TestMessageLimits(test *testing.T) {
	assistant := newAssistant(test, nil)
	assistant.Receive(work, "3", "the newest", 2)
	require.Equal(test, []string{"the newest"}, assistant.texts("whatsapp_get_recent_messages", arguments{"chat_jid": work, "limit": 1}))
	require.Equal(test, []string{"hello work", "the newest"}, assistant.texts("whatsapp_get_recent_messages", arguments{"chat_jid": work}))

	for _, limit := range []int{-1, 501} {
		require.True(test, assistant.refuses("whatsapp_get_recent_messages", arguments{"chat_jid": work, "limit": limit}), limit)
	}
}

// ChatGPT gets one result for each chat, newest first, and reads the chat with its identifier. The messages of the owner show as me.
func TestSearchAndFetch(test *testing.T) {
	assistant := newAssistant(test, nil)
	assistant.Receive(family, "3", "hello family", 2)
	require.NoError(test, assistant.Store.StoreMessage(test.Context(), database.InsertMessageParams{
		OwnerEmail:         owner,
		ChatJid:            work,
		WhatsappIdentifier: "4",
		SenderName:         "The name of the owner",
		Text:               "hello again",
		SentAt:             store.Timestamp(tests.Start.AddDate(0, 0, 1)),
		FromMe:             true,
	}, "", false))

	found := tools.SearchOutput{}
	require.False(test, assistant.call("search", arguments{"query": "hello"}, &found))
	require.Len(test, found.Results, 2)
	require.Equal(test, work, found.Results[0].ID)
	require.Equal(test, family, found.Results[1].ID)

	fetched := tools.FetchOutput{}
	require.False(test, assistant.call("fetch", arguments{"id": found.Results[0].ID}, &fetched))
	require.Regexp(test, `^\S+ Sender: hello work\n\S+ me: hello again$`, fetched.Text)
}
