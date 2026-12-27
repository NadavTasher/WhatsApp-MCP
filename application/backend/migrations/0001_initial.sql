-- The tables of WhatsApp MCP. Each row belongs to the owner of a WhatsApp account, by the email of their sign-in.
-- whatsmeow keeps its session in its own tables (whatsmeow_*), which it makes itself.

-- +goose Up

-- The key that signs the OAuth tokens. The first start of the server makes it, and the primary key allows only one row.
CREATE TABLE signing_keys (
    single_row boolean PRIMARY KEY DEFAULT true CHECK (single_row),
    signing_key bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- The linked device of each owner: the pairing QR code, or the phone that it is linked to. device_jid has the device number, the key of the session in whatsmeow.
-- jid is unique, because two owners of one account would remove the session of each other. account_taken is true after a scan of an account that another owner has.
CREATE TABLE devices (
    owner_email text PRIMARY KEY,
    qr_code text,
    jid text UNIQUE,
    device_jid text,
    connected boolean NOT NULL DEFAULT false,
    write_allowed boolean NOT NULL DEFAULT false,
    account_taken boolean NOT NULL DEFAULT false,
    -- The time of the last event from WhatsApp
    synced_at timestamptz,
    -- The task queue of the worker that has the open client, NULL with no such worker
    worker_queue text,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- The WhatsApp lists of each owner (Favorites and custom lists), which WhatsApp syncs as labels. A full sync removes the lists with an old synced_at.
CREATE TABLE chat_lists (
    owner_email text NOT NULL,
    label_identifier text NOT NULL,
    name text NOT NULL,
    synced_at timestamptz NOT NULL DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (owner_email, label_identifier)
);

-- The chats in each list. WhatsApp can sync a member before its list, so the label has no foreign key.
CREATE TABLE chat_list_members (
    owner_email text NOT NULL,
    label_identifier text NOT NULL,
    chat_jid text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (owner_email, label_identifier, chat_jid)
);

-- The chats of each owner, private and group
CREATE TABLE chats (
    owner_email text NOT NULL,
    jid text NOT NULL,
    name text NOT NULL DEFAULT '',
    is_group boolean NOT NULL DEFAULT false,
    last_message_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (owner_email, jid)
);

-- The messages of the chats that are not in the Read-deny list of their owner
CREATE TABLE messages (
    identifier bigserial PRIMARY KEY,
    owner_email text NOT NULL,
    chat_jid text NOT NULL,
    whatsapp_identifier text NOT NULL,
    sender_jid text NOT NULL,
    sender_name text NOT NULL,
    text text NOT NULL,
    media_type text NOT NULL,
    sent_at timestamptz NOT NULL,
    from_me boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (owner_email, chat_jid, whatsapp_identifier)
);

-- The messages of a chat by time, for get_recent_messages
CREATE INDEX messages_chat_sent_at ON messages (owner_email, chat_jid, sent_at);

-- The messages that the MCP asked to send, with the state of their send
CREATE TABLE outgoing_messages (
    identifier bigserial PRIMARY KEY,
    owner_email text NOT NULL,
    chat_jid text NOT NULL,
    text text NOT NULL,
    state text NOT NULL DEFAULT 'waiting',
    whatsapp_identifier text,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down

DROP TABLE outgoing_messages;
DROP TABLE messages;
DROP TABLE chats;
DROP TABLE chat_list_members;
DROP TABLE chat_lists;
DROP TABLE devices;
DROP TABLE signing_keys;
