package server_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"whatsapp-mcp/src/configuration"
	"whatsapp-mcp/src/server"
	"whatsapp-mcp/tests"
)

// The address of an assistant that gets the code
const redirectURI = "https://claude.ai/api/mcp/auth_callback"

// The secret that a client keeps until it asks for the token
const verifier = "a-verifier-of-the-client-with-enough-characters"

// The key that signs the tokens of the tests
var signingKey = []byte("a key of the tests, with 32 bytes")

// A server for the sign-in, which needs no database
func signInServer() http.Handler {
	return server.New(configuration.Configuration{
		PublicURL: "https://whatsapp-mcp.example.com",
	}, signingKey, nil, nil).Handler()
}

// Sends the request, checks the status, and gives the answer
func send(test *testing.T, handler http.Handler, request *http.Request, status int) *httptest.ResponseRecorder {
	test.Helper()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	require.Equal(test, status, recorder.Code, recorder.Body.String())

	return recorder
}

// The JSON object of an answer
func decode(test *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	test.Helper()
	answer := map[string]any{}
	require.NoError(test, json.Unmarshal(recorder.Body.Bytes(), &answer))

	return answer
}

// A signed token of the server
func token(test *testing.T, kind string, claims map[string]string) string {
	test.Helper()
	signed, failure := server.Sign(signingKey, kind, time.Minute, claims)
	require.NoError(test, failure)

	return signed
}

// The PKCE challenge of the verifier
func challenge() string {
	digest := sha256.Sum256([]byte(verifier))

	return base64.RawURLEncoding.EncodeToString(digest[:])
}

// The values with some of them changed
func changed(values map[string]string, changes map[string]string) url.Values {
	result := maps.Clone(values)
	maps.Copy(result, changes)
	form := url.Values{}

	for name, value := range result {
		form.Set(name, value)
	}

	return form
}

// A request that registers a client with the body
func registration(body string) *http.Request {
	return httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(body))
}

// A request of a client that starts the sign-in
func authorization(query url.Values) *http.Request {
	return httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+query.Encode(), nil)
}

// A request of the token endpoint with the form
func grant(form url.Values) *http.Request {
	request := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	return request
}

// A call of a tool with the access token
func toolCall(accessToken string, tool string) *http.Request {
	body := `{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {"name": "` + tool + `", "arguments": {}}}`
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("Authorization", "Bearer "+accessToken)

	return request
}

// The full sign-in of a connector ends with a token of the person who allowed it
func TestSignIn(test *testing.T) {
	handler := signInServer()
	client := decode(test, send(test, handler, registration(`{"redirect_uris": ["`+redirectURI+`"]}`), http.StatusCreated))["client_id"].(string)

	// The client starts the sign-in, which opens the page
	page := send(test, handler, authorization(url.Values{
		"client_id":             {client},
		"code_challenge":        {challenge()},
		"code_challenge_method": {"S256"},
		"redirect_uri":          {redirectURI},
		"response_type":         {"code"},
		"state":                 {"the state of the client"},
	}), http.StatusFound)
	pageAddress, failure := page.Result().Location()
	require.NoError(test, failure)

	// Alice allows it, and the browser takes the code to the client
	approval := pageRequest(http.MethodPost, "/api/v1/authorizations", `{"authorization": "`+pageAddress.Query().Get("authorization")+`"}`, alice)
	redirectAddress, failure := url.Parse(decode(test, send(test, handler, approval, http.StatusOK))["redirect_address"].(string))
	require.NoError(test, failure)
	require.Equal(test, "claude.ai", redirectAddress.Host)
	require.Equal(test, "the state of the client", redirectAddress.Query().Get("state"))

	// The client changes the code for the tokens
	tokens := decode(test, send(test, handler, grant(url.Values{
		"client_id":     {client},
		"code":          {redirectAddress.Query().Get("code")},
		"code_verifier": {verifier},
		"grant_type":    {"authorization_code"},
		"redirect_uri":  {redirectURI},
	}), http.StatusOK))
	claims, failure := server.Verify(signingKey, tokens["access_token"].(string), "access")
	require.NoError(test, failure)
	require.Equal(test, alice, claims["owner_email"])
}

