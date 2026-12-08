# FTN message base in SQLite — specification

**Format version 1.1 — draft**

This document defines how FidoNet-technology (FTN) messages are stored in a
SQLite database, so that a tosser and one or more message editors can share
one message base. It plays the role the JAM and Squish specifications play
for those formats.

The words MUST, MUST NOT, SHOULD and MAY are used as in RFC 2119.

## 1. Scope

The message base holds:

- the message areas (netmail, echomail, local, bad and dupe areas),
- the messages in them,
- each reader's last-read position per area,
- the state that hands messages written in an editor over to the tosser.

It does **not** hold the tosser's own state: links, subscriptions, routing,
duplicate history, packet and bundle queues. A tosser keeps those in its own
storage (Section 9). An editor never needs them, and keeping them out means
the shared format stays small and stable.

One database file holds all areas of one system.

## 2. Principles

1. **Bytes are kept as they arrived.** Message text and header fields are
   stored exactly as they appeared in the packet: in the message's own
   character set, with its own line endings and every kludge line. Only the
   `AREA:` line of echomail is removed, because the area is a column
   (Section 5.3). A message exported again is byte-identical to the one
   received, apart from the SEEN-BY and PATH lines the tosser updates in the
   exported copy.
2. **Decoding is the reader's job.** The base records which character set a
   message uses (Section 6); turning bytes into text for display is done by
   the program that displays it.
3. **Positions are not identities.** A message is identified by its `id`,
   which never changes and is never reused. Message numbers shown in an
   editor (1, 2, 3 … within an area) are positions computed from `id` order.
4. **The tosser and editors may run at the same time.** The database runs in
   WAL mode, so readers never block the writer and the writer never blocks
   readers (Section 8).

Real-world reasons for principle 1, taken from echomail as tossed today:

- Some tossers end lines with CR LF instead of CR. The LF must survive.
- In CP866 text, byte `0x8D` is the Cyrillic letter "Н". Programs that
  remove it as a "soft carriage return" corrupt Russian text, so the base
  MUST NOT alter it.
- 8-bit text often arrives without a `CHRS` kludge; the area's default
  character set (Section 6) covers that case.
- Because of such programs, Russian editors traditionally replace the
  Cyrillic "Н" (`0x8D`) and "р" (`0xE0`) with the Latin look-alikes "H" and
  "p" when writing. Echomail today still carries both forms. The base stores
  whichever the author's editor wrote; it does not substitute in either
  direction.

## 3. Database file

