package server_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/mocks"

	"whatsapp-mcp/src/activities"
	"whatsapp-mcp/src/configuration"
	"whatsapp-mcp/src/server"
	"whatsapp-mcp/src/store"
	"whatsapp-mcp/tests"
)

// Two people who signed in
const (
	alice = "alice@example.com"
	bob   = "bob@example.com"
)

// The path of the device of the person on the page
const devicePath = "/api/v1/devices/mine"

// A server with a new database, and a Temporal client whose activities end with the failure
func pageServer(test *testing.T, activityFailure error) (http.Handler, *store.Store, *mocks.Client) {
	test.Helper()
	sessionStore := tests.Store(test)
	temporalClient := tests.TemporalClient(activityFailure)

	return server.New(configuration.Configuration{
		PublicURL: "https://whatsapp-mcp.example.com",
	}, signingKey, sessionStore, temporalClient).Handler(), sessionStore, temporalClient
}

// A request of the page, from the person that the sign-in proxy signed in, or from nobody when the email is empty
func pageRequest(method string, path string, body string, ownerEmail string) *http.Request {
	request := httptest.NewRequest(method, path, strings.NewReader(body))

	if ownerEmail != "" {
		request.Header.Set("X-Forwarded-Email", ownerEmail)
	}

	return request
}

// True when the page shows the write access of the person as on
func writeAllowed(test *testing.T, handler http.Handler, ownerEmail string) bool {
	test.Helper()
	return decode(test, send(test, handler, pageRequest(http.MethodGet, devicePath, "", ownerEmail), http.StatusOK))["write_allowed"].(bool)
}

// No route of the page works with no signed-in person
func TestPageNeedsSignIn(test *testing.T) {
	handler, _, temporalClient := pageServer(test, nil)
	authorization := token(test, "authorization", map[string]string{"redirect_uri": redirectURI})

	for _, request := range []*http.Request{
		pageRequest(http.MethodGet, devicePath, "", ""),
		pageRequest(http.MethodPatch, devicePath, `{"write_allowed": true}`, ""),
		pageRequest(http.MethodDelete, devicePath, "", ""),
		pageRequest(http.MethodPost, "/api/v1/devices/mine/test", "", ""),
		pageRequest(http.MethodPost, "/api/v1/lists", `{"name": "Read-deny"}`, ""),
		pageRequest(http.MethodPost, "/api/v1/authorizations", `{"authorization": "`+authorization+`"}`, ""),
	} {
		send(test, handler, request, http.StatusForbidden)
	}

	require.Empty(test, temporalClient.Calls)
}

// The page shows the QR code before the pairing, and the phone and the missing lists of the person after it
func TestDeviceOfThePage(test *testing.T) {
	handler, sessionStore, _ := pageServer(test, nil)
	tests.NewPerson(test, sessionStore, bob).SaveList("1", store.ReadDenyList)
	person := tests.NewPerson(test, sessionStore, alice)
	person.SaveList("1", store.ReadAllowList)
	require.NoError(test, sessionStore.ShowQRCode(test.Context(), alice, "the code"))
	device := decode(test, send(test, handler, pageRequest(http.MethodGet, devicePath, "", alice), http.StatusOK))
	require.Equal(test, "the code", device["qr_code"])
	require.Empty(test, device["phone"])
	require.Equal(test, false, device["account_taken"])

	// A scan of the phone of another person shows until the person links their own
	require.NoError(test, sessionStore.SetAccountTaken(test.Context(), alice, true))
	device = decode(test, send(test, handler, pageRequest(http.MethodGet, devicePath, "", alice), http.StatusOK))
	require.Equal(test, true, device["account_taken"])

	require.NoError(test, sessionStore.LinkDevice(test.Context(), alice, "15550100@s.whatsapp.net", "15550100:5@s.whatsapp.net"))
	device = decode(test, send(test, handler, pageRequest(http.MethodGet, devicePath, "", alice), http.StatusOK))
	require.Empty(test, device["qr_code"])
	require.Equal(test, false, device["account_taken"])
	require.Equal(test, "+15550100", device["phone"])
	require.Equal(test, []any{store.ReadDenyList, store.WriteDenyList, store.WriteAllowList}, device["missing_lists"])
}

