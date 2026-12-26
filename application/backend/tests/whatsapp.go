package tests

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow/proto/waAdv"
	whatsmeowstore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
)

// The session store of whatsmeow in the database
func Sessions(test *testing.T, databaseURL string) *sqlstore.Container {
	test.Helper()
	container, failure := sqlstore.New(test.Context(), "pgx", databaseURL, nil)
	require.NoError(test, failure)
	test.Cleanup(func() {
		require.NoError(test, container.Close())
	})

	return container
}

// A stored session of a linked phone. The signatures only have the length that the table checks.
func Link(test *testing.T, container *sqlstore.Container, deviceJID types.JID, hiddenJID types.JID) *whatsmeowstore.Device {
	test.Helper()
	device := container.NewDevice()
	device.ID = &deviceJID
	device.LID = hiddenJID
	device.Account = &waAdv.ADVSignedDeviceIdentity{
		Details:             []byte{},
		AccountSignature:    bytes.Repeat([]byte{1}, 64),
		AccountSignatureKey: bytes.Repeat([]byte{1}, 32),
		DeviceSignature:     bytes.Repeat([]byte{1}, 64),
	}
	require.NoError(test, container.PutDevice(test.Context(), device))

	return device
}