| Setting | Value |
|---|---|
| SQLite version | 3.35 or later |
| `PRAGMA application_id` | `0x46544E42` (ASCII `FTNB`) |
| `PRAGMA user_version` | `1` (the major format version, see Section 10) |
| `PRAGMA journal_mode` | `WAL` (set by the program that creates the file; it persists) |
| `PRAGMA auto_vacuum` | `INCREMENTAL` (set before the first table is created; Section 8.4) |
| Encoding | UTF-8 (SQLite's default; it only affects `TEXT` columns) |
| Suggested file name | `msgbase.sqlite` |

Every connection that writes MUST set `PRAGMA foreign_keys = ON`. SQLite
turns foreign keys off by default, and without them deleting a message
leaves dangling `reply_to_id` values and deleting an area leaves orphaned
messages. Every connection SHOULD also set `PRAGMA busy_timeout = 5000`.
Readers MUST tolerate a `reply_to_id` that points to no message, in case a
program broke this rule.

A program opening the file MUST check `application_id`, and MUST NOT write
to a file whose major format version it does not know (Section 10).

## 4. Types and conventions

- **Times** are `INTEGER` Unix seconds in UTC.
- **FTN addresses** are `TEXT` in the form `zone:net/node` or
  `zone:net/node.point`, with the point omitted when it is 0
  (`2:5083/85`, `2:5083/85.1`). A 5D domain, if known, is not part of this
  form.
- **Raw byte fields** are `BLOB`s holding the bytes exactly as received.
  Names and subjects are stored without the terminating NUL.
- **Identifiers from kludges** (`msgid`, `reply`) are `TEXT`. FTS-0009 makes
  them printable ASCII; a writer that finds other bytes stores them decoded
  as Latin-1 so that the value stays reversible.
- Boolean values are `INTEGER` 0 or 1.

## 5. Schema

### 5.1 `meta`

```sql
CREATE TABLE meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
) WITHOUT ROWID;
```

Required keys:

| Key | Example | Meaning |
|---|---|---|
| `format` | `1.1` | Full format version, `major.minor` (Section 10). |
| `created_by` | `motoss 0.1.0` | Program that created the file. |
| `system_address` | `2:5083/85` | Main address of the system the base belongs to. |

Programs MAY add other keys prefixed with their name (`gossiped.…`).

### 5.2 `areas`

```sql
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
```

- `tag` is the echotag for echomail areas (`RU.HOME`) and a free name for
  the others (`NETMAIL`, `BAD`, `DUPE`). Lookup is case-insensitive; the
  case stored is the one to display.
- `kind` matches the area types of other bases: `netmail` holds netmail to
  and from this system, `echo` is echomail, `local` is never exported,
  `bad` holds messages the tosser could not place, `dupe` holds duplicates.
  A system MAY have several areas of any kind (for example a second netmail
  area for a point).
- `default_charset` is used for messages without a `CHRS` kludge
  (Section 6). `NULL` leaves the choice to the reader's configuration.
- `aka` is the address this system uses in the area (for origin lines and
  `MSGID`s of new messages). `NULL` means `meta.system_address`.
- `grp` is a free-form group name (`FIDO`), used by editors to group areas.
- `read_only = 1` asks editors not to offer writing in the area. It is
  advisory.

Areas are created and changed by the tosser (from its configuration or by
areafix). Editors MUST NOT create, rename or delete areas.

### 5.3 `messages`

```sql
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
CREATE INDEX messages_reply_to ON messages(reply_to_id) WHERE reply_to_id IS NOT NULL;
CREATE INDEX messages_copy_of  ON messages(copy_of_id)  WHERE copy_of_id  IS NOT NULL;
```

**Indexes on `reply_to_id` and `copy_of_id`** (format 1.1). Both point at
other messages with `ON DELETE SET NULL`, so deleting a message makes
SQLite look for messages pointing at it. Without these indexes that is a
scan of the whole table for every message deleted: on a base of 300,000
messages, half a second each. They also serve "replies to this message".

**Identity and order.** `id` is assigned by SQLite in arrival order.
`AUTOINCREMENT` is required: without it SQLite reuses the highest `id`
after the newest message is deleted, and a new message would inherit the
deleted one's read flags and last-read position. A message's position in its area
is its rank by `id` within that area (Section 7). Writers MUST NOT change
`id` or `area_id` of an existing message; moving a message to another area
is a delete and an insert.

**Header fields.**

- `from_name`, `to_name`, `subject`: raw bytes from the packed message,
  without the terminating NUL. For messages written locally, the bytes in
  the message's character set.
- `orig_addr`, `dest_addr`: the full addresses, worked out by the writer:
  for netmail from the packed header plus `INTL`, `FMPT` and `TOPT`; for
  echomail `orig_addr` from the origin line (or `MSGID`), and `dest_addr`
  `NULL`.
- `date_raw`: the 20-byte FTS-0001 date string as received
  (`27 Nov 26  14:02:11`), kept for byte-exact export. `NULL` for messages
  written locally; the tosser generates the string on export.
- `written_at`: when the message was written, in UTC. FTS-0001 dates carry
  no time zone: when a `TZUTC` kludge is present the writer uses it and
  stores its offset in `tz_offset` (minutes east of UTC); otherwise it
  treats the date as UTC and leaves `tz_offset` `NULL`. `NULL` if the date
  cannot be parsed.
- `arrived_at`: when the message entered this base.
- `attr`: the FTS-0001 16-bit attribute word, stored as received (bit
  0x0001 private, 0x0002 crash, 0x0004 received, 0x0008 sent, 0x0010 file
  attached, 0x0040 orphan, 0x0080 kill/sent, 0x0100 local, 0x0200 hold,
  0x0800 file request, 0x1000 return receipt request, 0x2000 is return
  receipt, 0x4000 audit request, 0x8000 file update request). Editors set
  bit 0x0004 when the addressee reads a netmail message.
- `cost`: the cost field of the packed message.

**Text.**

- `text`: the message text exactly as in the packet, without the
  terminating NUL and, for echomail, without the leading `AREA:` line. It
  contains every kludge line (`\x01…`), the body, the tearline and origin
  line, and the `SEEN-BY` and `\x01PATH` lines as received. Lines end with
  CR (`\x0D`); an LF following a CR, and any other byte, is part of the
  text and MUST be preserved.
- `charset`: the character set named by the message's `CHRS` (or `CHARSET`)
  kludge, as its identifier only (`CP866` from `CHRS: CP866 2`), upper case.
  `NULL` when the message has no such kludge.

**Threads.**

- `msgid` and `reply`: the values of the `MSGID` and `REPLY` kludges, with
  surrounding spaces removed (`2:5083/444 6a1f00c2`).
- `reply_to_id`: the message in the same area whose `msgid` equals this
  message's `reply`, if it is in the base. Writers fill it in when they
  insert a message, and also set it on earlier replies that were waiting
  for this message (a reply can arrive before its original). Readers MAY
  instead match `reply` to `msgid` themselves.

**Hand-over to the tosser.**

- `state` is `received` for messages that came from the network,
  `local` for messages written on this system and not yet exported, and
  `exported` once the tosser has exported them.
- `exported_at`: when the tosser exported the message.

**Diagnostics.**

- `from_link`: the address of the link whose packet carried the message;
  `NULL` for local messages.
- `orig_area`: for messages in a `bad` or `dupe` area, the echotag they
  were addressed to.
- `reason`: for messages in a `bad` or `dupe` area, why they are there, in
  plain words (`unknown area RU.FOO`, `duplicate of message 4711`).

**Copies.**

- `copy_of_id`: for a carbon copy, the message it copies. A carbon copy
  (hpt's `carboncopy`: messages to the sysop copied into an area of their
  own) is a full row of its own in the copy area, with the same bytes as
  the original, `state = 'received'`, and `copy_of_id` set. The tosser
  never exports copies. Deleting the original keeps the copy.

Writers MAY keep other per-message data in their own tables keyed by
`messages.id` (Section 9); they MUST NOT add columns to `messages`.

### 5.4 `lastread`

```sql
CREATE TABLE lastread (
    reader   TEXT    NOT NULL,
    area_id  INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
    last_id  INTEGER NOT NULL DEFAULT 0,
    high_id  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (reader, area_id)
) WITHOUT ROWID;
```

- `reader` names who is reading: the sysop's name, or a user name on a
  multi-user system. Editors SHOULD default to the sysop name and let it be
  configured.
- `last_id`: the `id` of the message last read (the one the editor opens
  the area at). 0 means none.
- `high_id`: the highest `id` read so far. 0 means none.

Positions MUST NOT be stored: deleting a message would shift them.

### 5.5 `message_flags`

```sql
CREATE TABLE message_flags (
    reader      TEXT    NOT NULL,
    message_id  INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    flags       INTEGER NOT NULL DEFAULT 0,
    read_at     INTEGER,
    PRIMARY KEY (reader, message_id)
) WITHOUT ROWID;

CREATE INDEX message_flags_message ON message_flags(message_id);
```

Per-reader state of single messages. `flags` is a bit set:

| Bit | Name | Meaning |
|---|---|---|
| 0x01 | read | The reader has read the message. |
| 0x02 | marked | The reader marked the message (for a reply later, a search result, …). |

Other bits are reserved for later minor versions; programs MUST preserve
bits they do not know when they update a row.

- A message is **unread** for a reader when it has no row, or its row lacks
  the read bit. Editors set the read bit (and `read_at`) when a message is
  shown.
- `lastread.high_id` stays useful for "new since last time"; a message
  with `id > high_id` is new, whether or not it is read.
- Marking a whole area as read sets the read bit for every message in it
  (`INSERT … SELECT` with an upsert), and moves `lastread`.
- For netmail, the read bit says *this reader* has read the message; the
  FTS-0001 received bit (`attr` 0x0004) says the *addressee* has, and is
  what other systems see.

### 5.6 Full-text search (optional)

A writer MAY maintain a full-text index:

```sql
CREATE VIRTUAL TABLE messages_fts USING fts5(
    subject, from_name, to_name, body,
    content = '', tokenize = 'unicode61 remove_diacritics 2'
);
```

Its `rowid` is `messages.id`, and its columns hold the decoded UTF-8 text
(the body without kludge, SEEN-BY and PATH lines). In words that contain
Cyrillic letters, the indexed text SHOULD have the Latin look-alikes "H"
and "p" replaced by "Н" and "р" (Section 2), so that a search finds the word
however it was typed. This applies to the index only, never to `messages`. Whether it exists is
recorded in `meta` as `fts = 1`. Readers MUST check for it before use and
MUST NOT write to it; the tosser keeps it current, including for messages
saved by editors (it indexes them when it exports them, and sweeps for
missing rows at start-up).

The table is contentless: taking a row out of it needs the exact text that
was indexed, so only its writer can. A message deleted by another program
may therefore leave its row behind. Readers SHOULD join the results with
`messages` (on `rowid = messages.id`), which drops such rows and gives the
area and the rest of the message.

## 6. Character sets

The character set of a message is, in order of precedence:

1. `messages.charset`,
2. `areas.default_charset`,
3. the reader's configured default.

Names follow the FTS-5003 `CHRS` identifiers (`CP866`, `CP437`, `CP1251`,
`KOI8-R`, `LATIN-1`, `UTF-8`, …). Readers decode `from_name`, `to_name`,
`subject` and `text` with it.

Readers SHOULD treat an LF directly after a CR as part of the line break,
not as a separate empty line.

Byte `0x8D` MUST be left to the character set. FTS-0001 calls it a soft
carriage return, but in CP866 it is the letter "Н", and a reader MUST NOT
drop it for messages in a Cyrillic character set.

## 7. Reading

Messages of an area in order, with their positions:

```sql
SELECT id, from_name, to_name, subject, written_at,
       row_number() OVER (ORDER BY id) AS position
FROM messages
WHERE area_id = :area
ORDER BY id;
```

Count and unread count:

```sql
SELECT count(*) AS total,
       count(*) FILTER (WHERE coalesce(f.flags, 0) & 1 = 0) AS unread
FROM messages m
LEFT JOIN message_flags f ON f.message_id = m.id AND f.reader = :reader
WHERE m.area_id = :area;
```

The message at a position (1-based):

```sql
SELECT * FROM messages
WHERE area_id = :area
ORDER BY id
LIMIT 1 OFFSET :position - 1;
```

Position of the last-read message (to open an area where the reader left
off):

```sql
SELECT count(*) FROM messages
WHERE area_id = :area
  AND id <= (SELECT last_id FROM lastread WHERE reader = :reader AND area_id = :area);
```

Marking a message as read (keeping other bits):

```sql
INSERT INTO message_flags (reader, message_id, flags, read_at)
VALUES (:reader, :id, 1, :now)
ON CONFLICT (reader, message_id) DO UPDATE
SET flags = flags | 1,
    read_at = coalesce(read_at, excluded.read_at);
```

Updating the last-read pointer:

```sql
INSERT INTO lastread (reader, area_id, last_id, high_id)
VALUES (:reader, :area, :id, :id)
ON CONFLICT (reader, area_id) DO UPDATE
SET last_id = excluded.last_id,
    high_id = max(high_id, excluded.high_id);
```

## 8. Writing and concurrency

### 8.1 Transactions

Every write MUST be a short transaction started with `BEGIN IMMEDIATE`.
A tosser SHOULD commit at least once per packet, so that an editor never
waits long and a crash loses at most one packet's work (which the tosser
then processes again from its inbound).

