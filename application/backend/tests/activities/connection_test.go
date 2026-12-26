package activities_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/temporal"

	"whatsapp-mcp/src/activities"
	"whatsapp-mcp/src/whatsapp"
)

// A pairing that nobody finished does not start again by itself, a replaced connection does, and a logout is no error
func TestConnectionEnd(test *testing.T) {
	ended := &temporal.ApplicationError{}
	require.ErrorAs(test, activities.ConnectionEnd(whatsapp.ErrorPairingEnded), &ended)
	require.True(test, ended.NonRetryable())
	require.ErrorIs(test, activities.ConnectionEnd(whatsapp.ErrorStreamReplaced), whatsapp.ErrorStreamReplaced)
	require.NoError(test, activities.ConnectionEnd(nil))
}
