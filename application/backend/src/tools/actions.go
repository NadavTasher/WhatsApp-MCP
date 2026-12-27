package tools

import (
	"context"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"whatsapp-mcp/src/activities"
	"whatsapp-mcp/src/store"
)

// The longest message that whatsapp_send_message takes
const textLimit = 4000

// How long a tool waits for the activity that it started,
// shorter than the 30 seconds that the sign-in proxy and the load balancer give a request
const activityWaitTimeout = 20 * time.Second

// The arguments of whatsapp_send_message
type SendMessageInput struct {
	// The JID of the chat, as whatsapp_list_chats returns it
	ChatJID string `json:"chat_jid" jsonschema:"The JID of the chat, as whatsapp_list_chats returns it"`

	// The text to send
	Text string `json:"text" jsonschema:"The text to send, at most 4000 characters"`
}

// The arguments of whatsapp_add_chat_to_list
type AddChatToListInput struct {
	// The JID of the chat, as whatsapp_list_chats returns it
	ChatJID string `json:"chat_jid" jsonschema:"The JID of the chat, as whatsapp_list_chats returns it"`

	// The list of the rules
	List string `json:"list" jsonschema:"Read-deny or Write-deny"`
}

// The answer of whatsapp_add_chat_to_list
type AddChatToListOutput struct {
	// added, or pending when the phone did not answer in time
	State string `json:"state"`
}

// The answer of whatsapp_send_message
type SendMessageOutput struct {
	// sent, or pending when the worker did not answer in time
	State string `json:"state"`
}

// Puts a chat in a list of the rules on the phone, through the worker, which holds the WhatsApp client
func (tools *Tools) addChatToList(requestContext context.Context, _ *mcp.CallToolRequest, input AddChatToListInput) (*mcp.CallToolResult, AddChatToListOutput, error) {
	// The assistant can only add to a list that takes rights away
	if !slices.Contains(store.AddableListNames, input.List) {
		return nil, AddChatToListOutput{}, ErrorInvalidArguments
	}

	// A chat that the assistant cannot see does not exist for it
	_, failure := tools.store.ReadableChat(requestContext, tools.ownerEmail, input.ChatJID)

	if failure != nil {
		return nil, AddChatToListOutput{}, failure
	}

	// Only the worker can change the phone
	run, failure := tools.activities.AddChatToList(requestContext, activities.AddChatToListInput{
		OwnerEmail: tools.ownerEmail,
		ChatJID:    input.ChatJID,
		ListName:   input.List,
	})

	if failure != nil {
		return nil, AddChatToListOutput{}, failure
	}

	// The change of the phone takes a few seconds
	waitContext, cancel := context.WithTimeout(requestContext, activityWaitTimeout)
	defer cancel()

	// The end of the activity, or of the wait
	failure = run.Get(waitContext, nil)

	// The change still runs
	if activities.StillRuns(failure) {
		return nil, AddChatToListOutput{
			State: "pending, the chat is added in the next minute or not at all",
		}, nil
	}

	if failure != nil {
		return nil, AddChatToListOutput{}, failure
	}

	// The phone and the store have the chat in the list
	return nil, AddChatToListOutput{
		State: "added",
	}, nil
}

// Sends a message through the worker, which holds the WhatsApp client
func (tools *Tools) sendMessage(requestContext context.Context, _ *mcp.CallToolRequest, input SendMessageInput) (*mcp.CallToolResult, SendMessageOutput, error) {
	// An empty or a very long message is not sent
	if input.Text == "" || utf8.RuneCountInString(input.Text) > textLimit {
		return nil, SendMessageOutput{}, ErrorInvalidArguments
	}

	// The rules of the chat as they are now, and the activity checks them again before the send
	writable, failure := tools.store.ChatWritable(requestContext, tools.ownerEmail, input.ChatJID)

	if failure != nil {
		return nil, SendMessageOutput{}, failure
	}

	// No message goes out with the write access off, or to a chat of the Write-deny list or the Read-deny list
	if !writable {
		return nil, SendMessageOutput{}, activities.ErrorSendNotAllowed
	}

	// The activity gets only the identifier, so that Temporal never stores the text
	outgoingMessage, failure := tools.store.CreateOutgoingMessage(requestContext, tools.ownerEmail, input.ChatJID, input.Text)

	if failure != nil {
		return nil, SendMessageOutput{}, failure
	}

	// One activity for each message, so that no message goes out two times
	run, failure := tools.activities.Send(requestContext, tools.ownerEmail, outgoingMessage.Identifier)

	if failure != nil {
		return nil, SendMessageOutput{}, failure
	}

	// A send takes a few seconds
	waitContext, cancel := context.WithTimeout(requestContext, activityWaitTimeout)
	defer cancel()

	// The end of the activity, or of the wait
	failure = run.Get(waitContext, nil)

	// The send still runs: the assistant must not send the message again
	if activities.StillRuns(failure) {
		return nil, SendMessageOutput{
			State: "pending, it goes out in the next minute or not at all, do not send it again",
		}, nil
	}

	if failure != nil {
		return nil, SendMessageOutput{}, failure
	}

	// WhatsApp has the message
	return nil, SendMessageOutput{
		State: "sent",
	}, nil
}