### 8.2 Saving a message in an editor

An editor saves a new message with one `INSERT`:

- `area_id`: the area it was written in.
- `from_name`, `to_name`, `subject`: encoded in the character set the
  message will be sent in.
- `orig_addr`: the area's `aka` (or the system address); `dest_addr` for
  netmail.
- `written_at`, `tz_offset`, `arrived_at`: now; `date_raw` `NULL`.
- `attr`: for netmail the attributes chosen by the user, with 0x0100
  (local) set; for echomail 0x0100.
- `text`: the full text the way it should go out, lines ending in CR:
  kludges first (at least `MSGID`; also `REPLY` for replies, `CHRS`
  unless the text is plain ASCII, `TZUTC` and `PID` as the editor
  chooses; for netmail `INTL`, `FMPT` and `TOPT` as needed), then the
  body, tearline and origin line. Without `SEEN-BY` or `PATH`: the tosser
  adds those.
- `charset`, `msgid`, `reply`, `reply_to_id`: as for any message.
- `state`: `local`.

That is the whole hand-over. There is no separate log file: the tosser
finds unsent messages with

```sql
SELECT * FROM messages WHERE state = 'local' ORDER BY id;
```

A program that wants the tosser to run at once MAY also start it or signal
it; how is outside this specification.

### 8.3 Exporting