// Gemini registers its test addresses too. Only its real address stays, and a code never goes to the others.
func TestGeminiRegistration(test *testing.T) {
	handler := signInServer()
	geminiURI := "https://oauth-redirect.googleusercontent.com/r/user_bound_custom-mcp-123"
	otherURIs := []string{
		"https://oauth-redirect.googleusercontent.com/a/user_bound_custom-mcp-123",
		"https://oauth-redirect-sandbox.googleusercontent.com/r/user_bound_custom-mcp-123",
		"https://oauth-redirect-sandbox.googleusercontent.com/a/user_bound_custom-mcp-123",
		"https://oauth-redirect-test.googleusercontent.com/r/user_bound_custom-mcp-123",
		"https://oauth-redirect-test.googleusercontent.com/a/user_bound_custom-mcp-123",
	}
	body, failure := json.Marshal(map[string]any{"redirect_uris": append([]string{geminiURI}, otherURIs...)})
	require.NoError(test, failure)
	client := decode(test, send(test, handler, registration(string(body)), http.StatusCreated))
	require.Equal(test, []any{geminiURI}, client["redirect_uris"])

	query := map[string]string{
		"client_id":             client["client_id"].(string),
		"code_challenge":        challenge(),
		"code_challenge_method": "S256",
		"redirect_uri":          geminiURI,
		"response_type":         "code",
	}
	send(test, handler, authorization(changed(query, nil)), http.StatusFound)

	for _, otherURI := range otherURIs {
		send(test, handler, authorization(changed(query, map[string]string{"redirect_uri": otherURI})), http.StatusBadRequest)
	}
}

// A client registers only addresses that are allowed, and at least one
func TestRefusedRegistration(test *testing.T) {
	for name, redirectURIs := range map[string]string{
		"no address":                         `[]`,
		"another site":                       `["https://evil.example/"]`,
		"another site inside an allowed one": `["http://localhost/ https://evil.example/"]`,
	} {
		test.Run(name, func(test *testing.T) {
			send(test, signInServer(), registration(`{"redirect_uris": `+redirectURIs+`}`), http.StatusBadRequest)
		})
	}
}

// A sign-in starts only for a registered client and its own address, with a PKCE challenge
func TestRefusedAuthorization(test *testing.T) {
	valid := map[string]string{
		"client_id":             token(test, "client", map[string]string{"redirect_uris": redirectURI}),
		"code_challenge":        challenge(),
		"code_challenge_method": "S256",
		"redirect_uri":          redirectURI,
		"response_type":         "code",
	}
	send(test, signInServer(), authorization(changed(valid, nil)), http.StatusFound)

	for name, refusal := range map[string]struct {
		// The values that are wrong
		changes map[string]string

		// The status of the answer
		status int
	}{
		"a client that is not registered": {map[string]string{"client_id": "unknown"}, http.StatusForbidden},
		"an address of another client":    {map[string]string{"redirect_uri": "https://chatgpt.com/callback"}, http.StatusBadRequest},
		"a longer address":                {map[string]string{"redirect_uri": redirectURI + ".evil.example"}, http.StatusBadRequest},
		"no challenge":                    {map[string]string{"code_challenge": ""}, http.StatusBadRequest},
		"a plain challenge":               {map[string]string{"code_challenge_method": "plain"}, http.StatusBadRequest},
		"another flow":                    {map[string]string{"response_type": "token"}, http.StatusBadRequest},
	} {
		test.Run(name, func(test *testing.T) {
			send(test, signInServer(), authorization(changed(valid, refusal.changes)), refusal.status)
		})
	}
}

