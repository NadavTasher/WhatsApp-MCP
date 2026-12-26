package activities

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"google.golang.org/grpc/codes"

	"whatsapp-mcp/src/store"
)

// How long one change of the phone may take, for example a send
const changeTimeout = 30 * time.Second

// The longest wait of a change for the worker of the phone, after which it does not run, so that a send never goes out late
const changeStartTimeout = 10 * time.Second

// The longest time of a purge with all its attempts
const purgeTimeout = 2 * time.Minute

// How long Temporal waits for a heartbeat before it starts the connection on another attempt. A long history sync can slow the heartbeats.
const heartbeatTimeout = 3 * time.Minute

// The longest life of one attempt of the connection, after which Temporal starts the next attempt
const connectionLifetime = 30 * 24 * time.Hour

// The first and the longest wait between two attempts of the connection
const connectionRetryInterval = 10 * time.Second
const connectionMaximumRetryInterval = 5 * time.Minute

// The activities of the worker, which Temporal calls by their method names
var worker *Activities

// Starts the activities, each on the worker that can run it
type Client struct {
	// The Temporal client
	Temporal client.Client

	// The tables of WhatsApp MCP, which know the worker of each phone
	Store *store.Store

	// The task queue that all workers read
	TaskQueue string
}

// Keeps the WhatsApp client of the owner open until the owner logs out, unless it is open already
func (activities *Client) Connect(requestContext context.Context, ownerEmail string) error {
	// The activity runs for weeks with a heartbeat, and each failed attempt starts again, with no end
	_, failure := activities.Temporal.ExecuteActivity(requestContext, client.StartActivityOptions{
		ID:                       "connection-" + ownerEmail,
		TaskQueue:                activities.TaskQueue,
		StartToCloseTimeout:      connectionLifetime,
		HeartbeatTimeout:         heartbeatTimeout,
		ActivityIDConflictPolicy: enums.ACTIVITY_ID_CONFLICT_POLICY_USE_EXISTING,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval: connectionRetryInterval,
			MaximumInterval: connectionMaximumRetryInterval,
		},
	}, worker.Connect, ownerEmail)

	return failure
}

// Sends one message of the MCP. Temporal gets only the identifier, so that it never stores the text.
func (activities *Client) Send(requestContext context.Context, ownerEmail string, outgoingMessageIdentifier int64) (client.ActivityHandle, error) {
	return activities.changePhone(requestContext, ownerEmail, "send-"+strconv.FormatInt(outgoingMessageIdentifier, 10), worker.Send, outgoingMessageIdentifier)
}

// Sends the test message to the own chat of the owner
func (activities *Client) SendTest(requestContext context.Context, ownerEmail string) (client.ActivityHandle, error) {
	return activities.changePhone(requestContext, ownerEmail, "send-test-"+ownerEmail, worker.SendTest, ownerEmail)
}

// Makes one list of the rules, empty, on the phone, unless the phone has it
func (activities *Client) CreateList(requestContext context.Context, input CreateListInput) (client.ActivityHandle, error) {
	return activities.changePhone(requestContext, input.OwnerEmail, "create-list-"+input.ListName+"-"+input.OwnerEmail, worker.CreateList, input)
}

// Puts a chat in a list of the rules on the phone
func (activities *Client) AddChatToList(requestContext context.Context, input AddChatToListInput) (client.ActivityHandle, error) {
	return activities.changePhone(requestContext, input.OwnerEmail, "add-to-list-"+input.ListName+"-"+input.ChatJID+"-"+input.OwnerEmail, worker.AddChatToList, input)
}

// Logs the owner out of WhatsApp and deletes every row of the owner
func (activities *Client) Purge(requestContext context.Context, ownerEmail string) (client.ActivityHandle, error) {
	// The worker that has the client must close it
	taskQueue, failure := activities.queueOf(requestContext, ownerEmail)

	if failure != nil {
		return nil, failure
	}

	// A second attempt finds the client closed and the rows gone, so the purge can run again. It does not run after the person who started it gave up.
	return activities.Temporal.ExecuteActivity(requestContext, client.StartActivityOptions{
		ID:                       "purge-" + ownerEmail,
		TaskQueue:                taskQueue,
		ScheduleToCloseTimeout:   purgeTimeout,
		StartToCloseTimeout:      changeTimeout,
		ActivityIDConflictPolicy: enums.ACTIVITY_ID_CONFLICT_POLICY_USE_EXISTING,
	}, worker.Purge, ownerEmail)
}

// Starts a change of the phone. It runs once, because WhatsApp can have a failed change already, and a second start waits for the one that runs.
func (activities *Client) changePhone(requestContext context.Context, ownerEmail string, identifier string, activity any, input any) (client.ActivityHandle, error) {
	// Only the worker that has the client can change the phone
	taskQueue, failure := activities.queueOf(requestContext, ownerEmail)

	if failure != nil {
		return nil, failure
	}

	return activities.Temporal.ExecuteActivity(requestContext, client.StartActivityOptions{
		ID:                       identifier,
		TaskQueue:                taskQueue,
		ScheduleToStartTimeout:   changeStartTimeout,
		StartToCloseTimeout:      changeTimeout,
		ActivityIDConflictPolicy: enums.ACTIVITY_ID_CONFLICT_POLICY_USE_EXISTING,
		RetryPolicy: &temporal.RetryPolicy{
			MaximumAttempts: 1,
		},
	}, activity, input)
}

// The task queue of the worker that has the client of the owner. With no such worker, any worker can answer that the phone is not connected.
func (activities *Client) queueOf(requestContext context.Context, ownerEmail string) (string, error) {
	// The worker writes its queue to the device when it opens the client
	device, failure := activities.Store.Device(requestContext, ownerEmail)

	// An owner who never visited the page has no device
	if errors.Is(failure, pgx.ErrNoRows) {
		return activities.TaskQueue, nil
	}

	if failure != nil {
		return "", failure
	}

	// No worker has the client
	if !device.WorkerQueue.Valid {
		return activities.TaskQueue, nil
	}

	return device.WorkerQueue.String, nil
}

// True when a wait for an activity ended before the activity. The Temporal client gives its own error for it, which is not the one of the context.
func StillRuns(failure error) bool {
	return serviceerror.ToStatus(failure).Code() == codes.DeadlineExceeded
}