When the tosser has packed a `local` message for its links, it sets
`state = 'exported'` and `exported_at` in the same transaction that
records the outgoing packet in its own state. Netmail written to one of
the system's own addresses is not packed or routed: it has arrived, and
the tosser only marks it `exported`. It MUST NOT change the
message's `text`: the SEEN-BY and PATH lines it adds go only into the
exported copy.

### 8.4 Changing and deleting

- Editors MAY change a message while its `state` is `local` (editing a
  message before it is sent). Once `exported` or `received`, editors MAY
  change only `attr` (for example the received bit).
- Deleting a message is a `DELETE` of its row; its flags go with it, and
  replies and copies pointing at it get `NULL` (cheap with the indexes of
  format 1.1).
  Duplicate detection MUST NOT rely on the `messages` table, so deleting
  messages never lets duplicates back in (Section 9).
- Removing old messages (purging) is done by the tosser or a maintenance
  tool, by age or count per area, and SHOULD be followed by
  `PRAGMA incremental_vacuum` to return the freed space to the file
  system.

## 9. Private data of programs

Programs keep their own data outside the tables of this specification:

- in tables named `x_<program>_<name>` (`x_motoss_dupes`), or
- preferably in a separate database file.

Other programs MUST ignore such tables. A tosser's duplicate history,
links, subscriptions and queues belong there, not in `messages`.

