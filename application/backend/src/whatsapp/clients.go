package whatsapp

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"go.mau.fi/whatsmeow"
	whatsmeowstore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"

	"whatsapp-mcp/src/database"
	"whatsapp-mcp/src/store"
)

// How long a logout waits for WhatsApp, shorter than the activity, so that the delete of the session still has time
const logoutTimeout = 10 * time.Second

// The answer to a send for an owner with no open connection in this worker
var ErrorNotConnected = errors.New("whatsapp is not connected")

// The open WhatsApp clients of the worker, one for each owner
type Clients struct {
	// The session store of whatsmeow, with the devices of all owners
	container *sqlstore.Container

	// The tables of WhatsApp MCP
	store *store.Store

	// The task queue that only this worker reads
	workerQueue string

	// Guards the connections
	mutex sync.Mutex

	// The open connections, by the email of their owner
	connections map[string]*Connection
}

// Makes the registry of the clients of the worker
func NewClients(container *sqlstore.Container, sessionStore *store.Store, workerQueue string) *Clients {
	return &Clients{
		container:   container,
		store:       sessionStore,
		workerQueue: workerQueue,
		connections: map[string]*Connection{},
	}
}

// Opens the client of the owner: it resumes the linked device, or pairs a new one with a QR code
func (clients *Clients) Open(activityContext context.Context, ownerEmail string) (*Connection, error) {
	// The row of the owner, with the account of the last pairing
	device, failure := clients.store.Device(activityContext, ownerEmail)

	if failure != nil {
		return nil, failure
	}

	// The session of the account, or an empty one for a pairing
	whatsAppDevice, failure := clients.ResumeDevice(activityContext, ownerEmail, device)

	if failure != nil {
		return nil, failure
	}

	// The client is ready, but it is not connected
	connection := clients.NewConnection(activityContext, ownerEmail, whatsAppDevice)

	// A device with no account pairs with a QR code, which the page shows
	if connection.client.Store.ID == nil {
		qrChannel, failure := connection.client.GetQRChannel(connection.connectionContext)

		if failure != nil {
			connection.cancel()
			return nil, failure
		}

		go connection.WatchQRCodes(qrChannel)
	}

	// An older client stops before this one connects
	clients.Register(connection)

	// From now on the changes of the phone come to this worker
	failure = clients.store.ClaimDevice(activityContext, ownerEmail, clients.workerQueue)

	if failure != nil {
		clients.Close(connection)
		return nil, failure
	}

	// The client connects, and its events start
	failure = connection.client.Connect()

	if failure != nil {
		clients.Close(connection)
		return nil, failure
	}

	return connection, nil
}

// Makes the client of the owner on the device, with no network yet
func (clients *Clients) NewConnection(activityContext context.Context, ownerEmail string, whatsAppDevice *whatsmeowstore.Device) *Connection {
	// The client keeps the values of the activity context, but not its end
	connectionContext, cancel := context.WithCancel(context.WithoutCancel(activityContext))
	connection := &Connection{
		ownerEmail:        ownerEmail,
		connectionContext: connectionContext,
		cancel:            cancel,
		container:         clients.container,
		client:            whatsmeow.NewClient(whatsAppDevice, nil),
		store:             clients.store,
		done:              make(chan struct{}),
	}
	connection.client.EnableAutoReconnect = true

	// A full sync sends the lists of the phone as events, which the store needs, also the first sync after a pairing
	connection.client.EmitAppStateEventsOnFullSync = true
	connection.client.AddEventHandler(connection.Handle)

	// A scan of an account that another owner has is refused before the phone links the device
	connection.client.PrePairCallback = connection.MayPair

	return connection
}

// Makes the connection the one of its owner. An older one in this worker, for example of an attempt that Temporal gave up, stops first, so that two clients never share a session.
func (clients *Clients) Register(connection *Connection) {
	// The lock covers only the map, because a close waits for the network
	clients.mutex.Lock()
	older, found := clients.connections[connection.ownerEmail]
	clients.connections[connection.ownerEmail] = connection
	clients.mutex.Unlock()

	// The older client of the same owner
	if found {
		older.close()
	}
}

// Closes the connection, and takes it out of the registry only when it is still the connection of its owner
func (clients *Clients) Close(connection *Connection) {
	// The close waits for the network, so it runs with no lock
	defer connection.close()
	clients.mutex.Lock()
	registered := clients.connections[connection.ownerEmail] == connection

	// Another attempt can have its own connection here already
	if registered {
		delete(clients.connections, connection.ownerEmail)
	}

	clients.mutex.Unlock()

	// The other attempt keeps the device
	if !registered {
		return
	}

	// The client stops first, so that no late event marks the device connected again
	connection.client.Disconnect()
	connection.logFailure("release the device", clients.store.ReleaseDevice(connection.connectionContext, connection.ownerEmail, clients.workerQueue))
}

// The open connection of the owner, or ErrorNotConnected
func (clients *Clients) Connection(ownerEmail string) (*Connection, error) {
	// The activities of the worker run at the same time
	clients.mutex.Lock()
	defer clients.mutex.Unlock()

	// Each owner has at most one connection
	connection, found := clients.connections[ownerEmail]

	// The connection runs on another worker, or the phone logged out
	if !found {
		return nil, ErrorNotConnected
	}

	return connection, nil
}

