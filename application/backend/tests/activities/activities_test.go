package activities_test

import (
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"

	"whatsapp-mcp/src/activities"
	"whatsapp-mcp/src/store"
	"whatsapp-mcp/src/whatsapp"
	"whatsapp-mcp/tests"
)

// Two people of one server
const (
	alice = "alice@example.com"
	bob   = "bob@example.com"
)

// A chat of both people
const family = "15550001@s.whatsapp.net"

// The linked devices of the two people
var (
	aliceDevice = types.NewADJID("15550100", 0, 5)
	bobDevice   = types.NewADJID("15550200", 0, 5)
)

// The activities of a worker with no open WhatsApp client, and the environment that runs them
func newWorker(sessionStore *store.Store, container *sqlstore.Container) (*testsuite.TestActivityEnvironment, *activities.Activities) {
	suite := testsuite.WorkflowTestSuite{}
	environment := suite.NewTestActivityEnvironment()
	workerActivities := &activities.Activities{
		Store:   sessionStore,
		Clients: whatsapp.NewClients(container, sessionStore, "the queue of the worker"),
	}
	environment.RegisterActivity(workerActivities)

	return environment, workerActivities
}

// A message that waits is checked again before it goes out, so that a person can still stop it
func TestSendChecksTheAccessAgain(test *testing.T) {
	cases := []struct {
		// The name of the case
		name string

		// What the person does while the message waits
		change func(person tests.Person)

		// The error of the send. An allowed one goes on to the phone, which is not connected in this test.
		failure error
	}{
		{name: "nothing changed", change: func(tests.Person) {}, failure: whatsapp.ErrorNotConnected},
		{name: "the write access goes off", change: func(person tests.Person) {
			require.NoError(person.Test, person.Store.SetWriteAllowed(person.Test.Context(), person.Email, false))
		}, failure: activities.ErrorSendNotAllowed},
		{name: "the chat joins the Write-deny list", change: func(person tests.Person) {
			person.SaveList("1", store.WriteDenyList, family)
		}, failure: activities.ErrorSendNotAllowed},
	}

	for _, testCase := range cases {
		test.Run(testCase.name, func(test *testing.T) {
			person := tests.NewPerson(test, tests.Store(test), alice)
			person.AllowWrites()
			person.Receive(family, "1", "a question", 0)
			outgoing, failure := person.Store.CreateOutgoingMessage(test.Context(), alice, family, "an answer")
			require.NoError(test, failure)
			testCase.change(person)

			environment, workerActivities := newWorker(person.Store, nil)
			_, failure = environment.ExecuteActivity(workerActivities.Send, outgoing.Identifier)
			require.ErrorContains(test, failure, testCase.failure.Error())
		})
	}
}

// A purge deletes the session and the rows of one person, and ends an old connection of that person for good
func TestPurge(test *testing.T) {
	databaseURL := tests.DatabaseURL(test)
	sessionStore := tests.StoreAt(test, databaseURL)
	container := tests.Sessions(test, databaseURL)

	for ownerEmail, device := range map[string]types.JID{alice: aliceDevice, bob: bobDevice} {
		tests.NewPerson(test, sessionStore, ownerEmail).Receive(family, "1", "hello", 0)
		require.NoError(test, sessionStore.LinkDevice(test.Context(), ownerEmail, device.ToNonAD().String(), device.String()))
		tests.Link(test, container, device, types.EmptyJID)
	}

	environment, workerActivities := newWorker(sessionStore, container)
	_, failure := environment.ExecuteActivity(workerActivities.Purge, alice)
	require.NoError(test, failure)

	sessions, failure := container.GetAllDevices(test.Context())
	require.NoError(test, failure)
	require.Len(test, sessions, 1)
	require.Equal(test, bobDevice, *sessions[0].ID)
	messages, failure := sessionStore.RecentMessages(test.Context(), bob, family, 10)
	require.NoError(test, failure)
	require.Len(test, messages, 1)

	// With the row still there, the connect below would call the real WhatsApp
	_, failure = sessionStore.Device(test.Context(), alice)
	require.ErrorIs(test, failure, pgx.ErrNoRows)
	_, failure = environment.ExecuteActivity(workerActivities.Connect, alice)
	ended := &temporal.ApplicationError{}
	require.ErrorAs(test, failure, &ended)
	require.True(test, ended.NonRetryable())
}
