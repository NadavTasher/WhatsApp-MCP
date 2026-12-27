package store_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"whatsapp-mcp/src/store"
)

// What the MCP may read and write with each combination of lists
func TestAccess(test *testing.T) {
	cases := []struct {
		// The name of the case
		name string

		// The access of the chat
		access store.Access

		// True when the MCP may read the chat
		readable bool

		// True when the MCP may send to the chat
		writable bool
	}{
		{
			name:     "with no write access, a readable chat refuses",
			access:   store.Access{},
			readable: true,
			writable: false,
		},
		{
			name: "the read-deny list hides and refuses",
			access: store.Access{
				WriteAllowed: true,
				ListNames:    []string{"Read-deny", "Write-deny"},
			},
			readable: false,
			writable: false,
		},
		{
			name: "the self-chat is hidden",
			access: store.Access{
				WriteAllowed: true,
				SelfChat:     true,
			},
			readable: false,
			writable: false,
		},
		{
			name: "the write-deny list refuses",
			access: store.Access{
				WriteAllowed: true,
				ListNames:    []string{"Write-deny", "Favorites"},
			},
			readable: true,
			writable: false,
		},
		{
			name: "with a read-allow list, a chat outside it is hidden",
			access: store.Access{
				WriteAllowed:      true,
				ListNames:         []string{"Favorites"},
				ReadAllowListUsed: true,
			},
			readable: false,
			writable: false,
		},
		{
			name: "with a read-allow list, the write-deny list still refuses in it",
			access: store.Access{
				WriteAllowed:      true,
				ListNames:         []string{"Read-allow", "Write-deny"},
				ReadAllowListUsed: true,
			},
			readable: true,
			writable: false,
		},
		{
			name: "the read-deny list wins over the read-allow list",
			access: store.Access{
				WriteAllowed:      true,
				ListNames:         []string{"Read-allow", "Read-deny"},
				ReadAllowListUsed: true,
			},
			readable: false,
			writable: false,
		},
		{
			name: "with a write-allow list, a chat outside it refuses",
			access: store.Access{
				WriteAllowed:       true,
				ListNames:          []string{"Favorites"},
				WriteAllowListUsed: true,
			},
			readable: true,
			writable: false,
		},
		{
			name: "with a write-allow list, a chat in it sends",
			access: store.Access{
				WriteAllowed:       true,
				ListNames:          []string{"Write-allow"},
				WriteAllowListUsed: true,
			},
			readable: true,
			writable: true,
		},
		{
			name: "the write-deny list wins over the write-allow list",
			access: store.Access{
				WriteAllowed:       true,
				ListNames:          []string{"Write-allow", "Write-deny"},
				WriteAllowListUsed: true,
			},
			readable: true,
			writable: false,
		},
		{
			name: "the write-allow list does not open a chat outside the read-allow list",
			access: store.Access{
				WriteAllowed:       true,
				ListNames:          []string{"Write-allow"},
				ReadAllowListUsed:  true,
				WriteAllowListUsed: true,
			},
			readable: false,
			writable: false,
		},
		{
			name: "any other chat sends",
			access: store.Access{
				WriteAllowed: true,
				ListNames:    []string{"Favorites"},
			},
			readable: true,
			writable: true,
		},
	}

	for _, testCase := range cases {
		test.Run(testCase.name, func(test *testing.T) {
			require.Equal(test, testCase.readable, testCase.access.Readable())
			require.Equal(test, testCase.writable, testCase.access.Writable())
		})
	}
}
