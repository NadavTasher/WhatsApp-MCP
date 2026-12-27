package tools

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"whatsapp-mcp/src/database"
	"whatsapp-mcp/src/store"
)

// The most chats that whatsapp_list_chats returns
const chatLimit = 500

// The arguments of whatsapp_list_chats
type ListChatsInput struct {
	// Text to find in the chat name, empty for every chat
	Query string `json:"query,omitempty" jsonschema:"Text to find in the chat name, empty for every chat"`
}

// The answer of whatsapp_list_chats
type ListChatsOutput struct {
	// The chats, newest first
	Chats []ChatView `json:"chats"`
}

// One chat as whatsapp_list_chats returns it
type ChatView struct {
	// The JID that the other tools take
	ChatJID string `json:"chat_jid"`

	// The name of the chat
	Name string `json:"name"`

	// group or private
	Type string `json:"type"`

	// send or read-only, from the lists of the chat
	Access string `json:"access"`

	// The time of the last message, empty for a chat with no messages
	LastMessageAt string `json:"last_message_at,omitempty"`
}

// The answer of whatsapp_list_chat_lists
type ChatListsOutput struct {
	// The names of the lists on the phone
	Names []string `json:"names"`
}

// The arguments of whatsapp_get_chats_in_list
type ChatsInListInput struct {
	// The name of the list
	List string `json:"list" jsonschema:"The name of the chat list, as whatsapp_list_chat_lists returns it"`
}

// The chats that the MCP may see, newest first
func (tools *Tools) listChats(requestContext context.Context, _ *mcp.CallToolRequest, input ListChatsInput) (*mcp.CallToolResult, ListChatsOutput, error) {
	// The chats of every list
	output, failure := tools.chats(requestContext, input.Query, "")

	return nil, output, failure
}

// The chats of one list that the MCP may see, newest first
func (tools *Tools) chatsInList(requestContext context.Context, _ *mcp.CallToolRequest, input ChatsInListInput) (*mcp.CallToolResult, ListChatsOutput, error) {
	// A list with no name would give every chat
	if input.List == "" {
		return nil, ListChatsOutput{}, ErrorInvalidArguments
	}

	// A list that the phone does not have is an error
	output, failure := tools.chats(requestContext, "", input.List)

	return nil, output, failure
}

// The names of the lists of the phone
func (tools *Tools) listChatLists(requestContext context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, ChatListsOutput, error) {
	// The assistant picks a list by its name
	names, failure := tools.store.ListNames(requestContext, tools.ownerEmail)

	if failure != nil {
		return nil, ChatListsOutput{}, failure
	}

	return nil, ChatListsOutput{
		Names: names,
	}, nil
}

// The chats that the MCP may see, newest first, with the query in their name, and only of the list when it has a name
func (tools *Tools) chats(requestContext context.Context, query string, listName string) (ListChatsOutput, error) {
	// The store leaves out each chat that the MCP may not see
	chats, failure := tools.store.Chats(requestContext, tools.ownerEmail, query, listName, chatLimit)

	if failure != nil {
		return ListChatsOutput{}, failure
	}

	// The write access of the owner and the lists of each chat, which set the access of the chat
	device, failure := tools.store.Device(requestContext, tools.ownerEmail)

	if failure != nil {
		return ListChatsOutput{}, failure
	}

	// The lists of all chats, in one query
	listNames, failure := tools.store.ChatListNamesOfOwner(requestContext, tools.ownerEmail)

	if failure != nil {
		return ListChatsOutput{}, failure
	}

	// One chat in the Write-allow list makes every chat outside it read-only
	writeAllowListUsed, failure := tools.store.WriteAllowListUsed(requestContext, tools.ownerEmail)

	if failure != nil {
		return ListChatsOutput{}, failure
	}

	// Never nil, because the assistant reads a JSON list
	output := ListChatsOutput{
		Chats: []ChatView{},
	}

	// Each chat with the access that its lists give it. The chats are readable, so only the values of the writes count.
	for _, chat := range chats {
		output.Chats = append(output.Chats, chatView(chat, store.Access{
			ListNames:          listNames[chat.Jid],
			WriteAllowListUsed: writeAllowListUsed,
			WriteAllowed:       device.WriteAllowed,
		}))
	}

	return output, nil
}

// The name of the chat, or its JID for a chat with no name
func chatTitle(chat database.Chat) string {
	// WhatsApp gives no name for some chats
	if chat.Name == "" {
		return chat.Jid
	}

	// The name of the group or of the contact
	return chat.Name
}

// The chat as whatsapp_list_chats returns it, with its access
func chatView(chat database.Chat, chatAccess store.Access) ChatView {
	// A private chat that takes messages, until the checks below
	view := ChatView{
		ChatJID: chat.Jid,
		Name:    chat.Name,
		Type:    "private",
		Access:  "send",
	}

	// A readable chat refuses a send when its lists do not allow it, or when the write access is off
	if !chatAccess.Writable() {
		view.Access = "read-only"
	}

	// The assistant sees if more than one person reads a message
	if chat.IsGroup {
		view.Type = "group"
	}

	// A chat with only a name has no message yet
	if chat.LastMessageAt.Valid {
		view.LastMessageAt = chat.LastMessageAt.Time.Format(time.RFC3339)
	}

	return view
}
