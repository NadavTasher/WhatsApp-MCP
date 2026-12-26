package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
)

// The answer to a request that is not valid
var errorBadRequest = errors.New("the request is not valid")

// A handler that returns the failure to answer with
type handler func(response http.ResponseWriter, request *http.Request) error

// Runs the handler, and answers with its failure
func (handle handler) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	// The handler writes the answer itself when it works
	failure := handle(response, request)

	if failure != nil {
		writeFailure(response, failure)
	}
}

// Reads the JSON body of a request
func readBody(request *http.Request, body any) error {
	// The reason of a broken body stays out of the answer
	failure := json.NewDecoder(request.Body).Decode(body)

	if failure != nil {
		return errorBadRequest
	}

	return nil
}

// Answers 401, with the address of the protected resource metadata
func unauthorized(response http.ResponseWriter, publicURL string) {
	// The client reads this header to find the sign-in
	response.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+publicURL+`/.well-known/oauth-protected-resource/mcp"`)
	writeJSON(response, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
}

// Writes a JSON answer
func writeJSON(response http.ResponseWriter, status int, value any) {
	// The headers go before the body
	response.Header().Set("Content-Type", "application/json")
	response.WriteHeader(status)

	// The body, as the last part of the answer
	failure := json.NewEncoder(response).Encode(value)

	// The client went away, and nobody reads the answer
	if failure != nil {
		slog.Warn("Answer not written", "error", failure)
	}
}

// Maps each known failure to its status, and logs the others as 500
func writeFailure(response http.ResponseWriter, failure error) {
	// A request that is not valid
	if errors.Is(failure, errorBadRequest) {
		http.Error(response, failure.Error(), http.StatusBadRequest)
		return
	}

	// A request that did not pass the sign-in proxy
	if errors.Is(failure, errorNoOwner) {
		http.Error(response, failure.Error(), http.StatusForbidden)
		return
	}

	// A token that is not valid
	if errors.Is(failure, ErrorInvalidToken) {
		http.Error(response, failure.Error(), http.StatusForbidden)
		return
	}

	// The text of an unknown failure can hold internal data, so only the log gets it
	slog.Error("Request failed", "error", failure)
	http.Error(response, "internal error", http.StatusInternalServerError)
}
