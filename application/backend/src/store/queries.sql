-- The queries of WhatsApp MCP. sqlc makes the Go functions of the package database from this file.

-- name: EnsureSigningKey :exec
INSERT INTO signing_keys (signing_key) VALUES ($1) ON CONFLICT DO NOTHING;

-- name: GetSigningKey :one
SELECT signing_key FROM signing_keys;

-- name: EnsureDevice :exec
INSERT INTO devices (owner_email) VALUES ($1) ON CONFLICT DO NOTHING;

-- name: GetDevice :one
SELECT * FROM devices WHERE owner_email = $1;

-- name: ListDevices :many
SELECT * FROM devices ORDER BY owner_email;

-- name: SetQRCode :exec
UPDATE devices SET qr_code = $2, connected = false WHERE owner_email = $1;

-- name: LinkDevice :exec
UPDATE devices SET qr_code = NULL, jid = $2, device_jid = $3, connected = true, account_taken = false WHERE owner_email = $1;

-- name: LinkedToAnotherOwner :one
SELECT EXISTS (SELECT 1 FROM devices WHERE jid = $2 AND owner_email <> $1);

-- name: SetAccountTaken :exec
UPDATE devices SET account_taken = $2 WHERE owner_email = $1;

-- name: ClearQRCode :exec
UPDATE devices SET qr_code = NULL WHERE owner_email = $1;

-- name: SetConnected :exec
UPDATE devices SET connected = $2 WHERE owner_email = $1;

-- name: ClaimDevice :exec
UPDATE devices SET worker_queue = $2 WHERE owner_email = $1;

-- name: ReleaseDevice :exec
UPDATE devices SET worker_queue = NULL, connected = false WHERE owner_email = $1 AND worker_queue = $2;

-- name: SetSynced :exec
UPDATE devices SET synced_at = now() WHERE owner_email = $1;

-- name: SetWriteAllowed :exec
UPDATE devices SET write_allowed = $2 WHERE owner_email = $1;

-- name: LogOutDevice :exec
UPDATE devices SET qr_code = NULL, jid = NULL, device_jid = NULL, connected = false, write_allowed = false, synced_at = NULL WHERE owner_email = $1;

-- name: DeleteDevice :exec
DELETE FROM devices WHERE owner_email = $1;

-- name: DeleteChatsOfOwner :exec
DELETE FROM chats WHERE owner_email = $1;

-- name: DeleteMessagesOfOwner :exec
DELETE FROM messages WHERE owner_email = $1;

-- name: DeleteOutgoingMessagesOfOwner :exec
DELETE FROM outgoing_messages WHERE owner_email = $1;

-- name: DeleteChatListsOfOwner :exec
DELETE FROM chat_lists WHERE owner_email = $1;

-- name: DeleteChatListMembersOfOwner :exec
DELETE FROM chat_list_members WHERE owner_email = $1;

-- name: DeleteChatList :exec
DELETE FROM chat_lists WHERE owner_email = $1 AND label_identifier = $2;

-- name: UpsertChatList :exec
INSERT INTO chat_lists (owner_email, label_identifier, name) VALUES ($1, $2, $3)
ON CONFLICT ON CONSTRAINT chat_lists_pkey DO UPDATE SET name = excluded.name, synced_at = now();

-- name: DeleteChatListMembers :exec
DELETE FROM chat_list_members WHERE owner_email = $1 AND label_identifier = $2;

-- name: DeleteChatListMember :exec
DELETE FROM chat_list_members WHERE owner_email = $1 AND label_identifier = $2 AND chat_jid = $3;

-- name: InsertChatListMember :exec
INSERT INTO chat_list_members (owner_email, label_identifier, chat_jid) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING;

-- name: DatabaseTime :one
SELECT now()::timestamptz;

-- name: DeleteChatListsSyncedBefore :exec
DELETE FROM chat_lists WHERE owner_email = $1 AND synced_at < $2;

-- name: DeleteChatListMembersWithNoList :exec
DELETE FROM chat_list_members WHERE chat_list_members.owner_email = sqlc.arg(owner_email) AND chat_list_members.label_identifier NOT IN (
    SELECT chat_lists.label_identifier FROM chat_lists WHERE chat_lists.owner_email = sqlc.arg(owner_email)
);

-- name: ChatListsOfOwner :many
SELECT label_identifier, name FROM chat_lists WHERE owner_email = $1;

