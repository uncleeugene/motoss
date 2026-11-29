-- Format 1.0 of the FTN message base (docs/msgbase-spec.md, Section 5).
-- Kept identical to the spec; TestSchemaMatchesSpec checks it.

CREATE TABLE meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
) WITHOUT ROWID;

CREATE TABLE areas (
    id              INTEGER PRIMARY KEY,
    tag             TEXT    NOT NULL UNIQUE COLLATE NOCASE,
    kind            TEXT    NOT NULL
                    CHECK (kind IN ('netmail', 'echo', 'local', 'bad', 'dupe')),
    description     TEXT,
    default_charset TEXT,
    aka             TEXT,
    grp             TEXT,
    read_only       INTEGER NOT NULL DEFAULT 0,
    created_at      INTEGER NOT NULL
);

CREATE TABLE messages (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    area_id      INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,

    from_name    BLOB    NOT NULL,
    to_name      BLOB    NOT NULL,
    subject      BLOB    NOT NULL,
    orig_addr    TEXT,
    dest_addr    TEXT,

    date_raw     BLOB,
    written_at   INTEGER,
    tz_offset    INTEGER,
    arrived_at   INTEGER NOT NULL,

    attr         INTEGER NOT NULL DEFAULT 0,
    cost         INTEGER NOT NULL DEFAULT 0,
    text         BLOB    NOT NULL,
    charset      TEXT,

    msgid        TEXT,
    reply        TEXT,
    reply_to_id  INTEGER REFERENCES messages(id) ON DELETE SET NULL,

    state        TEXT    NOT NULL DEFAULT 'received'
                 CHECK (state IN ('received', 'local', 'exported')),
    exported_at  INTEGER,

    from_link    TEXT,
    orig_area    TEXT,
    reason       TEXT,
    copy_of_id   INTEGER REFERENCES messages(id) ON DELETE SET NULL
);

CREATE INDEX messages_area   ON messages(area_id, id);
CREATE INDEX messages_msgid  ON messages(msgid)  WHERE msgid IS NOT NULL;
CREATE INDEX messages_reply  ON messages(reply)  WHERE reply IS NOT NULL;
CREATE INDEX messages_local  ON messages(id)      WHERE state = 'local';
CREATE INDEX messages_to     ON messages(to_name);

CREATE TABLE lastread (
    reader   TEXT    NOT NULL,
    area_id  INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
    last_id  INTEGER NOT NULL DEFAULT 0,
    high_id  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (reader, area_id)
) WITHOUT ROWID;

CREATE TABLE message_flags (
    reader      TEXT    NOT NULL,
    message_id  INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    flags       INTEGER NOT NULL DEFAULT 0,
    read_at     INTEGER,
    PRIMARY KEY (reader, message_id)
) WITHOUT ROWID;

CREATE INDEX message_flags_message ON message_flags(message_id);
