package sqlitebase

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/glebarez/go-sqlite"

	"github.com/uncleeugene/motoss/msgbase"
)

func newBase(t *testing.T) (*Base, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "msg base #1.sqlite") // space and # in the path on purpose
	b, err := Open(path, Options{Create: true, SystemAddress: "2:5083/85", CreatedBy: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b, path
}

func echoArea(t *testing.T, b msgbase.Base, tag string) msgbase.Area {
	t.Helper()
	a := msgbase.Area{Tag: tag, Kind: msgbase.Echo, DefaultCharset: "CP866", Group: "FIDO"}
	if err := b.CreateArea(&a); err != nil {
		t.Fatal(err)
	}
	return a
}

var spaces = regexp.MustCompile(`\s+`)

func schema(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()
	rows, err := db.Query(`SELECT name, sql FROM sqlite_master WHERE sql IS NOT NULL AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var name, s string
		rows.Scan(&name, &s)
		out[name] = spaces.ReplaceAllString(s, " ")
	}
	return out
}

// The schema this package creates must be exactly the one in the spec.
func TestSchemaMatchesSpec(t *testing.T) {
	md, err := os.ReadFile("../../docs/msgbase-spec.md")
	if err != nil {
		t.Fatal(err)
	}
	ref, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "ref.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer ref.Close()
	for _, m := range regexp.MustCompile("(?s)```sql\n(.*?)```").FindAllStringSubmatch(string(md), -1) {
		block := m[1]
		if strings.HasPrefix(block, "CREATE TABLE") || strings.HasPrefix(block, "CREATE INDEX") {
			if _, err := ref.Exec(block); err != nil {
				t.Fatalf("spec SQL: %v\n%s", err, block)
			}
		}
	}
	_, path := newBase(t)
	got, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()
	want, have := schema(t, ref), schema(t, got)
	if len(want) == 0 {
		t.Fatal("no SQL found in the spec")
	}
	for name, s := range want {
		if have[name] != s {
			t.Errorf("%s differs from the spec:\n spec: %s\n base: %s", name, s, have[name])
		}
	}
	for name := range have {
		if _, ok := want[name]; !ok {
			t.Errorf("%s is not in the spec", name)
		}
	}
	for pragma, wantVal := range map[string]string{"application_id": "1179930178", "user_version": "1", "journal_mode": "wal", "auto_vacuum": "2"} {
		var v string
		got.QueryRow("PRAGMA " + pragma).Scan(&v)
		if v != wantVal {
			t.Errorf("PRAGMA %s = %s, want %s", pragma, v, wantVal)
		}
	}
	var format string
	got.QueryRow("SELECT value FROM meta WHERE key = 'format'").Scan(&format)
	if format != "1.1" {
		t.Errorf("meta format %q", format)
	}
}

// A base of format 1.0 is upgraded to 1.1 when opened: the indexes on
// reply_to_id and copy_of_id appear, one made by hand is kept, and the
// messages are untouched.
func TestUpgradeFrom1_0(t *testing.T) {
	b, path := newBase(t)
	a := &msgbase.Area{Tag: "RU.TEST", Kind: msgbase.Echo, CreatedAt: time.Now()}
	if err := b.CreateArea(a); err != nil {
		t.Fatal(err)
	}
	orig := &msgbase.Message{AreaID: a.ID, From: []byte("A"), To: []byte("B"), Subject: []byte("s"), Text: []byte("x")}
	if err := b.Add(orig); err != nil {
		t.Fatal(err)
	}
	reply := &msgbase.Message{AreaID: a.ID, From: []byte("B"), To: []byte("A"), Subject: []byte("Re: s"), Text: []byte("y"), ReplyToID: orig.ID}
	if err := b.Add(reply); err != nil {
		t.Fatal(err)
	}
	b.Close()

	// Back to 1.0, with messages_copy_of made by hand under another
	// definition (to see that it is kept, not rebuilt).
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`DROP INDEX messages_reply_to`, `DROP INDEX messages_copy_of`,
		`CREATE INDEX messages_copy_of ON messages(copy_of_id)`,
		`UPDATE meta SET value = '1.0' WHERE key = 'format'`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	db.Close()

	b2, err := Open(path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b2.Close()
	if f, _ := b2.Meta("format"); f != "1.1" {
		t.Errorf("format after the upgrade: %q", f)
	}
	db, _ = sql.Open("sqlite", path)
	defer db.Close()
	idx := schema(t, db)
	if !strings.Contains(idx["messages_reply_to"], "reply_to_id") {
		t.Errorf("messages_reply_to: %q", idx["messages_reply_to"])
	}
	if strings.Contains(idx["messages_copy_of"], "WHERE") {
		t.Errorf("the hand-made messages_copy_of was rebuilt: %q", idx["messages_copy_of"])
	}
	var plan string
	var id, parent, notused int
	db.QueryRow(`EXPLAIN QUERY PLAN SELECT id FROM messages WHERE reply_to_id = 1`).Scan(&id, &parent, &notused, &plan)
	if !strings.Contains(plan, "messages_reply_to") {
		t.Errorf("looking for replies does not use the index: %s", plan)
	}

	// Deleting the original leaves the reply, pointing at nothing.
	if err := b2.Delete(orig.ID); err != nil {
		t.Fatal(err)
	}
	got, err := b2.Get(reply.ID)
	if err != nil || got.ReplyToID != 0 {
		t.Errorf("the reply after deleting the original: %+v, %v", got, err)
	}
}

func TestOpenChecks(t *testing.T) {
	dir := t.TempDir()
	if _, err := Open(filepath.Join(dir, "missing.sqlite"), Options{}); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file without Create: %v", err)
	}

	other := filepath.Join(dir, "other.sqlite")
	db, _ := sql.Open("sqlite", other)
	db.Exec("CREATE TABLE x (y)")
	db.Close()
	if _, err := Open(other, Options{}); !errors.Is(err, ErrNotMsgBase) {
		t.Errorf("foreign SQLite file: %v", err)
	}

	b, path := newBase(t)
	b.Close()
	db, _ = sql.Open("sqlite", path)
	db.Exec("PRAGMA user_version = 2")
	db.Close()
	if _, err := Open(path, Options{}); !errors.Is(err, ErrUnsupportedVersion) {
		t.Errorf("newer format: %v", err)
	}
	db, _ = sql.Open("sqlite", path)
	db.Exec("PRAGMA user_version = 1")
	db.Close()
	b2, err := Open(path, Options{})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if v, _ := b2.Meta("system_address"); v != "2:5083/85" {
		t.Errorf("meta system_address %q", v)
	}
	b2.Close()
}

func TestAreas(t *testing.T) {
	b, _ := newBase(t)
	a := echoArea(t, b, "RU.Home")
	if got, err := b.Area("ru.home"); err != nil || got.ID != a.ID || got.Tag != "RU.Home" || got.DefaultCharset != "CP866" {
		t.Fatalf("case-insensitive lookup: %+v %v", got, err)
	}
	if err := b.CreateArea(&msgbase.Area{Tag: "RU.HOME", Kind: msgbase.Echo}); err == nil {
		t.Error("duplicate tag accepted")
	}
	if err := b.CreateArea(&msgbase.Area{Tag: "X", Kind: "chat"}); err == nil {
		t.Error("unknown kind accepted (CHECK constraint)")
	}
	a.Description = "Home and family"
	a.DefaultCharset = ""
	if err := b.UpdateArea(&a); err != nil {
		t.Fatal(err)
	}
	got, _ := b.Area("RU.HOME")
	if got.Description != "Home and family" || got.DefaultCharset != "" {
		t.Errorf("after update: %+v", got)
	}
	if _, err := b.Area("NO.SUCH"); !errors.Is(err, msgbase.ErrNotFound) {
		t.Errorf("missing area: %v", err)
	}
}

func msg(area int64, msgid, reply string) *msgbase.Message {
	return &msgbase.Message{AreaID: area, From: []byte("A"), To: []byte("B"), Subject: []byte("S"),
		Text: []byte("\x01MSGID: " + msgid + "\rtext\r"), MsgID: msgid, Reply: reply, ArrivedAt: time.Unix(1700000000, 0)}
}

func TestThreads(t *testing.T) {
	b, _ := newBase(t)
	a := echoArea(t, b, "RU.HOME")
	reply1 := msg(a.ID, "2:1/1 2", "2:1/1 1") // arrives before its original
	b.Add(reply1)
	orig := msg(a.ID, "2:1/1 1", "")
	b.Add(orig)
	reply2 := msg(a.ID, "2:1/1 3", "2:1/1 1")
	b.Add(reply2)
	if reply2.ReplyToID != orig.ID {
		t.Errorf("reply2 linked to %d", reply2.ReplyToID)
	}
	if got, _ := b.Get(reply1.ID); got.ReplyToID != orig.ID {
		t.Errorf("reply that came first linked to %d", got.ReplyToID)
	}
	if r, _ := b.Replies(orig.ID); len(r) != 2 || r[0] != reply1.ID || r[1] != reply2.ID {
		t.Errorf("replies %v", r)
	}
	other := echoArea(t, b, "SU.GENERAL")
	stray := msg(other.ID, "2:1/1 9", "2:1/1 1") // same REPLY, other area: not linked
	b.Add(stray)
	if stray.ReplyToID != 0 {
		t.Error("linked across areas")
	}
	b.Delete(orig.ID)
	if got, _ := b.Get(reply1.ID); got.ReplyToID != 0 {
		t.Error("link not cleared when the original was deleted (foreign keys off?)")
	}
}

func TestReadState(t *testing.T) {
	b, _ := newBase(t)
	a := echoArea(t, b, "RU.HOME")
	var ids []int64
	for i := 0; i < 5; i++ {
		m := msg(a.ID, "", "")
		b.Add(m)
		ids = append(ids, m.ID)
	}
	const me, point = "Eugene Erokhin", "Point 85.1"
	if n, _ := b.Unread(me, a.ID); n != 5 {
		t.Fatalf("unread %d", n)
	}
	b.SetFlags(me, ids[1], msgbase.FlagMarked, 0)
	b.SetFlags(me, ids[0], msgbase.FlagRead, 0)
	b.SetFlags(me, ids[1], msgbase.FlagRead, 0)
	b.SetFlags(me, ids[1], 0x80, 0) // a bit from a later format version
	if f, _ := b.Flags(me, ids[1]); f != msgbase.FlagRead|msgbase.FlagMarked|0x80 {
		t.Errorf("flags %#x: other bits must be kept", f)
	}
	b.SetFlags(me, ids[1], 0, msgbase.FlagMarked)
	if f, _ := b.Flags(me, ids[1]); f != msgbase.FlagRead|0x80 {
		t.Errorf("after clearing marked: %#x", f)
	}
	if n, _ := b.Unread(me, a.ID); n != 3 {
		t.Errorf("unread after reading 2: %d", n)
	}
	if n, _ := b.Unread(point, a.ID); n != 5 {
		t.Errorf("other reader: %d", n)
	}

	b.SetLastRead(me, a.ID, ids[3])
	b.SetLastRead(me, a.ID, ids[1]) // going back keeps the high-water mark
	if lr, _ := b.LastRead(me, a.ID); lr.LastID != ids[1] || lr.HighID != ids[3] {
		t.Errorf("lastread %+v", lr)
	}
	if err := b.MarkAreaRead(point, a.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := b.Unread(point, a.ID); n != 0 {
		t.Errorf("after marking the area read: %d", n)
	}
	if lr, _ := b.LastRead(point, a.ID); lr.LastID != ids[4] {
		t.Errorf("lastread after mark-all %+v", lr)
	}
	b.Delete(ids[1])
	var n int64
	b.db.Model(&flagRow{}).Where("message_id = ?", ids[1]).Count(&n)
	if n != 0 {
		t.Error("flags of a deleted message remain")
	}
}

func TestLocalHandOver(t *testing.T) {
	b, _ := newBase(t)
	a := echoArea(t, b, "85.TALKS")
	m := &msgbase.Message{AreaID: a.ID, From: []byte("Eugene Erokhin"), To: []byte("All"), Subject: []byte("Hi"),
		Text: []byte("\x01MSGID: 2:5083/85 1\rHello\r"), MsgID: "2:5083/85 1", State: msgbase.LocalNew, Attr: 0x0100}
	b.Add(m)
	m.Text = []byte("\x01MSGID: 2:5083/85 1\rHello, edited\r")
	if err := b.UpdateLocal(m); err != nil {
		t.Fatal(err)
	}
	p, _ := b.Pending()
	if len(p) != 1 || string(p[0].Text) != string(m.Text) {
		t.Fatalf("pending %+v", p)
	}
	now := time.Unix(1764000000, 0)
	b.MarkExported([]int64{m.ID}, now)
	if p, _ := b.Pending(); len(p) != 0 {
		t.Error("still pending after export")
	}
	if err := b.UpdateLocal(m); !errors.Is(err, msgbase.ErrNotLocal) {
		t.Errorf("editing an exported message: %v", err)
	}
	got, _ := b.Get(m.ID)
	if got.State != msgbase.Exported || !got.ExportedAt.Equal(now) {
		t.Errorf("state %s at %v", got.State, got.ExportedAt)
	}
	if err := b.SetAttr(m.ID, 0x0104); err != nil {
		t.Errorf("attr change after export: %v", err)
	}
	if err := b.UpdateLocal(&msgbase.Message{ID: 999999}); !errors.Is(err, msgbase.ErrNotFound) {
		t.Errorf("missing message: %v", err)
	}
}

func TestUpdateIsAtomic(t *testing.T) {
	b, _ := newBase(t)
	a := echoArea(t, b, "RU.HOME")
	boom := errors.New("boom")
	err := b.Update(func(tx msgbase.Base) error {
		tx.Add(msg(a.ID, "x 1", ""))
		tx.Add(msg(a.ID, "x 2", ""))
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if n, _ := b.Count(a.ID); n != 0 {
		t.Errorf("%d messages kept from a failed transaction", n)
	}
}

func TestPurge(t *testing.T) {
	b, _ := newBase(t)
	a := echoArea(t, b, "RU.HOME")
	base := time.Unix(1700000000, 0)
	for i := 0; i < 10; i++ {
		m := msg(a.ID, "", "")
		m.ArrivedAt = base.Add(time.Duration(i) * 24 * time.Hour)
		b.Add(m)
	}
	ids, _ := b.IDs(a.ID)
	// Older than day 6, but keep the newest 7: removes days 0..2.
	n, err := b.Purge(a.ID, msgbase.PurgeRule{Before: base.Add(6 * 24 * time.Hour), Keep: 7})
	if err != nil || n != 3 {
		t.Fatalf("purge by age: %d %v", n, err)
	}
	n, _ = b.Purge(a.ID, msgbase.PurgeRule{MaxCount: 4})
	left, _ := b.IDs(a.ID)
	if n != 3 || len(left) != 4 || left[0] != ids[6] {
		t.Fatalf("purge by count: removed %d, left %v", n, left)
	}
	// AUTOINCREMENT: ids are never reused, even after deleting the newest.
	b.Delete(left[3])
	m := msg(a.ID, "", "")
	b.Add(m)
	if m.ID <= left[3] {
		t.Errorf("id %d reused (deleted %d)", m.ID, left[3])
	}
}

func TestDeleteAreaCascades(t *testing.T) {
	b, _ := newBase(t)
	a := echoArea(t, b, "RU.HOME")
	m := msg(a.ID, "", "")
	b.Add(m)
	b.SetFlags("me", m.ID, msgbase.FlagRead, 0)
	b.SetLastRead("me", a.ID, m.ID)
	if err := b.DeleteArea(a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Get(m.ID); !errors.Is(err, msgbase.ErrNotFound) {
		t.Error("message survived its area")
	}
	var n int64
	b.db.Model(&flagRow{}).Count(&n)
	var l int64
	b.db.Model(&lastreadRow{}).Count(&l)
	if n != 0 || l != 0 {
		t.Errorf("%d flags, %d lastread rows left", n, l)
	}
}

// The tosser and an editor are separate programs with their own
// connections. Both read and then write in transactions at the same time;
// with BEGIN IMMEDIATE they wait for each other instead of failing.
func TestTwoProgramsWriteAtOnce(t *testing.T) {
	tosser, path := newBase(t)
	a := echoArea(t, tosser, "RU.HOME")
	editor, err := Open(path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer editor.Close()
	var wg sync.WaitGroup
	errs := make(chan error, 40)
	for _, prog := range []msgbase.Base{tosser, editor} {
		for i := 0; i < 20; i++ {
			wg.Add(1)
			go func(p msgbase.Base) {
				defer wg.Done()
				errs <- p.Update(func(tx msgbase.Base) error {
					if _, err := tx.Count(a.ID); err != nil { // read first...
						return err
					}
					time.Sleep(2 * time.Millisecond)
					return tx.Add(msg(a.ID, "", "")) // ...then write
				})
			}(prog)
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent write failed: %v", err)
		}
	}
	if n, _ := tosser.Count(a.ID); n != 40 {
		t.Errorf("%d messages, want 40", n)
	}
}

func TestForRescan(t *testing.T) {
	b, _ := newBase(t)
	a := echoArea(t, b, "RU.HOME")
	base := time.Unix(1700000000, 0)
	var ids []int64
	for i := 0; i < 5; i++ {
		m := msg(a.ID, "", "")
		m.ArrivedAt = base.Add(time.Duration(i) * 24 * time.Hour)
		b.Add(m)
		ids = append(ids, m.ID)
	}
	local := msg(a.ID, "", "")
	local.State = msgbase.LocalNew
	b.Add(local)

	got := func(count int, since time.Time) []int64 {
		ms, err := b.ForRescan(a.ID, count, since)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, m := range ms {
			out = append(out, m.ID)
		}
		return out
	}
	if g := got(0, time.Time{}); len(g) != 5 || g[0] != ids[0] {
		t.Errorf("all: %v (the unexported local message must be left out)", g)
	}
	if g := got(2, time.Time{}); len(g) != 2 || g[0] != ids[3] || g[1] != ids[4] {
		t.Errorf("newest 2, oldest first: %v", g)
	}
	if g := got(0, base.Add(3*24*time.Hour)); len(g) != 2 || g[0] != ids[3] {
		t.Errorf("since day 3: %v", g)
	}
}
