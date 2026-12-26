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
			name: "denylist hides and refuses",
			access: store.Access{
				WriteAllowed: true,
				ListNames:    []string{"Denylist", "Read-only"},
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
			name: "read-only refuses",
			access: store.Access{
				WriteAllowed: true,
				ListNames:    []string{"Read-only", "Favorites"},
			},
			readable: true,
			writable: false,
		},
		{
			name: "with an allowlist, a chat outside it is hidden",
			access: store.Access{
				WriteAllowed:  true,
				ListNames:     []string{"Favorites"},
				AllowlistUsed: true,
			},
			readable: false,
			writable: false,
		},
		{
			name: "with an allowlist, read-only still refuses in it",
			access: store.Access{
				WriteAllowed:  true,
				ListNames:     []string{"Allowlist", "Read-only"},
				AllowlistUsed: true,
			},
			readable: true,
			writable: false,
		},
		{
			name: "the denylist wins over the allowlist",
			access: store.Access{
				WriteAllowed:  true,
				ListNames:     []string{"Allowlist", "Denylist"},
				AllowlistUsed: true,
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
