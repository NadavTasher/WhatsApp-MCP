package store

import (
	"slices"
)

// The WhatsApp list whose chats WhatsApp MCP never reads
const DenylistList = "Denylist"

// The WhatsApp list whose chats WhatsApp MCP never writes to
const ReadOnlyList = "Read-only"

// The WhatsApp list that, when it has chats, holds the only chats that WhatsApp MCP reads
const AllowlistList = "Allowlist"

// The lists of the rules, which the page can make on the phone. An empty Allowlist changes nothing.
var ListNames = []string{DenylistList, ReadOnlyList, AllowlistList}

// The lists that the assistant can add a chat to. Each one only takes rights away, and no tool takes a chat out of a list.
var AddableListNames = []string{DenylistList, ReadOnlyList}

// What the MCP may do with one chat, from the WhatsApp lists that hold it
type Access struct {
	// The names of the WhatsApp lists that hold the chat
	ListNames []string

	// True for the self-chat, which WhatsApp MCP never shows
	SelfChat bool

	// True when the Allowlist of the owner has chats
	AllowlistUsed bool

	// True when the owner allows messages of the assistant on the page
	WriteAllowed bool
}

// WhatsApp MCP stores and shows only the chats that it may read: not the self-chat, not a Denylist chat, and only Allowlist chats when the Allowlist has chats
func (access Access) Readable() bool {
	// WhatsApp MCP never shows the self-chat
	if access.SelfChat {
		return false
	}

	// The Denylist wins over the Allowlist
	if slices.Contains(access.ListNames, DenylistList) {
		return false
	}

	// An empty Allowlist changes nothing
	if !access.AllowlistUsed {
		return true
	}

	// With a used Allowlist, only its chats
	return slices.Contains(access.ListNames, AllowlistList)
}

// WhatsApp MCP sends only to a chat that it may read, with the write access on, and never to a chat of the Read-only list
func (access Access) Writable() bool {
	// A chat that the MCP cannot read is also a chat that it cannot write to
	if !access.Readable() {
		return false
	}

	// The owner did not turn the write access on
	if !access.WriteAllowed {
		return false
	}

	// A chat of the Read-only list never gets a message
	return !slices.Contains(access.ListNames, ReadOnlyList)
}
