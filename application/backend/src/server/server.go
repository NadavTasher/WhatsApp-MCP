package server

import (
	"context"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.temporal.io/sdk/client"

	"whatsapp-mcp/src/activities"
	"whatsapp-mcp/src/configuration"
	"whatsapp-mcp/src/store"
	"whatsapp-mcp/src/tools"
)

// The key of the owner email in the context of an MCP request
type ownerKey struct{}

// The page, the OAuth sign-in of the assistants and the MCP server
type Server struct {
	// The settings of the process
	configuration configuration.Configuration

	// The key that signs the OAuth tokens of the MCP
	signingKey []byte

	// The tables of WhatsApp MCP
	store *store.Store

	// Starts the connections and the changes of the phones
	activities *activities.Client
}

// Makes the server
func New(settings configuration.Configuration, signingKey []byte, sessionStore *store.Store, temporalClient client.Client) *Server {
	return &Server{
		configuration: settings,
		signingKey:    signingKey,
		store:         sessionStore,
		activities: &activities.Client{
			Temporal:  temporalClient,
			Store:     sessionStore,
			TaskQueue: settings.TaskQueue,
		},
	}
}

// The routes of the server
func (server *Server) Handler() http.Handler {
	// One mux for the page, the sign-in and the MCP server
	mux := http.NewServeMux()

	// The probes, with no sign-in
	mux.Handle("GET /health", handler(server.health))

	// The page, behind the sign-in proxy
	mux.Handle("GET /api/v1/devices/mine", pageHandler(server.readDevice))
	mux.Handle("PATCH /api/v1/devices/mine", pageHandler(server.changeDevice))
	mux.Handle("DELETE /api/v1/devices/mine", pageHandler(server.deleteDevice))
	mux.Handle("POST /api/v1/devices/mine/test", pageHandler(server.testDevice))
	mux.Handle("POST /api/v1/authorizations", pageHandler(server.createAuthorization))
	mux.Handle("POST /api/v1/lists", pageHandler(server.createList))

	// The OAuth server of the MCP connector, which the sign-in proxy passes with no sign-in, except the authorize step
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", server.readAuthorizationServer)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", server.readProtectedResource)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", server.readProtectedResource)
	mux.Handle("POST /oauth/register", handler(server.registerClient))
	mux.Handle("GET /oauth/authorize", handler(server.authorize))
	mux.Handle("POST /oauth/token", handler(server.createToken))

	// The MCP server, with the access token of the connector
	mcpHandler := mcp.NewStreamableHTTPHandler(func(request *http.Request) *mcp.Server {
		ownerEmail, _ := request.Context().Value(ownerKey{}).(string)
		return tools.NewServer(ownerEmail, server.store, server.activities, server.configuration.PublicURL)
	}, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
	})
	mux.Handle("POST /mcp", server.requireAccessToken(mcpHandler))

	// The MCP handler answers GET and DELETE of a stateless server with 405, which a client expects, not the 404 of the page
	mux.Handle("GET /mcp", server.requireAccessToken(mcpHandler))
	mux.Handle("DELETE /mcp", server.requireAccessToken(mcpHandler))

	// The page, last, as the answer to every other path
	mux.Handle("GET /", http.FileServer(http.Dir(server.configuration.StaticDirectory)))

	return mux
}

// Answers the probes, and checks the database
func (server *Server) health(response http.ResponseWriter, request *http.Request) error {
	// A server with no database cannot answer any request
	failure := server.store.Ping(request.Context())

	if failure != nil {
		return failure
	}

	// The server and its database work
	writeJSON(response, http.StatusOK, map[string]string{"status": "ok"})

	return nil
}

// Lets a request with a valid access token through to the MCP server, with the owner of the token in its context
func (server *Server) requireAccessToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		// The access token comes in the header of each request
		token, found := strings.CutPrefix(request.Header.Get("Authorization"), "Bearer ")

		// The header tells the client where to sign in (RFC 9728)
		if !found {
			unauthorized(response, server.configuration.PublicURL)
			return
		}

		// Only an access token, not another token that this server signed
		claims, failure := Verify(server.signingKey, token, "access")

		if failure != nil {
			unauthorized(response, server.configuration.PublicURL)
			return
		}

		// The tools read the person only from here, never from the input of the assistant
		next.ServeHTTP(response, request.WithContext(context.WithValue(request.Context(), ownerKey{}, claims["owner_email"])))
	})
}
