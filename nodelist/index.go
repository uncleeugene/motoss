package nodelist

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/glebarez/go-sqlite" // the "sqlite" driver

	"github.com/uncleeugene/motoss/ftn"
)

// The index file (docs/nodelist-spec.md).
const (
	ApplicationID = 0x46544E4C // "FTNL"
	FormatMajor   = 1
	FormatMinor   = 0
)

const schema = `
CREATE TABLE IF NOT EXISTS meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS lists (
    name       TEXT PRIMARY KEY,
    file       TEXT NOT NULL,
    header     TEXT NOT NULL,
    year       INTEGER NOT NULL,
    day        INTEGER NOT NULL,
    entries    INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS nodes (
    zone     INTEGER NOT NULL,
    net      INTEGER NOT NULL,
    node     INTEGER NOT NULL,
    point    INTEGER NOT NULL,
    address  TEXT    NOT NULL,
    kind     TEXT    NOT NULL,
    status   TEXT    NOT NULL,
    hub      TEXT    NOT NULL,
    region   INTEGER NOT NULL,
    name     TEXT    NOT NULL,
    location TEXT    NOT NULL,
    sysop    TEXT    NOT NULL,
    phone    TEXT    NOT NULL,
    speed    INTEGER NOT NULL,
    flags    TEXT    NOT NULL,
    list     TEXT    NOT NULL,
    PRIMARY KEY (zone, net, node, point)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS nodes_sysop ON nodes (sysop COLLATE NOCASE);
`

// Index is the nodelist index: the entries of the current nodelists in
// SQLite, for routing and for editors looking up addresses.
type Index struct {
	db *sql.DB
}

// ListInfo is a nodelist the index was built from.
type ListInfo struct {
	Name, File string
	Header     Header
	Entries    int
	UpdatedAt  time.Time
}

// List is a nodelist to index.
type List struct {
	ListInfo
	Data    []byte
	Options ParseOptions
}

// OpenIndex opens the index at path, creating it if needed.
func OpenIndex(path string) (*Index, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Set("_txlock", "immediate")
	u := url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: q.Encode()}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	x := &Index{db: db}
	if err := x.init(); err != nil {
		db.Close()
		return nil, fmt.Errorf("nodelist: %s: %w", path, err)
	}
	return x, nil
}

func (x *Index) init() error {
	var appID, version int
	if err := x.db.QueryRow("PRAGMA application_id").Scan(&appID); err != nil {
		return err
	}
	if err := x.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	switch {
	case appID == ApplicationID && version == FormatMajor:
		return nil
	case appID == ApplicationID:
		return fmt.Errorf("index format %d is not known", version)
	case appID != 0:
		return errors.New("not a nodelist index")
	}
	var tables int
	if err := x.db.QueryRow("SELECT count(*) FROM sqlite_master").Scan(&tables); err != nil {
		return err
	}
	if tables > 0 {
		return errors.New("not a nodelist index")
	}
	tx, err := x.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, s := range []string{schema,
		fmt.Sprintf("PRAGMA application_id = %d", ApplicationID),
		fmt.Sprintf("PRAGMA user_version = %d", FormatMajor)} {
		if _, err := tx.Exec(s); err != nil {
			return err
		}
	}
	if _, err := tx.Exec("INSERT INTO meta (key, value) VALUES ('format', ?)", fmt.Sprintf("%d.%d", FormatMajor, FormatMinor)); err != nil {
		return err
	}
	return tx.Commit()
}

// Close closes the index.
func (x *Index) Close() error { return x.db.Close() }

