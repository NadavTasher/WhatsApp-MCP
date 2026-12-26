package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"go.temporal.io/sdk/client"

	"whatsapp-mcp/src/activities"
	"whatsapp-mcp/src/store"
)

// How long the page waits for the activity that makes a list or deletes the device,
// shorter than the 30 seconds that the sign-in proxy and the load balancer give a request
const pageWaitTimeout = 20 * time.Second

// The header where the sign-in proxy sends the email of the person who signed in
const ownerHeader = "X-Forwarded-Email"

// The answer to a request with no email of the sign-in proxy
var errorNoOwner = errors.New("no signed-in user")

// A handler of the page, for the person who signed in
type pageHandler func(response http.ResponseWriter, request *http.Request, ownerEmail string) error

// Runs the handler for the person of the sign-in proxy, and answers with its failure
func (handle pageHandler) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	// Every request of the page belongs to one person
	ownerEmail, failure := owner(request)

	if failure != nil {
		writeFailure(response, failure)
		return
	}

	// The handler works only on the rows of this person
	failure = handle(response, request, ownerEmail)

	if failure != nil {
		writeFailure(response, failure)
	}
}

// What the page shows
type deviceView struct {
	// True while WhatsApp is connected
	Connected bool `json:"connected"`

	// The phone number of the linked account, empty before the pairing
	Phone string `json:"phone"`

	// The text of the pairing QR code, empty when the device is linked or no code came yet
	QRCode string `json:"qr_code"`

	// The address of the MCP server, for the custom connector of an assistant
	MCPURL string `json:"mcp_url"`

	// The lists of the rules that the phone does not have, empty before the pairing
	MissingLists []string `json:"missing_lists"`

	// True when the assistant can send messages
	WriteAllowed bool `json:"write_allowed"`

	// True after a scan of a phone number that another person linked
	AccountTaken bool `json:"account_taken"`

	// The time of the last event from WhatsApp, null before the first one
	LastSync pgtype.Timestamptz `json:"last_sync"`
}

// The device of the person on the page: the QR code before the pairing, the MCP address after it. The read starts a connection that does not run, so the page only shows the state.
func (server *Server) readDevice(response http.ResponseWriter, request *http.Request, ownerEmail string) error {
	// The connection writes its QR code to this row
	failure := server.store.EnsureDevice(request.Context(), ownerEmail)

	if failure != nil {
		return failure
	}

	// The state of the WhatsApp account
	device, failure := server.store.Device(request.Context(), ownerEmail)

	if failure != nil {
		return failure
	}

	// The connection of the person, which stays when it runs already
	failure = server.activities.Connect(request.Context(), ownerEmail)

	if failure != nil {
		return failure
	}

	// Before the pairing the lists of the phone are not known
	missingLists := []string{}

	// The page has a button for each missing list
	if device.Jid.Valid {
		missingLists, failure = server.store.MissingLists(request.Context(), ownerEmail)
	}

	if failure != nil {
		return failure
	}

	// Everything that the page shows, in one answer
	writeJSON(response, http.StatusOK, deviceView{
		Connected:    device.Connected,
		Phone:        store.Phone(device),
		QRCode:       device.QrCode.String,
		MCPURL:       server.configuration.PublicURL + "/mcp",
		MissingLists: missingLists,
		WriteAllowed: device.WriteAllowed,
		AccountTaken: device.AccountTaken,
		LastSync:     device.SyncedAt,
	})

	return nil
}

// Allows or refuses the messages of the assistant of the person
func (server *Server) changeDevice(response http.ResponseWriter, request *http.Request, ownerEmail string) error {
	// A pointer, so that a request with no value never changes the access
	body := struct {
		WriteAllowed *bool `json:"write_allowed"`
	}{}
	failure := readBody(request, &body)

	if failure != nil {
		return failure
	}

	// A request with no value
	if body.WriteAllowed == nil {
		return errorBadRequest
	}

	// Every later send reads this value
	failure = server.store.SetWriteAllowed(request.Context(), ownerEmail, *body.WriteAllowed)

	if failure != nil {
		return failure
	}

	// The page knows the value that it sent
	response.WriteHeader(http.StatusNoContent)

	return nil
}

// Unlinks the phone of the person and deletes their rows
func (server *Server) deleteDevice(response http.ResponseWriter, request *http.Request, ownerEmail string) error {
	// A second press while a run is not done waits for the same run
	run, failure := server.activities.Purge(request.Context(), ownerEmail)

	if failure != nil {
		return failure
	}

	// The page waits for the end, so that it shows the new state at once
	writeActivityEnd(response, request, run, "WhatsApp was not disconnected")

	return nil
}

// Sends a test message to the own chat of the person
func (server *Server) testDevice(response http.ResponseWriter, request *http.Request, ownerEmail string) error {
	// A second press while a run is not done waits for the same run
	run, failure := server.activities.SendTest(request.Context(), ownerEmail)

	if failure != nil {
		return failure
	}

	// The page shows why the message was not sent
	writeActivityEnd(response, request, run, "The test message was not sent")

	return nil
}

// Makes one list of the rules on the phone of the person, and answers when it is made, so that the page shows it at once
func (server *Server) createList(response http.ResponseWriter, request *http.Request, ownerEmail string) error {
	// The name of the list
	body := struct {
		Name string `json:"name"`
	}{}
	failure := readBody(request, &body)

	if failure != nil {
		return failure
	}

	// Only a list of the rules
	if !slices.Contains(store.ListNames, body.Name) {
		return errorBadRequest
	}

	// A second press while a run is not done waits for the same run
	run, failure := server.activities.CreateList(request.Context(), activities.CreateListInput{
		OwnerEmail: ownerEmail,
		ListName:   body.Name,
	})

	if failure != nil {
		return failure
	}

	// The page waits for the list, or shows why it was not made
	writeActivityEnd(response, request, run, "The list was not created")

	return nil
}

// Waits for an activity that the page started, and answers with its end
func writeActivityEnd(response http.ResponseWriter, request *http.Request, run client.ActivityHandle, failureText string) {
	// The wait ends before the proxy ends the request
	waitContext, cancel := context.WithTimeout(request.Context(), pageWaitTimeout)
	defer cancel()

	// The end of the activity, or of the wait
	failure := run.Get(waitContext, nil)

	// The activity still runs, and the page shows its result later
	if activities.StillRuns(failure) {
		response.WriteHeader(http.StatusAccepted)
		return
	}

	// The page shows the reason, for example a phone that is not connected
	if failure != nil {
		http.Error(response, failureText+": "+failure.Error(), http.StatusBadGateway)
		return
	}

	// The activity is done
	response.WriteHeader(http.StatusNoContent)
}

// The email of the person who signed in, from the sign-in proxy
func owner(request *http.Request) (string, error) {
	// The email from the header of the proxy
	ownerEmail := request.Header.Get(ownerHeader)

	// A request that did not pass the sign-in proxy has no person
	if ownerEmail == "" {
		return "", errorNoOwner
	}

	return ownerEmail, nil
}
