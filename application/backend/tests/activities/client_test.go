package activities_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/mocks"

	"whatsapp-mcp/src/activities"
	"whatsapp-mcp/src/store"
	"whatsapp-mcp/tests"
)

// The queue that all workers read, and the queue of the worker that has the phone of Alice
const (
	sharedQueue = "the shared queue"
	aliceQueue  = "the queue of the worker of Alice"
)

// A client of the activities, and the Temporal client that records them
func newClient(sessionStore *store.Store) (*activities.Client, *mocks.Client) {
	temporalClient := tests.TemporalClient(nil)

	return &activities.Client{
		Temporal:  temporalClient,
		Store:     sessionStore,
		TaskQueue: sharedQueue,
	}, temporalClient
}

// The options of the only activity that started
func startedOptions(test *testing.T, temporalClient *mocks.Client) client.StartActivityOptions {
	test.Helper()
	require.Len(test, temporalClient.Calls, 1)

	return temporalClient.Calls[0].Arguments.Get(1).(client.StartActivityOptions)
}

// A change goes to the worker that has the phone, and a failed one never runs again, because WhatsApp can have it already
func TestPhoneChanges(test *testing.T) {
	changes := map[string]func(requestContext context.Context, activitiesClient *activities.Client) (client.ActivityHandle, error){
		"send a message": func(requestContext context.Context, activitiesClient *activities.Client) (client.ActivityHandle, error) {
			return activitiesClient.Send(requestContext, alice, 1)
		},
		"send a test message": func(requestContext context.Context, activitiesClient *activities.Client) (client.ActivityHandle, error) {
			return activitiesClient.SendTest(requestContext, alice)
		},
		"make a list": func(requestContext context.Context, activitiesClient *activities.Client) (client.ActivityHandle, error) {
			return activitiesClient.CreateList(requestContext, activities.CreateListInput{
				OwnerEmail: alice,
				ListName:   store.DenylistList,
			})
		},
		"add a chat to a list": func(requestContext context.Context, activitiesClient *activities.Client) (client.ActivityHandle, error) {
			return activitiesClient.AddChatToList(requestContext, activities.AddChatToListInput{
				OwnerEmail: alice,
				ChatJID:    family,
				ListName:   store.DenylistList,
			})
		},
	}

	for name, start := range changes {
		test.Run(name, func(test *testing.T) {
			person := tests.NewPerson(test, tests.Store(test), alice)
			require.NoError(test, person.Store.ClaimDevice(test.Context(), alice, aliceQueue))
			activitiesClient, temporalClient := newClient(person.Store)
			_, failure := start(test.Context(), activitiesClient)
			require.NoError(test, failure)
			options := startedOptions(test, temporalClient)
			require.Equal(test, aliceQueue, options.TaskQueue)
			require.EqualValues(test, 1, options.RetryPolicy.MaximumAttempts)
		})
	}
}

// A purge goes to the worker that has the phone, and to any worker when no worker has it, also after the last worker closed it
func TestPurgeQueue(test *testing.T) {
	cases := []struct {
		// The name of the case
		name string

		// The workers that opened the phone, in order
		claims []string

		// The worker that closed it, or empty
		release string

		// The queue of the purge
		queue string
	}{
		{name: "no worker has the phone", queue: sharedQueue},
		{name: "a worker has the phone", claims: []string{aliceQueue}, queue: aliceQueue},
		{name: "the worker closed the phone", claims: []string{aliceQueue}, release: aliceQueue, queue: sharedQueue},
		{name: "an old worker closes late", claims: []string{"the queue of an old worker", aliceQueue}, release: "the queue of an old worker", queue: aliceQueue},
	}

	for _, testCase := range cases {
		test.Run(testCase.name, func(test *testing.T) {
			person := tests.NewPerson(test, tests.Store(test), alice)

			for _, workerQueue := range testCase.claims {
				require.NoError(test, person.Store.ClaimDevice(test.Context(), alice, workerQueue))
			}

			require.NoError(test, person.Store.ReleaseDevice(test.Context(), alice, testCase.release))
			activitiesClient, temporalClient := newClient(person.Store)
			_, failure := activitiesClient.Purge(test.Context(), alice)
			require.NoError(test, failure)
			require.Equal(test, testCase.queue, startedOptions(test, temporalClient).TaskQueue)
		})
	}
}

// A connection starts on the queue of all workers, and opens again after each failure, with a heartbeat, so that a dead worker does not keep it
func TestConnectionOpensAgain(test *testing.T) {
	activitiesClient, temporalClient := newClient(nil)
	require.NoError(test, activitiesClient.Connect(test.Context(), alice))
	options := startedOptions(test, temporalClient)
	require.Equal(test, sharedQueue, options.TaskQueue)
	require.Zero(test, options.RetryPolicy.MaximumAttempts)
	require.NotZero(test, options.HeartbeatTimeout)
}
