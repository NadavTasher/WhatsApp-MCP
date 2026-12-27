package store

import (
	"slices"
)

// The WhatsApp list whose chats WhatsApp MCP never reads
const ReadDenyList = "Read-deny"

// The WhatsApp list whose chats WhatsApp MCP never writes to
const WriteDenyList = "Write-deny"

// The WhatsApp list that, when it has chats, holds the only chats that WhatsApp MCP reads
const ReadAllowList = "Read-allow"

// The WhatsApp list that, when it has chats, holds the only chats that WhatsApp MCP writes to
const WriteAllowList = "Write-allow"

// The lists of the rules, which the page can make on the phone. An empty Read-allow or Write-allow list changes nothing.
var ListNames = []string{ReadDenyList, WriteDenyList, ReadAllowList, WriteAllowList}

// The lists that the assistant can add a chat to. Each one only takes rights away, and no tool takes a chat out of a list.
var AddableListNames = []string{ReadDenyList, WriteDenyList}

// What the MCP may do with one chat, from the WhatsApp lists that hold it
type Access struct {
	// The names of the WhatsApp lists that hold the chat
	ListNames []string

	// True for the self-chat, which WhatsApp MCP never shows
	SelfChat bool

	// True when the Read-allow list of the owner has chats
	ReadAllowListUsed bool

	// True when the Write-allow list of the owner has chats
	WriteAllowListUsed bool

	// True when the owner allows messages of the assistant on the page
	WriteAllowed bool
}

// WhatsApp MCP stores and shows only the chats that it may read: not the self-chat, not a Read-deny chat, and only Read-allow chats when the Read-allow list has chats
func (access Access) Readable() bool {
	// WhatsApp MCP never shows the self-chat
	if access.SelfChat {
		return false
	}

	// The Read-deny list wins over the Read-allow list
	if slices.Contains(access.ListNames, ReadDenyList) {
		return false
	}

	// An empty Read-allow list changes nothing
	if !access.ReadAllowListUsed {
		return true
	}

	// With a used Read-allow list, only its chats
	return slices.Contains(access.ListNames, ReadAllowList)
}

// WhatsApp MCP sends only to a chat that it may read, with the write access on, never to a Write-deny chat, and only to Write-allow chats when the Write-allow list has chats
func (access Access) Writable() bool {
	// A chat that the MCP cannot read is also a chat that it cannot write to
	if !access.Readable() {
		return false
	}

	// The owner did not turn the write access on
	if !access.WriteAllowed {
		return false
	}

	// The Write-deny list wins over the Write-allow list
	if slices.Contains(access.ListNames, WriteDenyList) {
		return false
	}

	// An empty Write-allow list changes nothing
	if !access.WriteAllowListUsed {
		return true
	}

	// With a used Write-allow list, only its chats
	return slices.Contains(access.ListNames, WriteAllowList)
}
