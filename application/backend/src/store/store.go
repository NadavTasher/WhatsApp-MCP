package store

import (
	"context"
	"crypto/rand"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"whatsapp-mcp/src/database"
)

// The bytes of the key that signs the OAuth tokens, the size of the SHA-256 of the signature
const signingKeyBytes = 32

// The tables of WhatsApp MCP. Each method works on the rows of one owner.
type Store struct {
	// The connections of the process
	pool *pgxpool.Pool

	// The queries that sqlc made
	queries *database.Queries
}

// Makes the store on the pool of the process
func New(pool *pgxpool.Pool) *Store {
	return &Store{
		pool:    pool,
		queries: database.New(pool),
	}
}

// Fails when the database is not reachable
func (store *Store) Ping(requestContext context.Context) error {
	return store.pool.Ping(requestContext)
}

// The key that signs the OAuth tokens. The first call makes a random one, and every later call gives the same.
func (store *Store) SigningKey(requestContext context.Context) ([]byte, error) {
	// A new key, which the store takes only when it has none
	newKey := make([]byte, signingKeyBytes)
	_, failure := rand.Read(newKey)

	if failure != nil {
		return nil, failure
	}

	// A key that is stored already stays, because a new one signs out every connector
	failure = store.queries.EnsureSigningKey(requestContext, newKey)

	if failure != nil {
		return nil, failure
	}

	// The stored key, which can be older than the new one
	return store.queries.GetSigningKey(requestContext)
}

// The phone removed the linked device, so the next connection pairs again. The rows of the account go, so that the next account never sees them, and the write access goes off.
func (store *Store) LogOut(requestContext context.Context, ownerEmail string) error {
	// The rows and the state of the device change together
	return store.inTransaction(requestContext, func(queries *database.Queries) error {
		// The rows of the account that logged out
		failure := deleteAccount(requestContext, queries, ownerEmail)

		if failure != nil {
			return failure
		}

		// The device row stays, for the next pairing
		return queries.LogOutDevice(requestContext, ownerEmail)
	})
}

// Deletes every row of the owner, also the device row, so that a new person with the same email starts empty
func (store *Store) Purge(requestContext context.Context, ownerEmail string) error {
	// All rows go, or none
	return store.inTransaction(requestContext, func(queries *database.Queries) error {
		// The rows of the account
		failure := deleteAccount(requestContext, queries, ownerEmail)

		if failure != nil {
			return failure
		}

		// The device row goes last
		return queries.DeleteDevice(requestContext, ownerEmail)
	})
}

// Deletes the chats, the messages, the sent messages and the lists of the account of the owner
func deleteAccount(requestContext context.Context, queries *database.Queries, ownerEmail string) error {
	// One delete for each table
	for _, remove := range []func(context.Context, string) error{
		queries.DeleteMessagesOfOwner,
		queries.DeleteOutgoingMessagesOfOwner,
		queries.DeleteChatsOfOwner,
		queries.DeleteChatListMembersOfOwner,
		queries.DeleteChatListsOfOwner,
	} {
		failure := remove(requestContext, ownerEmail)

		if failure != nil {
			return failure
		}
	}

	return nil
}

// The time of the database, which a full sync of the lists starts at
func (store *Store) DatabaseTime(requestContext context.Context) (pgtype.Timestamptz, error) {
	return store.queries.DatabaseTime(requestContext)
}

// The time of a message, for the queries
func Timestamp(value time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: value, Valid: true}
}

// Runs the queries in one transaction, which commits when the function returns no error
func (store *Store) inTransaction(requestContext context.Context, run func(queries *database.Queries) error) error {
	// The transaction takes one connection of the pool
	transaction, failure := store.pool.Begin(requestContext)

	if failure != nil {
		return failure
	}

	// A commit before makes the rollback do nothing
	defer transaction.Rollback(requestContext) //nolint:errcheck // The rollback after a commit always fails, and a failed rollback changes nothing

	// Every query of the function runs in the transaction
	failure = run(store.queries.WithTx(transaction))

	if failure != nil {
		return failure
	}

	// Every query worked
	return transaction.Commit(requestContext)
}

// The text with the wildcards of LIKE escaped, so that a search for 50% finds the text 50%
func escapeLike(text string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(text)
}
