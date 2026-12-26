package tools

import (
	"context"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"whatsapp-mcp/src/database"
)

// The most messages that whatsapp_get_recent_messages and whatsapp_search_messages return
const messageLimit = 500

// The default number of messages of whatsapp_get_recent_messages and whatsapp_search_messages
const defaultMessageLimit = 30

// The shortest and the longest text that whatsapp_search_messages takes
const searchTextMinimum = 2
const searchTextMaximum = 100

// The arguments of whatsapp_get_recent_messages
type RecentMessagesInput struct {
	// The JID of the chat, as whatsapp_list_chats returns it
	ChatJID string `json:"chat_jid" jsonschema:"The JID of the chat, as whatsapp_list_chats returns it"`

	// How many of the newest messages
	Limit int32 `json:"limit,omitempty" jsonschema:"How many of the newest messages, 1 to 500"`
}

// The arguments of whatsapp_search_messages
type SearchMessagesInput struct {
	// The text to find
	Query string `json:"query" jsonschema:"The text to find, 2 to 100 characters"`

	// One chat to search in, empty for every chat
	ChatJID string `json:"chat_jid,omitempty" jsonschema:"Search only this chat, by its JID as whatsapp_list_chats returns it"`

	// Only the chats of this list, empty for every chat
	List string `json:"list,omitempty" jsonschema:"Search only the chats of this chat list, as whatsapp_list_chat_lists returns it"`

	// How many of the newest matches
	Limit int32 `json:"limit,omitempty" jsonschema:"How many of the newest matches, 1 to 500"`
}

// The answer of whatsapp_get_recent_messages and whatsapp_search_messages
type MessagesOutput struct {
	// The messages
	Messages []MessageView `json:"messages"`

	// The note that the text is untrusted
	Note string `json:"note"`
}

// One message as the tools return it
type MessageView struct {
	// The JID of the chat
	ChatJID string `json:"chat_jid"`

	// The name of the sender, me for a message of the owner
	Sender string `json:"sender"`

	// The time of the message
	SentAt string `json:"sent_at"`

	// The text, or the caption of the media
	Text string `json:"text"`

	// The kind of media, empty for text
	MediaType string `json:"media_type,omitempty"`
}

// The newest messages of one chat, oldest first
func (tools *Tools) recentMessages(requestContext context.Context, _ *mcp.CallToolRequest, input RecentMessagesInput) (*mcp.CallToolResult, MessagesOutput, error) {
	// The number of messages that the assistant asked for
	limit, failure := messageCount(input.Limit)

	if failure != nil {
		return nil, MessagesOutput{}, failure
	}

	// A hidden chat fails here, as a chat that does not exist
	messages, failure := tools.store.RecentMessages(requestContext, tools.ownerEmail, input.ChatJID, limit)

	if failure != nil {
		return nil, MessagesOutput{}, failure
	}

	return nil, messagesOutput(messages), nil
}

// The newest messages with the text
func (tools *Tools) searchMessages(requestContext context.Context, _ *mcp.CallToolRequest, input SearchMessagesInput) (*mcp.CallToolResult, MessagesOutput, error) {
	// A short text matches too much, and a long one is not a search
	if !searchTextValid(input.Query) {
		return nil, MessagesOutput{}, ErrorInvalidArguments
	}

	// The number of matches that the assistant asked for
	limit, failure := messageCount(input.Limit)

	if failure != nil {
		return nil, MessagesOutput{}, failure
	}

	// Only the chats that the MCP may see
	messages, failure := tools.store.SearchMessages(requestContext, tools.ownerEmail, input.Query, input.ChatJID, input.List, limit)

	if failure != nil {
		return nil, MessagesOutput{}, failure
	}

	return nil, messagesOutput(messages), nil
}

// The number of messages of a tool, 30 when it is not given
func messageCount(limit int32) (int32, error) {
	// No limit takes the default
	if limit == 0 {
		return defaultMessageLimit, nil
	}

	// A negative or a too large limit is not valid
	if limit < 1 || limit > messageLimit {
		return 0, ErrorInvalidArguments
	}

	// The limit of the assistant
	return limit, nil
}

// True for a text that a search takes. The limits count characters, because a Hebrew character has 2 bytes.
func searchTextValid(text string) bool {
	// The characters, not the bytes
	length := utf8.RuneCountInString(text)

	return length >= searchTextMinimum && length <= searchTextMaximum
}

// The messages as the tools return them, with the note that the text is untrusted
func messagesOutput(messages []database.Message) MessagesOutput {
	// Each answer with message text has the note
	output := MessagesOutput{
		Messages: []MessageView{},
		Note:     untrustedNote,
	}

	// The order of the store stays
	for _, message := range messages {
		// The messages of the owner show as me
		sender := message.SenderName

		if message.FromMe {
			sender = "me"
		}

		// The assistant gets the JID of the chat for its next call
		output.Messages = append(output.Messages, MessageView{
			ChatJID:   message.ChatJid,
			Sender:    sender,
			SentAt:    message.SentAt.Time.Format(time.RFC3339),
			Text:      message.Text,
			MediaType: message.MediaType,
		})
	}

	return output
}
