package server

import (
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// How long each kind of token works
const clientLifetime = 365 * 24 * time.Hour
const authorizationLifetime = 10 * time.Minute
const codeLifetime = 2 * time.Minute
const accessLifetime = time.Hour
const refreshLifetime = 30 * 24 * time.Hour

// The most redirect addresses that one client registers
const redirectLimit = 10

// Approves the authorization request of a connector for the person who signed in, and gives the redirect address with the code
func (server *Server) createAuthorization(response http.ResponseWriter, request *http.Request, ownerEmail string) error {
	// The signed authorization request from the address of the page
	body := struct {
		Authorization string `json:"authorization"`
	}{}
	failure := readBody(request, &body)

	if failure != nil {
		return failure
	}

	// Only a request that this server signed, and that is not expired
	claims, failure := Verify(server.signingKey, body.Authorization, "authorization")

	if failure != nil {
		return failure
	}

	// The code holds the person, the client and the challenge of the request
	code, failure := Sign(server.signingKey, "code", codeLifetime, map[string]string{
		"client_id":      claims["client_id"],
		"code_challenge": claims["code_challenge"],
		"owner_email":    ownerEmail,
		"redirect_uri":   claims["redirect_uri"],
	})

	if failure != nil {
		return failure
	}

	// The redirect address can have a query of its own
	separator := "?"

	if strings.Contains(claims["redirect_uri"], "?") {
		separator = "&"
	}

	// The connector gets the code, and its state to match the answer to its request
	query := url.Values{
		"code":  {code},
		"state": {claims["state"]},
	}
	writeJSON(response, http.StatusOK, map[string]string{"redirect_address": claims["redirect_uri"] + separator + query.Encode()})

	return nil
}

// The OAuth server metadata (RFC 8414), which the connector reads first
func (server *Server) readAuthorizationServer(response http.ResponseWriter, request *http.Request) {
	// Every address of the metadata starts with the public address
	publicURL := server.configuration.PublicURL

	// Only public clients with PKCE, so no client has a secret
	writeJSON(response, http.StatusOK, map[string]any{
		"authorization_endpoint":                publicURL + "/oauth/authorize",
		"code_challenge_methods_supported":      []string{"S256"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"issuer":                                publicURL,
		"registration_endpoint":                 publicURL + "/oauth/register",
		"response_types_supported":              []string{"code"},
		"token_endpoint":                        publicURL + "/oauth/token",
		"token_endpoint_auth_methods_supported": []string{"none"},
	})
}

// The protected resource metadata (RFC 9728), at the path of the MCP endpoint and at the root
func (server *Server) readProtectedResource(response http.ResponseWriter, request *http.Request) {
	writeJSON(response, http.StatusOK, map[string]any{
		"authorization_servers":    []string{server.configuration.PublicURL},
		"bearer_methods_supported": []string{"header"},
		"resource":                 server.configuration.PublicURL + "/mcp",
	})
}

// Registers a connector (RFC 7591). The client identifier is a signed record of its redirect addresses, so no table keeps it.
func (server *Server) registerClient(response http.ResponseWriter, request *http.Request) error {
	// The fields that the server uses, the others are ignored
	body := struct {
		RedirectURIs []string `json:"redirect_uris"`
		ClientName   string   `json:"client_name"`
	}{}
	failure := readBody(request, &body)

	if failure != nil {
		return failure
	}

	// Only a few addresses
	if len(body.RedirectURIs) > redirectLimit {
		return errorBadRequest
	}

	// Only the addresses of an assistant stay, because another site could take the code of a sign-in. Gemini also sends test addresses.
	redirectURIs := []string{}

	for _, redirectURI := range body.RedirectURIs {
		// The log shows why an assistant cannot connect
		if !RedirectAllowed(redirectURI) {
			slog.Warn("Redirect address not allowed", "address", redirectURI)
			continue
		}

		redirectURIs = append(redirectURIs, redirectURI)
	}

	// A client with no address cannot get a code
	if len(redirectURIs) == 0 {
		return errorBadRequest
	}

	// The signed record of the addresses
	clientIdentifier, failure := Sign(server.signingKey, "client", clientLifetime, map[string]string{
		"redirect_uris": strings.Join(redirectURIs, " "),
	})

	if failure != nil {
		return failure
	}

	// The registration, with its new identifier and the addresses that stayed
	writeJSON(response, http.StatusCreated, map[string]any{
		"client_id":                  clientIdentifier,
		"client_name":                body.ClientName,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"redirect_uris":              redirectURIs,
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})

	return nil
}

// Starts the sign-in of a connector: the page, behind the sign-in proxy, asks the person to allow it
func (server *Server) authorize(response http.ResponseWriter, request *http.Request) error {
	// The client and its redirect address come first, because a code goes to that address
	query := request.URL.Query()
	failure := server.checkClient(query.Get("client_id"), query.Get("redirect_uri"))

	if failure != nil {
		return failure
	}

	// Only the code flow
	if query.Get("response_type") != "code" {
		return errorBadRequest
	}

	// Only an S256 challenge
	if query.Get("code_challenge_method") != "S256" {
		return errorBadRequest
	}

	// A request with no challenge could be finished by anybody who sees the code
	if query.Get("code_challenge") == "" {
		return errorBadRequest
	}

	// The page gets the checked request as one signed text, so that nobody can change it on the way
	authorization, failure := Sign(server.signingKey, "authorization", authorizationLifetime, map[string]string{
		"client_id":      query.Get("client_id"),
		"code_challenge": query.Get("code_challenge"),
		"redirect_uri":   query.Get("redirect_uri"),
		"state":          query.Get("state"),
	})

	if failure != nil {
		return failure
	}

	// The page is behind the sign-in proxy, so the person signs in first
	pageQuery := url.Values{
		"authorization": {authorization},
	}
	http.Redirect(response, request, "/?"+pageQuery.Encode(), http.StatusFound)

	return nil
}

// Gives the tokens for a code or a refresh token. OAuth answers each failed grant with invalid_grant.
func (server *Server) createToken(response http.ResponseWriter, request *http.Request) error {
	// OAuth sends the grant as a form, not as JSON
	failure := request.ParseForm()

	if failure != nil {
		writeJSON(response, http.StatusBadRequest, map[string]string{"error": "invalid_request"})

		return nil
	}

	// The person who allowed the connector
	ownerEmail, failure := server.checkGrant(request.PostForm)

	if failure != nil {
		writeJSON(response, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})

		return nil
	}

	// The token of each MCP request, which works for a short time
	accessToken, failure := Sign(server.signingKey, "access", accessLifetime, map[string]string{
		"owner_email": ownerEmail,
	})

	if failure != nil {
		return failure
	}

	// The token that gets the next access token, only for the same client
	refreshToken, failure := Sign(server.signingKey, "refresh", refreshLifetime, map[string]string{
		"client_id":   request.PostForm.Get("client_id"),
		"owner_email": ownerEmail,
	})

	if failure != nil {
		return failure
	}

	// No cache on the way may keep the tokens
	response.Header().Set("Cache-Control", "no-store")
	writeJSON(response, http.StatusOK, map[string]any{
		"access_token":  accessToken,
		"expires_in":    int(accessLifetime.Seconds()),
		"refresh_token": refreshToken,
		"token_type":    "Bearer",
	})

	return nil
}

// The owner of a valid code or refresh token of the client
func (server *Server) checkGrant(form url.Values) (string, error) {
	// A refresh token of the same client gives new tokens to the same person
	if form.Get("grant_type") == "refresh_token" {
		claims, failure := Verify(server.signingKey, form.Get("refresh_token"), "refresh")

		if failure != nil {
			return "", failure
		}

		// A refresh token of another client
		if claims["client_id"] != form.Get("client_id") {
			return "", ErrorInvalidToken
		}

		// The person of the first sign-in
		return claims["owner_email"], nil
	}

	// No other grant than the code exists here
	if form.Get("grant_type") != "authorization_code" {
		return "", errorBadRequest
	}

	// The code that the page gave after the person allowed the connector
	claims, failure := Verify(server.signingKey, form.Get("code"), "code")

	if failure != nil {
		return "", failure
	}

	// A code of another client
	if claims["client_id"] != form.Get("client_id") {
		return "", ErrorInvalidToken
	}

	// A code of another address
	if claims["redirect_uri"] != form.Get("redirect_uri") {
		return "", ErrorInvalidToken
	}

	// Only the client that made the challenge knows the verifier
	if !ChallengeMatches(form.Get("code_verifier"), claims["code_challenge"]) {
		return "", ErrorInvalidToken
	}

	// Every check passed
	return claims["owner_email"], nil
}

// Fails when the client is not registered with the redirect address
func (server *Server) checkClient(clientIdentifier string, redirectURI string) error {
	// The client identifier holds its own registration
	claims, failure := Verify(server.signingKey, clientIdentifier, "client")

	if failure != nil {
		return failure
	}

	// A code goes only to an address that the client registered
	if !slices.Contains(strings.Split(claims["redirect_uris"], " "), redirectURI) {
		return errorBadRequest
	}

	return nil
}