// Logs the owner out of WhatsApp, which unlinks the device on the phone, and ends the connection. With no open client in this worker, it deletes the stored sessions of the account, and the phone keeps the device until the person removes it.
func (clients *Clients) LogOut(requestContext context.Context, ownerEmail string) error {
	// The open client of the owner in this worker
	connection, failure := clients.Connection(ownerEmail)

	// The client is not open, for example while the phone is offline
	if errors.Is(failure, ErrorNotConnected) {
		return clients.deleteSessions(requestContext, ownerEmail)
	}

	if failure != nil {
		return failure
	}

	// The caller deletes the rows next, and a history that still comes must not write new ones
	connection.stopWrites()

	// A pairing has no account to log out of, so the connection only ends
	if connection.client.Store.ID == nil {
		connection.end(nil)
		return nil
	}

	// whatsmeow tells WhatsApp, disconnects and deletes the session
	logoutContext, cancel := context.WithTimeout(requestContext, logoutTimeout)
	defer cancel()

	// The phone removes the linked device
	failure = connection.client.Logout(logoutContext)

	// With no network the phone keeps the device until the person removes it, and the session goes here
	if failure != nil {
		connection.logFailure("tell WhatsApp about the logout", failure)
		connection.client.Disconnect()
		failure = connection.client.Store.Delete(requestContext)
	}

	if failure != nil {
		return failure
	}

	// The connection activity ends, as after a logout on the phone
	connection.end(nil)

	return nil
}

// Deletes each stored session of the account of the owner
func (clients *Clients) deleteSessions(requestContext context.Context, ownerEmail string) error {
	// The row of the owner names the account
	device, failure := clients.store.Device(requestContext, ownerEmail)

	// An owner who never visited the page has no device
	if errors.Is(failure, pgx.ErrNoRows) {
		return nil
	}

	if failure != nil {
		return failure
	}

	// An owner who never paired, or who logged out, has no session
	if !device.Jid.Valid {
		return nil
	}

	// The account of the sessions
	accountJID, failure := types.ParseJID(device.Jid.String)

	if failure != nil {
		return failure
	}

	// Each pairing can have left a session
	sessions, failure := sessionsOfAccount(requestContext, clients.container, accountJID)

	if failure != nil {
		return failure
	}

	// With no session, no worker can connect to the account again
	for _, session := range sessions {
		failure = session.Delete(requestContext)

		if failure != nil {
			return failure
		}
	}

	return nil
}

// The linked device of the owner in the session store, or a new device for an owner with no session
func (clients *Clients) ResumeDevice(activityContext context.Context, ownerEmail string, device database.Device) (*whatsmeowstore.Device, error) {
	// An owner who never paired, or who logged out
	if !device.Jid.Valid {
		return clients.container.NewDevice(), nil
	}

	// The JID of the linked device is the key of its session
	if device.DeviceJid.Valid {
		deviceJID, failure := types.ParseJID(device.DeviceJid.String)

		if failure != nil {
			return nil, failure
		}

		// whatsmeow gives nil for a session that it does not have
		whatsAppDevice, failure := clients.container.GetDevice(activityContext, deviceJID)

		if failure != nil {
			return nil, failure
		}

		// The session of the device
		if whatsAppDevice != nil {
			return whatsAppDevice, nil
		}
	}

	// A device saved before the device JID was kept: the newest session of the account, which has the highest device number
	accountJID, failure := types.ParseJID(device.Jid.String)

	if failure != nil {
		return nil, failure
	}

	// Each session of the account
	sessions, failure := sessionsOfAccount(activityContext, clients.container, accountJID)

	if failure != nil {
		return nil, failure
	}

	// The session with the highest device number
	if len(sessions) > 0 {
		return slices.MaxFunc(sessions, func(first *whatsmeowstore.Device, second *whatsmeowstore.Device) int {
			return cmp.Compare(first.ID.Device, second.ID.Device)
		}), nil
	}

	// The session is gone, for example after a logout while the worker was down, so the owner pairs again
	failure = clients.store.LogOut(activityContext, ownerEmail)

	if failure != nil {
		return nil, failure
	}

	// An empty device starts a pairing
	return clients.container.NewDevice(), nil
}

// The stored sessions of the account, which can have more than one after more than one pairing
func sessionsOfAccount(requestContext context.Context, container *sqlstore.Container, accountJID types.JID) ([]*whatsmeowstore.Device, error) {
	// The store of whatsmeow holds the sessions of all owners
	whatsAppDevices, failure := container.GetAllDevices(requestContext)

	if failure != nil {
		return nil, failure
	}

	// Only the sessions of this account
	sessions := []*whatsmeowstore.Device{}

	// The device number at the end of a JID does not count, because each pairing gets a new one
	for _, whatsAppDevice := range whatsAppDevices {
		// A session that never paired has no account
		if whatsAppDevice.ID == nil {
			continue
		}

		// The session of another account
		if whatsAppDevice.ID.ToNonAD() != accountJID.ToNonAD() {
			continue
		}

		// A session of the account
		sessions = append(sessions, whatsAppDevice)
	}

	return sessions, nil
}
