# FTN nodelist index in SQLite — specification

Version 1.0.

motoss keeps the entries of the current nodelists and pointlists in a
SQLite file, `nodelist.sqlite` in the nodelist directory
(`paths.nodelist_dir`). It uses the index to route netmail; editors and
other programs may read it to look up addresses and sysop names. This
document describes the file so they can.

The index is rebuilt from the lists whenever one of them changes. Only
motoss writes it; other programs MUST only read it.

## 1. File

| Setting | Value |
|---|---|
| `PRAGMA application_id` | `0x46544E4C` (ASCII `FTNL`) |
| `PRAGMA user_version` | `1` (the major format version) |
| `PRAGMA journal_mode` | `WAL` |
| Encoding | UTF-8 |

A reader MUST check `application_id`, and SHOULD NOT read a file whose
major version it does not know. `meta.format` holds the full version,
`major.minor`; a minor version only adds things readers can ignore.

Text is UTF-8. The nodelist's underscores are turned back into spaces in
names, places and sysop names; text that was not UTF-8 is converted from
the list's character set (CP866 by default).

## 2. Tables

### 2.1 `meta`

```sql
CREATE TABLE meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
) WITHOUT ROWID;
```

The key `format` holds the format version (`1.0`).

### 2.2 `lists`

The lists the index was built from, one row each.

```sql
CREATE TABLE lists (
    name       TEXT PRIMARY KEY,  -- the list's name in the configuration: NODELIST
    file       TEXT NOT NULL,     -- the file it was read from: NODELIST.331
    header     TEXT NOT NULL,     -- the list's first line
    year       INTEGER NOT NULL,  -- the year and day number from the first line,
    day        INTEGER NOT NULL,  --   0 when it does not give them
    entries    INTEGER NOT NULL,  -- the number of entries read from it
    updated_at INTEGER NOT NULL   -- when the index was built (Unix seconds)
) WITHOUT ROWID;
```

### 2.3 `nodes`

One row per system. Where two lists hold the same address, the one listed
later in the configuration wins.

```sql
CREATE TABLE nodes (
    zone     INTEGER NOT NULL,
    net      INTEGER NOT NULL,
    node     INTEGER NOT NULL,
    point    INTEGER NOT NULL,    -- 0 for nodes
    address  TEXT    NOT NULL,    -- 2:5020/1042, 2:5020/1042.1
    kind     TEXT    NOT NULL,    -- zone, region, host, hub, node, point
    status   TEXT    NOT NULL,    -- '' or pvt, hold, down (the line's keyword)
    hub      TEXT    NOT NULL,    -- see below; '' if none
    region   INTEGER NOT NULL,    -- the region it is in; 0 if none
    name     TEXT    NOT NULL,    -- the system's name
    location TEXT    NOT NULL,
    sysop    TEXT    NOT NULL,
    phone    TEXT    NOT NULL,    -- as in the list: -Unpublished- and the like
    speed    INTEGER NOT NULL,
    flags    TEXT    NOT NULL,    -- the rest of the line: CM,IBN,INA:f1.example.org
    list     TEXT    NOT NULL,    -- lists.name of the list it is from
    PRIMARY KEY (zone, net, node, point)
) WITHOUT ROWID;
CREATE INDEX nodes_sysop ON nodes (sysop COLLATE NOCASE);
```

Zones, regions and hosts have node 0, and their `net` is the zone, region
or net number. `hub` is where mail for the system goes on its way through
the net: for a node, the hub it is listed under, or its host if it is
under none; for a hub, its host; for a point, its boss's hub when the
boss is in the same list. Zones, regions and hosts have none.

## 3. Reading

Looking up an address:

```sql
SELECT * FROM nodes WHERE zone = 2 AND net = 5020 AND node = 1042 AND point = 0;
```

Looking up a sysop:

```sql
SELECT address, name, sysop FROM nodes WHERE sysop LIKE '%erokhin%' ORDER BY zone, net, node, point;
```
