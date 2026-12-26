package tools

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The most chats that search gives, and the messages of a chat that fetch gives
const searchResultLimit = 20
const fetchMessageLimit = 100

// The matches that search reads, to find the chats of its results
const searchMessageLimit = 200

// The arguments of search, the tool of the ChatGPT connectors
type SearchInput struct {
	// The text to find
	Query string `json:"query" jsonschema:"The text to find in the messages, 2 to 100 characters"`
}

// The answer of search, in the shape that ChatGPT reads
type SearchOutput struct {
	// One result for each chat with a match, newest first
	Results []SearchResult `json:"results"`
}

// One chat with a match
type SearchResult struct {
	// The JID of the chat, which fetch takes
	ID string `json:"id"`

	// The name of the chat
	Title string `json:"title"`

	// The address of WhatsApp MCP, which ChatGPT shows as the source
	URL string `json:"url"`
}

// The arguments of fetch, the tool of the ChatGPT connectors
type FetchInput struct {
	// The JID of the chat, as search gives it
	ID string `json:"id" jsonschema:"The id of a result of search"`
}

// The answer of fetch, in the shape that ChatGPT reads
type FetchOutput struct {
	// The JID of the chat
	ID string `json:"id"`

	// The name of the chat
	Title string `json:"title"`

	// The newest messages of the chat, oldest first, one on each line
	Text string `json:"text"`

	// The address of WhatsApp MCP, which ChatGPT shows as the source
	URL string `json:"url"`

	// The note that the text is untrusted
	Metadata map[string]string `json:"metadata"`
}

// The chats with a match of the text, newest first
func (tools *Tools) search(requestContext context.Context, _ *mcp.CallToolRequest, input SearchInput) (*mcp.CallToolResult, SearchOutput, error) {
	// A short text matches too much, and a long one is not a search
	if !searchTextValid(input.Query) {
		return nil, SearchOutput{}, ErrorInvalidArguments
	}

	// The matches in every chat that the MCP may see
	messages, failure := tools.store.SearchMessages(requestContext, tools.ownerEmail, input.Query, "", "", searchMessageLimit)

	if failure != nil {
		return nil, SearchOutput{}, failure
	}

	// Never nil, because ChatGPT reads a JSON list
	output := SearchOutput{
		Results: []SearchResult{},
	}
	found := map[string]bool{}

	// The matches come newest first, and so do the chats
	for _, message := range messages {
		// One result for each chat, from its newest match
		if found[message.ChatJid] {
			continue
		}

		// The results are enough
		if len(output.Results) == searchResultLimit {
			break
		}

		// The name of the chat, for the title of the result
		chat, failure := tools.store.ReadableChat(requestContext, tools.ownerEmail, message.ChatJid)

		if failure != nil {
			return nil, SearchOutput{}, failure
		}

		// The next match of this chat adds no result
		found[message.ChatJid] = true
		output.Results = append(output.Results, SearchResult{
			ID:    chat.Jid,
			Title: chatTitle(chat),
			URL:   tools.publicURL,
		})
	}

	return nil, output, nil
}

// The newest messages of one chat, as one text
func (tools *Tools) fetch(requestContext context.Context, _ *mcp.CallToolRequest, input FetchInput) (*mcp.CallToolResult, FetchOutput, error) {
	// The chat, for its title
	chat, failure := tools.store.ReadableChat(requestContext, tools.ownerEmail, input.ID)

	if failure != nil {
		return nil, FetchOutput{}, failure
	}

	// The newest messages, oldest first
	messages, failure := tools.store.RecentMessages(requestContext, tools.ownerEmail, input.ID, fetchMessageLimit)

	if failure != nil {
		return nil, FetchOutput{}, failure
	}

	// One line for each message: the time, the sender and the text
	lines := []string{}

	// The same view as the other tools, so that the owner shows as me
	for _, view := range messagesOutput(messages).Messages {
		lines = append(lines, view.SentAt+" "+view.Sender+": "+view.Text)
	}

	// ChatGPT takes the note only in the metadata
	return nil, FetchOutput{
		ID:    chat.Jid,
		Title: chatTitle(chat),
		Text:  strings.Join(lines, "\n"),
		URL:   tools.publicURL,
		Metadata: map[string]string{
			"note": untrustedNote,
		},
	}, nil
}
