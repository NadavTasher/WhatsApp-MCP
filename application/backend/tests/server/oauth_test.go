package server_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"whatsapp-mcp/src/server"
)

// An access token works only with the key of the server, before its end, and only when it was made as an access token
func TestVerify(test *testing.T) {
	cases := []struct {
		// The name of the case
		name string

		// The key that signs the token
		key []byte

		// The kind of the token
		kind string

		// The lifetime of the token
		lifetime time.Duration

		// The error of the check
		failure error
	}{
		{name: "an access token", key: signingKey, kind: "access", lifetime: time.Minute},
		{name: "a client identifier", key: signingKey, kind: "client", lifetime: time.Minute, failure: server.ErrorInvalidToken},
		{name: "an expired token", key: signingKey, kind: "access", lifetime: -time.Minute, failure: server.ErrorInvalidToken},
		{name: "a token of another key", key: []byte("another key of the tests"), kind: "access", lifetime: time.Minute, failure: server.ErrorInvalidToken},
	}

	for _, testCase := range cases {
		test.Run(testCase.name, func(test *testing.T) {
			signed, failure := server.Sign(testCase.key, testCase.kind, testCase.lifetime, map[string]string{"owner_email": alice})
			require.NoError(test, failure)
			claims, failure := server.Verify(signingKey, signed, "access")
			require.ErrorIs(test, failure, testCase.failure)

			if testCase.failure == nil {
				require.Equal(test, alice, claims["owner_email"])
			}
		})
	}
}

// A code goes only to Claude, to ChatGPT, to a custom connector of Gemini, or to a local client
func TestRedirectAllowed(test *testing.T) {
	for _, redirectURI := range []string{
		"https://claude.ai/api/mcp/auth_callback",
		"https://chatgpt.com/connector_platform_oauth_redirect",
		"https://oauth-redirect.googleusercontent.com/r/user_bound_custom-mcp-123-whatsapp_example_com",
		"http://localhost:6274/oauth/callback",
	} {
		test.Run(redirectURI, func(test *testing.T) {
			require.True(test, server.RedirectAllowed(redirectURI))
		})
	}
}

// No trick makes another site, another product of Google or a script look like an allowed address
func TestRedirectRefused(test *testing.T) {
	for name, redirectURI := range map[string]string{
		"another site":                         "https://example.com/callback",
		"an allowed host as a subdomain":       "https://claude.ai.example.com/callback",
		"an allowed host as the end of a name": "https://evilclaude.ai/callback",
		"an allowed host as the user":          "https://claude.ai@evil.example/callback",
		"localhost as the user":                "http://localhost:@evil.example/callback",
		"a user of an allowed host":            "https://evil.example@claude.ai/callback",
		"two addresses":                        "http://localhost/ https://evil.example/callback",
		"an assistant with no encryption":      "http://claude.ai/api/mcp/auth_callback",
		"a fragment":                           "https://claude.ai/callback#fragment",
		"a script":                             "javascript://localhost/%0aalert(1)",
		"another project of Google":            "https://oauth-redirect.googleusercontent.com/r/another-project",
		"a path that leaves the connector":     "https://oauth-redirect.googleusercontent.com/r/user_bound_custom-mcp-123/../another-project",
		"Gemini inside another address":        "https://evil.example/https://oauth-redirect.googleusercontent.com/r/user_bound_custom-mcp-123",
	} {
		test.Run(name, func(test *testing.T) {
			require.False(test, server.RedirectAllowed(redirectURI))
		})
	}
}
