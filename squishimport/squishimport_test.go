package squishimport

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uncleeugene/motoss/msgbase"
	"github.com/uncleeugene/motoss/msgbase/sqlitebase"
	"github.com/uncleeugene/motoss/squish"
	"github.com/uncleeugene/motoss/squish/squishtest"
)

const sysop = "Eugene Erokhin"

func openBase(t *testing.T, areas ...msgbase.Area) (*sqlitebase.Base, []msgbase.Area) {
	t.Helper()
	b, err := sqlitebase.Open(filepath.Join(t.TempDir(), "msgbase.sqlite"), sqlitebase.Options{Create: true, SystemAddress: "2:5083/85"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	if err := b.EnsureDupes(); err != nil {
		t.Fatal(err)
	}
	for i := range areas {
		if err := b.CreateArea(&areas[i]); err != nil {
			t.Fatal(err)
		}
	}
	return b, areas
}

var day = time.Date(2026, 11, 1, 12, 0, 0, 0, time.Local)

const (
	local = squish.AttrLocal
	sent  = squish.AttrSent
)

func TestImportNetmail(t *testing.T) {
	path := squishtest.Write(t, []squishtest.Msg{
		{UID: 1, From: "Robot", To: sysop, MsgID: "2:5083/444 1", Arrived: day},
		{UID: 2, Attr: local | sent, From: sysop, To: "Robot", MsgID: "2:5083/85 2", Arrived: day.Add(time.Hour), ReplyTo: 1},
		{UID: 3, Attr: local, From: sysop, To: "Bob", Subj: "not sent yet", MsgID: "2:5083/85 3", Arrived: day.Add(2 * time.Hour)},
		// A draft Squish lost track of: kept, but never sent.
		{UID: 4, Attr: local, From: sysop, To: "Bob", Subj: "draft", MsgID: "2:5083/85 4", Arrived: day.Add(3 * time.Hour), Unlisted: true},
	}, 2)
	b, areas := openBase(t, msgbase.Area{Tag: "NETMAIL", Kind: msgbase.Netmail})
	res, err := Import(b, areas[0], path, Options{Reader: sysop, DefaultZone: 2})
	if err != nil {
		t.Fatal(err)
	}
	if res.Imported != 4 || res.Pending != 1 || res.Read != 2 || res.Dupes != 0 {
		t.Errorf("result %+v", res)
	}
	if len(res.Recovered) != 1 || !strings.Contains(res.Recovered[0], `"draft"`) {
		t.Errorf("recovered %q", res.Recovered)
	}
	ids, _ := b.IDs(areas[0].ID)
	var states []string
	for _, id := range ids {
		m, _ := b.Get(id)
		states = append(states, string(m.State))
	}
	if got := strings.Join(states, " "); got != "received exported local exported" {
		t.Errorf("states %s", got)
	}
	reply, _ := b.Get(ids[1])
	if reply.ReplyToID != ids[0] || reply.OrigAddr != "2:5083/444" || reply.DestAddr != "2:5083/85" {
		t.Errorf("reply %d (want %d), %s -> %s", reply.ReplyToID, ids[0], reply.OrigAddr, reply.DestAddr)
	}
	if lr, _ := b.LastRead(sysop, areas[0].ID); lr.LastID != ids[1] {
		t.Errorf("last read %+v, want %d", lr, ids[1])
	}
	if f, _ := b.Flags(sysop, ids[2]); f&msgbase.FlagRead != 0 {
		t.Error("a message after the last-read one is marked read")
	}
	pending, _ := b.Pending()
	if len(pending) != 1 || string(pending[0].Subject) != "not sent yet" || pending[0].DateRaw != nil {
		t.Errorf("pending %+v", pending)
	}
}

func TestNoSendAndRerun(t *testing.T) {
	path := squishtest.Write(t, []squishtest.Msg{
		{UID: 1, Attr: local, From: sysop, MsgID: "2:5083/85 1", Arrived: day},
	})
	b, areas := openBase(t, msgbase.Area{Tag: "NETMAIL", Kind: msgbase.Netmail})
	res, err := Import(b, areas[0], path, Options{NoSend: true})
	if err != nil || res.Pending != 0 || res.Imported != 1 || res.Read != 0 {
		t.Fatalf("%+v, %v", res, err)
	}
	// Run again: the area has mail, so it is skipped...
	res, err = Import(b, areas[0], path, Options{})
	if err != nil || res.Skipped == "" || res.Imported != 0 {
		t.Fatalf("again: %+v, %v", res, err)
	}
	// ...unless forced.
	if res, err = Import(b, areas[0], path, Options{Force: true}); err != nil || res.Imported != 1 {
		t.Fatalf("forced: %+v, %v", res, err)
	}
}

func TestImportEchoFillsDupeHistory(t *testing.T) {
	path := squishtest.Write(t, []squishtest.Msg{
		{UID: 1, From: "Alice", MsgID: "2:5020/1 1", Arrived: day},
		{UID: 2, Attr: local | sent | squish.AttrScanned, From: sysop, MsgID: "2:5083/85 2", Arrived: day.Add(time.Hour)},
	}, 2)
	b, areas := openBase(t, msgbase.Area{Tag: "RU.FTN.DEVELOP", Kind: msgbase.Echo})
	res, err := Import(b, areas[0], path, Options{Reader: sysop})
	if err != nil {
		t.Fatal(err)
	}
	if res.Imported != 2 || res.Pending != 0 || res.Dupes != 1 || res.Read != 2 {
		t.Errorf("result %+v", res)
	}
	ids, _ := b.IDs(areas[0].ID)
	m, _ := b.Get(ids[0])
	if m.MsgID != "2:5020/1 1" || m.OrigAddr != "2:5083/444" || strings.HasPrefix(string(m.Text), "AREA:") || m.Charset != "CP866" {
		t.Errorf("message %+v", m)
	}
	// The tosser now takes the same message from a link as a duplicate.
	dupe, err := b.SeenDupe("RU.FTN.DEVELOP", msgbase.DupeID(m.Text, m.From, m.To, m.DateRaw, m.Subject), time.Now())
	if err != nil || !dupe {
		t.Errorf("not in the dupe history: %v, %v", dupe, err)
	}
}

// The Squish bases in ../pieces (not in git).
func TestImportRealBases(t *testing.T) {
	for _, tc := range []struct {
		tag             string
		kind            msgbase.AreaKind
		count, recovred int
	}{
		{"NETMAIL", msgbase.Netmail, 95, 2},
		{"RU.FTN.DEVELOP", msgbase.Echo, 1140, 1},
	} {
		path := "../pieces/" + strings.ToLower(tc.tag)
		if _, err := os.Stat(path + ".sqd"); err != nil {
			t.Skip("no Squish bases in ../pieces")
		}
		b, areas := openBase(t, msgbase.Area{Tag: tc.tag, Kind: tc.kind})
		res, err := Import(b, areas[0], path, Options{Reader: sysop, DefaultZone: 2})
		if err != nil {
			t.Fatal(err)
		}
		if res.Imported != tc.count || len(res.Recovered) != tc.recovred || res.Read != tc.count || res.Pending != 0 {
			t.Errorf("%s: %+v", tc.tag, res)
		}
		ids, _ := b.IDs(areas[0].ID)
		for _, id := range ids {
			m, _ := b.Get(id)
			if m.OrigAddr == "" || m.WrittenAt.IsZero() || (tc.kind == msgbase.Netmail && m.DestAddr == "") {
				t.Errorf("%s: message %d lacks addresses or a date: %s -> %s, %v", tc.tag, id, m.OrigAddr, m.DestAddr, m.WrittenAt)
				break
			}
		}
	}
}