## 10. Versions

`meta.format` holds `major.minor`; `PRAGMA user_version` holds the major
number.

- A **minor** version adds things old readers can ignore: a new optional
  table, a new `meta` key, a new index, a new allowed value in a column a
  reader only displays. Programs MAY read and write a file with a higher
  minor version than they know.
- A **major** version changes the meaning or layout of something that
  exists. Programs MUST NOT write to a file with a major version they do
  not know, and SHOULD NOT read it.

The program that upgrades a file to a new version does so in one
transaction and updates both `meta.format` and `user_version`.

Versions so far:

- **1.0**: the first.
- **1.1**: adds the indexes `messages_reply_to` and `messages_copy_of`
  (Section 5). A program that knows 1.1 upgrades a 1.0 file it opens for
  writing: it creates whichever of the two is missing and sets
  `meta.format` to `1.1`.

## 11. Creating a base

```sql
PRAGMA auto_vacuum = INCREMENTAL;  -- must come before the first table
PRAGMA application_id = 0x46544E42;
PRAGMA user_version = 1;
PRAGMA journal_mode = WAL;
PRAGMA foreign_keys = ON;
-- the tables and indexes of Section 5
INSERT INTO meta (key, value) VALUES
    ('format', '1.1'),
    ('created_by', 'motoss 0.1.0'),
    ('system_address', '2:5083/85');
```

## Appendix A. gossiped mapping

How gossiped's `msgapi.AreaPrimitive` interface maps onto this base. The
backend keeps the list of `id`s of its area (from the query in Section 7)
so that positions translate to `id`s without a query each time.

| Method | Implementation |
|---|---|
| `Init()` | Load the `id` list of the area. |
| `GetCount()` | Length of the `id` list (or `count(*)`). |
| `GetLast()` | Position of `lastread.last_id` (Section 7). |
| `SetLast(pos)` | Upsert `lastread` with the `id` at `pos`, and set the read bit of that message (Section 7). |
| `GetMsg(pos)` | Row with the `id` at `pos`; `text` becomes `Message.Body`, names and subject are decoded with the message's character set, `reply_to_id` and the replies (rows whose `reply_to_id` is this `id`) become `ReplyTo` and `Replies` as positions. |
| `GetMessages()` | `id`, names, subject and `written_at` of the area. |
| `SaveMsg(msg)` | `INSERT` as in Section 8.2, then append the new `id` to the list. |
| `DelMsg(pos)` | `DELETE` the row with the `id` at `pos`. |
| `GetName()`, `GetType()` | `areas.tag`, `areas.kind`. |
| `GetChrs()`, `SetChrs()` | `areas.default_charset` for reading; `SetChrs` overrides it in gossiped's own configuration, not in the base. |
| `GetMsgType()` | A new base type, `SQLite`. |

The list of areas comes from the `areas` table, which replaces reading the
tosser's configuration file for this base type.

## Appendix B. Decisions taken in this draft

1. **Messages the tosser cannot place.** If a message parses but cannot be
   put where it belongs (unknown area, link not subscribed, security
   failure), it goes into a `bad` area as a full row, with `orig_area` and
   `reason`. Because it is complete, it can be tossed again later (for
   example after the area is created) by moving it. If a packet cannot be
   parsed at all, nothing from it goes into the base: the tosser sets the
   packet file aside and logs why, as hpt does. *Proposed; to be
   confirmed.*
2. **Carbon copies** are copied rows with `copy_of_id` (Section 5.3).
3. **Purging** is configured and done by the tosser, by age or count per
   area (Section 8.4).
4. **Per-message flags** per reader: read and marked (Section 5.5).
