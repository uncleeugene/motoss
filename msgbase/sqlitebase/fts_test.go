package sqlitebase

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uncleeugene/motoss/msgbase"
)

// testText indexes the raw bytes, with the area charset as a word of the
// body, so tests can see which charset a message was indexed with.
func testText(m *msgbase.Message, areaCharset string) (string, string, string, string) {
	return string(m.Subject), string(m.From), string(m.To), "cs" + strings.ReplaceAll(areaCharset, "-", "") + " " + string(m.Text)
}

func openFTS(t *testing.T, path, version string) *Base {
	t.Helper()
	b, err := Open(path, Options{Create: true, SystemAddress: "2:5083/85", FTS: testText, FTSVersion: version})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func hits(t *testing.T, b *Base, q string) []int64 {
	t.Helper()
	var ids []int64
	if err := b.db.Raw(`SELECT rowid FROM messages_fts WHERE messages_fts MATCH ? ORDER BY rowid`, q).Scan(&ids).Error; err != nil {
		t.Fatalf("match %q: %v", q, err)
	}
	return ids
}

// intact runs FTS5's own consistency check of the index. For a
// contentless table it checks the index's structure only: a removal with
// the wrong text passes it, leaving the old words findable, which is what
// the tests look for instead.
func intact(t *testing.T, b *Base) {
	t.Helper()
	if err := b.db.Exec(`INSERT INTO messages_fts(messages_fts) VALUES ('integrity-check')`).Error; err != nil {
		t.Fatalf("index damaged: %v", err)
	}
}

func addMsg(t *testing.T, b *Base, area int64, text string, state msgbase.State) *msgbase.Message {
	t.Helper()
	m := &msgbase.Message{AreaID: area, From: []byte("Ivan"), To: []byte("All"), Subject: []byte("subj"),
		Text: []byte(text), State: state, ArrivedAt: time.Now()}
	if err := b.Add(m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestFTSFollowsTheBase(t *testing.T) {
	b := openFTS(t, filepath.Join(t.TempDir(), "base.sqlite"), "1")
	defer b.Close()
	if !b.HasFTS() {
		t.Fatal("meta.fts not set on a new base")
	}
	a := &msgbase.Area{Tag: "RU.TEST", Kind: msgbase.Echo, DefaultCharset: "CP866", CreatedAt: time.Now()}
	other := &msgbase.Area{Tag: "RU.OTHER", Kind: msgbase.Echo, CreatedAt: time.Now()}
	b.CreateArea(a)
	b.CreateArea(other)

	got := addMsg(t, b, a.ID, "watermelon", msgbase.Received)
	mine := addMsg(t, b, a.ID, "melon", msgbase.LocalNew)
	if h := hits(t, b, "watermelon"); len(h) != 1 || h[0] != got.ID {
		t.Errorf("received mail not indexed on arrival: %v", h)
	}
	if h := hits(t, b, "cscp866"); len(h) != 1 {
		t.Errorf("area charset not passed: %v", h)
	}
	// Unsent: not yet; exported: yes.
	if h := hits(t, b, "melon"); len(h) != 0 {
		t.Errorf("unsent message indexed: %v", h)
	}
	if err := b.MarkExported([]int64{mine.ID}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if h := hits(t, b, "melon"); len(h) != 1 || h[0] != mine.ID {
		t.Errorf("exported message not indexed: %v", h)
	}
	// Exporting again changes nothing.
	b.MarkExported([]int64{mine.ID}, time.Now())
	intact(t, b)

	// Taken out on delete...
	if err := b.Delete(got.ID); err != nil {
		t.Fatal(err)
	}
	if h := hits(t, b, "watermelon"); len(h) != 0 {
		t.Errorf("deleted message still found: %v", h)
	}
	// ... on purge ...
	old := addMsg(t, b, other.ID, "pumpkin", msgbase.Received)
	b.db.Exec(`UPDATE messages SET arrived_at = ? WHERE id = ?`, time.Now().Add(-48*time.Hour).Unix(), old.ID)
	addMsg(t, b, other.ID, "squash", msgbase.Received)
	if n, err := b.Purge(other.ID, msgbase.PurgeRule{Before: time.Now().Add(-time.Hour)}); err != nil || n != 1 {
		t.Fatalf("purge: %d %v", n, err)
	}
	if h := hits(t, b, "pumpkin"); len(h) != 0 {
		t.Errorf("purged message still found: %v", h)
	}
	if h := hits(t, b, "squash"); len(h) != 1 {
		t.Errorf("kept message lost: %v", h)
	}
	// ... and with its area.
	if err := b.DeleteArea(other.ID); err != nil {
		t.Fatal(err)
	}
	if h := hits(t, b, "squash"); len(h) != 0 {
		t.Errorf("message of a deleted area still found: %v", h)
	}
	intact(t, b)
}

func TestFTSRemovesWithTheTextItIndexed(t *testing.T) {
	b := openFTS(t, filepath.Join(t.TempDir(), "base.sqlite"), "1")
	defer b.Close()
	a := &msgbase.Area{Tag: "RU.TEST", Kind: msgbase.Echo, DefaultCharset: "CP866", CreatedAt: time.Now()}
	b.CreateArea(a)
	m := addMsg(t, b, a.ID, "cherry", msgbase.Received)
	// The area's charset changes after the message was indexed.
	a.DefaultCharset = "KOI8-R"
	if err := b.UpdateArea(a); err != nil {
		t.Fatal(err)
	}
	if err := b.Delete(m.ID); err != nil {
		t.Fatal(err)
	}
	if h := hits(t, b, "cscp866"); len(h) != 0 {
		t.Errorf("the words indexed with the old charset stayed: %v", h)
	}
	intact(t, b)
}

func TestFTSBuildsForExistingBases(t *testing.T) {
	path := filepath.Join(t.TempDir(), "base.sqlite")
	// A base kept without the index, as editors open it.
	plain, err := Open(path, Options{Create: true, SystemAddress: "2:5083/85"})
	if err != nil {
		t.Fatal(err)
	}
	a := &msgbase.Area{Tag: "RU.TEST", Kind: msgbase.Echo, CreatedAt: time.Now()}
	plain.CreateArea(a)
	for i := 0; i < 1200; i++ { // more than one batch
		addMsg(t, plain, a.ID, "apple", msgbase.Received)
	}
	addMsg(t, plain, a.ID, "pear", msgbase.LocalNew)
	if plain.HasFTS() || plain.FTSPresent() {
		t.Fatal("index without FTS")
	}
	plain.Close()

	b := openFTS(t, path, "1")
	if !b.HasFTS() {
		t.Fatal("not complete")
	}
	if h := hits(t, b, "apple"); len(h) != 1200 {
		t.Errorf("indexed %d of 1200", len(h))
	}
	if h := hits(t, b, "pear"); len(h) != 0 {
		t.Errorf("unsent message indexed")
	}
	b.Close()

	// An editor opening it leaves it alone.
	ed, _ := Open(path, Options{})
	if !ed.HasFTS() || len(hits(t, ed, "apple")) != 1200 {
		t.Error("an editor changed the index")
	}
	ed.Close()

	// The way text is made changed: built again.
	b = openFTS(t, path, "2")
	if h := hits(t, b, "apple"); len(h) != 1200 {
		t.Errorf("after a rebuild: %d", len(h))
	}
	intact(t, b)
	if err := b.RebuildFTS(); err != nil {
		t.Fatal(err)
	}
	if h := hits(t, b, "apple"); len(h) != 1200 || !b.HasFTS() {
		t.Errorf("after RebuildFTS: %d", len(h))
	}

	// Turned off: gone, and readers are told.
	if err := b.DropFTS(); err != nil {
		t.Fatal(err)
	}
	if b.HasFTS() || b.FTSPresent() {
		t.Error("index left after DropFTS")
	}
	b.Close()
}