// Lists returns the nodelists the index holds.
func (x *Index) Lists() ([]ListInfo, error) {
	rows, err := x.db.Query("SELECT name, file, header, year, day, entries, updated_at FROM lists ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ListInfo
	for rows.Next() {
		var l ListInfo
		var at int64
		if err := rows.Scan(&l.Name, &l.File, &l.Header.Line, &l.Header.Year, &l.Header.Day, &l.Entries, &at); err != nil {
			return nil, err
		}
		l.UpdatedAt = time.Unix(at, 0)
		out = append(out, l)
	}
	return out, rows.Err()
}

// Replace rebuilds the index from lists, in one transaction. Where two
// lists have the same address, the later one wins. It returns the number
// of lines of each list that could not be read.
func (x *Index) Replace(lists []List, now time.Time) (bad map[string]int, err error) {
	tx, err := x.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, s := range []string{"DELETE FROM nodes", "DELETE FROM lists"} {
		if _, err := tx.Exec(s); err != nil {
			return nil, err
		}
	}
	ins, err := tx.Prepare(`INSERT OR REPLACE INTO nodes (zone, net, node, point, address, kind, status, hub, region,
		name, location, sysop, phone, speed, flags, list) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return nil, err
	}
	defer ins.Close()
	bad = map[string]int{}
	for _, l := range lists {
		entries, n := Parse(l.Data, l.Options)
		bad[l.Name] = n
		for _, e := range entries {
			hub := ""
			if e.Hub.Zone != 0 {
				hub = e.Hub.String()
			}
			a := e.Addr
			if _, err := ins.Exec(a.Zone, a.Net, a.Node, a.Point, a.String(), e.Kind, e.Status, hub, e.Region,
				e.Name, e.Location, e.Sysop, e.Phone, e.Speed, e.Flags, l.Name); err != nil {
				return nil, err
			}
		}
		if _, err := tx.Exec("INSERT INTO lists (name, file, header, year, day, entries, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
			l.Name, l.File, l.Header.Line, l.Header.Year, l.Header.Day, len(entries), now.Unix()); err != nil {
			return nil, err
		}
	}
	return bad, tx.Commit()
}

const entryColumns = "zone, net, node, point, kind, status, hub, region, name, location, sysop, phone, speed, flags, list"

func scanEntry(sc interface{ Scan(...any) error }) (Entry, error) {
	var e Entry
	var hub string
	err := sc.Scan(&e.Addr.Zone, &e.Addr.Net, &e.Addr.Node, &e.Addr.Point, &e.Kind, &e.Status, &hub, &e.Region,
		&e.Name, &e.Location, &e.Sysop, &e.Phone, &e.Speed, &e.Flags, &e.List)
	if err == nil && hub != "" {
		e.Hub, err = ftn.ParseAddr(hub)
	}
	return e, err
}

// Lookup returns the entry of an address, or nil if no list has it.
func (x *Index) Lookup(a ftn.Addr) (*Entry, error) {
	row := x.db.QueryRow("SELECT "+entryColumns+" FROM nodes WHERE zone = ? AND net = ? AND node = ? AND point = ?",
		a.Zone, a.Net, a.Node, a.Point)
	e, err := scanEntry(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// FindSysop returns the entries whose sysop name contains name (any
// case), at most limit of them.
func (x *Index) FindSysop(name string, limit int) ([]Entry, error) {
	pattern := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(name) + "%"
	rows, err := x.db.Query("SELECT "+entryColumns+" FROM nodes WHERE sysop LIKE ? ESCAPE '\\' ORDER BY zone, net, node, point LIMIT ?",
		pattern, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Entry
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// RouteHub returns the hub mail for a goes through (for a point, its
// boss's hub), or false if the nodelist does not say.
func (x *Index) RouteHub(a ftn.Addr) (ftn.Addr, bool, error) {
	node := a
	if a.Point != 0 {
		e, err := x.Lookup(a)
		if err != nil {
			return ftn.Addr{}, false, err
		}
		if e != nil && e.Hub.Zone != 0 {
			return e.Hub, true, nil
		}
		node.Point = 0
	}
	e, err := x.Lookup(node)
	if err != nil || e == nil {
		return ftn.Addr{}, false, err
	}
	switch e.Kind {
	case "node":
		return e.Hub, e.Hub.Zone != 0, nil
	default: // a hub, host, region or zone handles its own mail
		return e.Addr, true, nil
	}
}