// A read of the device starts the connection of the person, also when the device looks connected, because its activity can be lost
func TestReadStartsConnection(test *testing.T) {
	handler, sessionStore, temporalClient := pageServer(test, nil)
	tests.NewPerson(test, sessionStore, alice)
	require.NoError(test, sessionStore.LinkDevice(test.Context(), alice, "15550100@s.whatsapp.net", "15550100:5@s.whatsapp.net"))
	require.NoError(test, sessionStore.SetConnected(test.Context(), alice, true))
	send(test, handler, pageRequest(http.MethodGet, devicePath, "", alice), http.StatusOK)

	require.Len(test, temporalClient.Calls, 1)
	arguments := temporalClient.Calls[0].Arguments
	options := arguments.Get(1).(client.StartActivityOptions)
	require.Equal(test, "connection-alice@example.com", options.ID)
	require.Equal(test, enums.ACTIVITY_ID_CONFLICT_POLICY_USE_EXISTING, options.ActivityIDConflictPolicy)
	require.Equal(test, alice, arguments.Get(3))
}

// The write access starts off, and changes only for the person who asks
func TestWriteAccess(test *testing.T) {
	handler, _, _ := pageServer(test, nil)

	for _, ownerEmail := range []string{alice, bob} {
		require.False(test, writeAllowed(test, handler, ownerEmail))
	}

	send(test, handler, pageRequest(http.MethodPatch, devicePath, `{"write_allowed": true}`, alice), http.StatusNoContent)
	require.True(test, writeAllowed(test, handler, alice))
	require.False(test, writeAllowed(test, handler, bob))

	// A body with no value changes nothing
	for _, body := range []string{`{}`, `{"write_allowed": null}`, `not json`} {
		send(test, handler, pageRequest(http.MethodPatch, devicePath, body, alice), http.StatusBadRequest)
		require.True(test, writeAllowed(test, handler, alice))
	}

	send(test, handler, pageRequest(http.MethodPatch, devicePath, `{"write_allowed": false}`, alice), http.StatusNoContent)
	require.False(test, writeAllowed(test, handler, alice))
}

// Each action of the page runs its activity for the person who asks, one run at a time
func TestPageActivities(test *testing.T) {
	cases := []struct {
		// The name of the case
		name string

		// The request of Alice
		request *http.Request

		// The identifier of the activity, which no other person shares
		identifier string

		// The input of the activity
		input any
	}{
		{
			name:       "disconnect",
			request:    pageRequest(http.MethodDelete, devicePath, "", alice),
			identifier: "purge-alice@example.com",
			input:      alice,
		},
		{
			name:       "send a test message",
			request:    pageRequest(http.MethodPost, "/api/v1/devices/mine/test", "", alice),
			identifier: "send-test-alice@example.com",
			input:      alice,
		},
		{
			name:       "make a list",
			request:    pageRequest(http.MethodPost, "/api/v1/lists", `{"name": "Write-deny"}`, alice),
			identifier: "create-list-Write-deny-alice@example.com",
			input: activities.CreateListInput{
				OwnerEmail: alice,
				ListName:   store.WriteDenyList,
			},
		},
	}

	for _, testCase := range cases {
		test.Run(testCase.name, func(test *testing.T) {
			handler, _, temporalClient := pageServer(test, nil)
			send(test, handler, testCase.request, http.StatusNoContent)

			require.Len(test, temporalClient.Calls, 1)
			arguments := temporalClient.Calls[0].Arguments
			options := arguments.Get(1).(client.StartActivityOptions)
			require.Equal(test, testCase.identifier, options.ID)
			require.Equal(test, enums.ACTIVITY_ID_CONFLICT_POLICY_USE_EXISTING, options.ActivityIDConflictPolicy)
			require.Equal(test, testCase.input, arguments.Get(3))
		})
	}
}

// The page never makes a list that is not a list of the rules
func TestRefusedList(test *testing.T) {
	handler, _, temporalClient := pageServer(test, nil)
	send(test, handler, pageRequest(http.MethodPost, "/api/v1/lists", `{"name": "Friends"}`, alice), http.StatusBadRequest)
	require.Empty(test, temporalClient.Calls)
}

// A disconnect that failed, or that still runs, never looks like one that is done
func TestUnfinishedDisconnect(test *testing.T) {
	cases := []struct {
		// The name of the case
		name string

		// The error of the Temporal client
		failure error

		// The status of the answer
		status int
	}{
		{name: "failed", failure: errors.New("the worker is down"), status: http.StatusBadGateway},
		{name: "still runs", failure: serviceerror.NewDeadlineExceeded("context deadline exceeded"), status: http.StatusAccepted},
	}

	for _, testCase := range cases {
		test.Run(testCase.name, func(test *testing.T) {
			handler, _, _ := pageServer(test, testCase.failure)
			send(test, handler, pageRequest(http.MethodDelete, devicePath, "", alice), testCase.status)
		})
	}
}
