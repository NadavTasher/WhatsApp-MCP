package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// The answer to each token that is not valid, expired or of another kind
var ErrorInvalidToken = errors.New("the token is not valid")

// The hosts of the assistants that a client can give as its redirect address, over HTTPS
var allowedRedirectHosts = []string{
	"claude.ai",
	"claude.com",
	"chatgpt.com",
}

// The redirect address of a custom connector of Gemini, which ends with the user and the server. The host also serves other products of Google, so the path counts.
var geminiRedirect = regexp.MustCompile(`^https://oauth-redirect\.googleusercontent\.com/r/user_bound_custom-mcp-[A-Za-z0-9._-]+$`)

// The hosts of a local client of a developer, over HTTP with any port
var localRedirectHosts = []string{
	"localhost",
	"127.0.0.1",
}

// The claim that holds the kind of a token
const kindClaim = "kind"

// A token of one kind (client, authorization, code, access, refresh), which stops working after its lifetime
func Sign(key []byte, kind string, lifetime time.Duration, claims map[string]string) (string, error) {
	// The claims of the caller, with the kind and the times
	issuedAt := time.Now()
	payload := jwt.MapClaims{
		kindClaim: kind,
		"iat":     issuedAt.Unix(),
		"exp":     issuedAt.Add(lifetime).Unix(),
	}

	// The caller names its own claims
	for name, value := range claims {
		payload[name] = value
	}

	// Verify accepts only this algorithm
	return jwt.NewWithClaims(jwt.SigningMethodHS256, payload).SignedString(key)
}

// The claims of a token of the kind, or ErrorInvalidToken
func Verify(key []byte, token string, kind string) (map[string]string, error) {
	// Check the signature, the algorithm and the expiry
	parsed, failure := jwt.Parse(token, func(*jwt.Token) (any, error) {
		return key, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithExpirationRequired())

	if failure != nil {
		return nil, ErrorInvalidToken
	}

	// The claims as text, the times are numbers
	claims := map[string]string{}

	// Each claim that a caller of Sign gave, and the kind
	for name, value := range parsed.Claims.(jwt.MapClaims) {
		text, isText := value.(string)

		// The times are checked by the parse
		if !isText {
			continue
		}

		claims[name] = text
	}

	// A token of one kind never works as another, for example a client identifier as an access token
	if claims[kindClaim] != kind {
		return nil, ErrorInvalidToken
	}

	return claims, nil
}

// PKCE with S256: the challenge is the unpadded base64url of the SHA-256 of the verifier
func ChallengeMatches(verifier string, challenge string) bool {
	// The challenge that the verifier gives
	digest := sha256.Sum256([]byte(verifier))
	expected := base64.RawURLEncoding.EncodeToString(digest[:])

	// The comparison takes the same time for each input, so that its time tells nothing
	return subtle.ConstantTimeCompare([]byte(expected), []byte(challenge)) == 1
}

// Only the addresses of the assistants, so that a sign-in never sends a code to another site. The parse compares the real host, so that a trick like http://localhost:@evil.example/ fails.
func RedirectAllowed(redirectURI string) bool {
	// The host of the address decides, not its text
	address, failure := url.Parse(redirectURI)

	// An address that is not valid
	if failure != nil {
		// Every other address
		return false
	}

	// An address has no space, and the client identifier divides its addresses at the spaces
	if strings.Contains(redirectURI, " ") {
		return false
	}

	// User information before the host hides the real host from a person who reads the address
	if address.User != nil {
		return false
	}

	// A fragment cannot carry the code back
	if address.Fragment != "" {
		return false
	}

	// An assistant, over HTTPS on the default port
	if address.Scheme == "https" && address.Port() == "" && slices.Contains(allowedRedirectHosts, address.Host) {
		return true
	}

	// Gemini, only for a custom connector
	if geminiRedirect.MatchString(redirectURI) {
		return true
	}

	// A local client, over HTTP
	if address.Scheme == "http" && slices.Contains(localRedirectHosts, address.Hostname()) {
		return true
	}

	return false
}