-- name: ChatListNames :many
SELECT chat_lists.name FROM chat_lists
JOIN chat_list_members ON chat_list_members.owner_email = chat_lists.owner_email AND chat_list_members.label_identifier = chat_lists.label_identifier
WHERE chat_lists.owner_email = $1 AND chat_list_members.chat_jid = $2;

-- name: ChatListIdentifiersOfChat :many
SELECT label_identifier FROM chat_list_members WHERE owner_email = $1 AND chat_jid = $2;

-- name: ChatListMembersOfOwner :many
SELECT chat_list_members.chat_jid, chat_lists.name FROM chat_list_members
JOIN chat_lists ON chat_lists.owner_email = chat_list_members.owner_email AND chat_lists.label_identifier = chat_list_members.label_identifier
WHERE chat_list_members.owner_email = $1;

-- name: ChatJIDsOfListName :many
SELECT chat_list_members.chat_jid FROM chat_list_members
JOIN chat_lists ON chat_lists.owner_email = chat_list_members.owner_email AND chat_lists.label_identifier = chat_list_members.label_identifier
WHERE chat_list_members.owner_email = $1 AND chat_lists.name = $2;

-- name: DeleteMessagesOfChat :exec
DELETE FROM messages WHERE owner_email = $1 AND chat_jid = $2;

-- name: DeleteMessagesOfList :exec
DELETE FROM messages WHERE messages.owner_email = sqlc.arg(owner_email) AND messages.chat_jid IN (
    SELECT chat_list_members.chat_jid FROM chat_list_members
    WHERE chat_list_members.owner_email = sqlc.arg(owner_email) AND chat_list_members.label_identifier = sqlc.arg(label_identifier)
);

-- name: DeleteMessagesOutsideChats :exec
DELETE FROM messages WHERE owner_email = sqlc.arg(owner_email) AND NOT (chat_jid = ANY(sqlc.arg(chat_jids)::text[]));

-- name: UpsertChat :exec
INSERT INTO chats (owner_email, jid, name, is_group, last_message_at) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT ON CONSTRAINT chats_pkey DO UPDATE SET
    name = CASE WHEN excluded.name <> '' THEN excluded.name ELSE chats.name END,
    last_message_at = GREATEST(chats.last_message_at, excluded.last_message_at);

-- name: GetChat :one
SELECT * FROM chats WHERE owner_email = $1 AND jid = $2;

-- name: ListChats :many
SELECT * FROM chats
WHERE owner_email = sqlc.arg(owner_email)
    AND name ILIKE sqlc.arg(name_pattern)
    AND NOT (jid = ANY(sqlc.arg(hidden_jids)::text[]))
    AND (sqlc.narg(only_jids)::text[] IS NULL OR jid = ANY(sqlc.narg(only_jids)::text[]))
ORDER BY last_message_at DESC NULLS LAST
LIMIT sqlc.arg(row_limit);


-- name: InsertMessage :exec
INSERT INTO messages (owner_email, chat_jid, whatsapp_identifier, sender_jid, sender_name, text, media_type, sent_at, from_me)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT DO NOTHING;

-- name: DeleteMessage :exec
DELETE FROM messages WHERE owner_email = $1 AND chat_jid = $2 AND whatsapp_identifier = $3;

-- name: RecentMessages :many
SELECT * FROM messages
WHERE owner_email = sqlc.arg(owner_email) AND chat_jid = sqlc.arg(chat_jid)
ORDER BY sent_at DESC
LIMIT sqlc.arg(row_limit);

-- name: SearchMessages :many
SELECT * FROM messages
WHERE owner_email = sqlc.arg(owner_email)
    AND text ILIKE sqlc.arg(text_pattern)
    AND NOT (chat_jid = ANY(sqlc.arg(hidden_jids)::text[]))
    AND (sqlc.narg(only_jids)::text[] IS NULL OR chat_jid = ANY(sqlc.narg(only_jids)::text[]))
    AND (sqlc.narg(chat_jid)::text IS NULL OR chat_jid = sqlc.narg(chat_jid))
ORDER BY sent_at DESC
LIMIT sqlc.arg(row_limit);

-- name: InsertOutgoingMessage :one
INSERT INTO outgoing_messages (owner_email, chat_jid, text) VALUES ($1, $2, $3) RETURNING *;

-- name: GetOutgoingMessage :one
SELECT * FROM outgoing_messages WHERE identifier = $1;

-- name: SetSent :exec
UPDATE outgoing_messages SET state = 'sent', whatsapp_identifier = $2 WHERE identifier = $1;