// A code gives tokens only to the client that started the sign-in, and only after the person allowed it
func TestCodeGrant(test *testing.T) {
	claims := map[string]string{
		"client_id":      "the client",
		"code_challenge": challenge(),
		"owner_email":    alice,
		"redirect_uri":   redirectURI,
	}
	valid := map[string]string{
		"client_id":     "the client",
		"code":          token(test, "code", claims),
		"code_verifier": verifier,
		"grant_type":    "authorization_code",
		"redirect_uri":  redirectURI,
	}
	send(test, signInServer(), grant(changed(valid, nil)), http.StatusOK)

	for name, changes := range map[string]map[string]string{
		"another client":                    {"client_id": "another client"},
		"another address":                   {"redirect_uri": "https://chatgpt.com/callback"},
		"another verifier":                  {"code_verifier": "another verifier"},
		"no verifier":                       {"code_verifier": ""},
		"a request that nobody allowed yet": {"code": token(test, "authorization", claims)},
		"another grant":                     {"grant_type": "password"},
	} {
		test.Run(name, func(test *testing.T) {
			send(test, signInServer(), grant(changed(valid, changes)), http.StatusBadRequest)
		})
	}
}

// A refresh token gives new tokens of the same person, again and again, and only to its client
func TestRefreshGrant(test *testing.T) {
	claims := map[string]string{
		"client_id":   "the client",
		"owner_email": alice,
	}
	valid := map[string]string{
		"client_id":     "the client",
		"grant_type":    "refresh_token",
		"owner_email":   bob,
		"refresh_token": token(test, "refresh", claims),
	}
	refreshToken := valid["refresh_token"]

	for range 2 {
		tokens := decode(test, send(test, signInServer(), grant(changed(valid, map[string]string{"refresh_token": refreshToken})), http.StatusOK))
		accessClaims, failure := server.Verify(signingKey, tokens["access_token"].(string), "access")
		require.NoError(test, failure)
		require.Equal(test, alice, accessClaims["owner_email"])
		refreshToken = tokens["refresh_token"].(string)
	}

	for name, changes := range map[string]map[string]string{
		"another client":  {"client_id": "another client"},
		"an access token": {"refresh_token": token(test, "access", claims)},
	} {
		test.Run(name, func(test *testing.T) {
			send(test, signInServer(), grant(changed(valid, changes)), http.StatusBadRequest)
		})
	}
}

// Every method of the MCP endpoint needs an access token, and the refusal tells the assistant where to sign in
func TestMCPNeedsAccessToken(test *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		for name, bearer := range map[string]string{
			"no token":        "",
			"a refresh token": token(test, "refresh", map[string]string{"owner_email": alice}),
		} {
			test.Run(method+" with "+name, func(test *testing.T) {
				request := httptest.NewRequest(method, "/mcp", nil)
				request.Header.Set("Authorization", "Bearer "+bearer)
				answer := send(test, signInServer(), request, http.StatusUnauthorized)
				require.Contains(test, answer.Header().Get("WWW-Authenticate"), "/.well-known/oauth-protected-resource/mcp")
			})
		}
	}
}

// The token decides whose chats an assistant reads, also when the header of the sign-in proxy names another person
func TestTokenDecidesTheOwner(test *testing.T) {
	handler, sessionStore, _ := pageServer(test, nil)

	for _, ownerEmail := range []string{alice, bob} {
		tests.NewPerson(test, sessionStore, ownerEmail).Receive("chat-of-"+ownerEmail, "1", "hello", 0)
	}

	request := toolCall(token(test, "access", map[string]string{"owner_email": alice}), "whatsapp_list_chats")
	request.Header.Set("X-Forwarded-Email", bob)
	answer := send(test, handler, request, http.StatusOK).Body.String()
	require.Contains(test, answer, "chat-of-"+alice)
	require.NotContains(test, answer, "chat-of-"+bob)
}
