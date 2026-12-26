package tests

import (
	"context"

	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/mocks"
)

// An activity that ended
type endedActivity struct {
	client.ActivityHandle

	// The failure of the activity, nil when it worked
	failure error
}

// The end of the activity
func (ended endedActivity) Get(context.Context, any) error {
	return ended.failure
}

// A Temporal client that records the started activities, which all end with the failure
func TemporalClient(failure error) *mocks.Client {
	temporalClient := &mocks.Client{}
	temporalClient.On("ExecuteActivity", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(endedActivity{failure: failure}, nil)

	return temporalClient
}
