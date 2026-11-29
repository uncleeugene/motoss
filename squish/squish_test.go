package squish_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uncleeugene/motoss/ftn"
	. "github.com/uncleeugene/motoss/squish"
	"github.com/uncleeugene/motoss/squish/squishtest"
)

var day = time.Date(2026, 11, 1, 12, 0, 0, 0, time.Local)

func TestReadsAHealthyBase(t *testing.T) {
	path := squishtest.Write(t, []squishtest.Msg{
		{UID: 1, From: "Alice", Subj: "first", MsgID: "2:5083/444 1", Arrived: day},
		{UID: 2, From: "Bob", Subj: "deleted", MsgID: "2:5083/444 2", Arrived: day.Add(time.Hour), Free: true},
		{UID: 3, From: "Carol", Subj: "Re: first", MsgID: "2:5083/444 3", Arrived: day.Add(2 * time.Hour), ReplyTo: 1},
	}, 3)
	b, err := Open(path + ".sqd") // the .sqd name works too
	if err != nil {
		t.Fatal(err)
	}
	msgs, rep, err := b.Messages()
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 || rep.Live != 2 || len(rep.Problems) != 0 {
		t.Fatalf("%d messages, report %+v", len(msgs), rep)
	}
	m := msgs[1]
	if m.UID != 3 || m.ReplyTo != 1 || string(m.From) != "Carol" || string(m.Subj) != "Re: first" ||
		m.Orig != (ftn.Addr{Zone: 2, Net: 5083, Node: 444}) || !m.Arrived.Equal(day.Add(2*time.Hour)) ||
		string(m.FTSCDate) != day.Add(2*time.Hour).Format("02 Jan 06  15:04:05") {
		t.Errorf("message %+v", m)
	}
	want := "\x01MSGID: 2:5083/444 3\r\x01CHRS: CP866 2\rHello\r"
	if got := string(m.Text()); got[:len(want)] != want || !bytes.HasSuffix(m.Text(), []byte("\x01PATH: 5083/444\r")) {
		t.Errorf("text %q", got)
	}
	if len(b.LastRead) != 1 || b.LastRead[0] != 3 {
		t.Errorf("last read %v", b.LastRead)
	}
}

func TestReadsADamagedBase(t *testing.T) {
	path := squishtest.Write(t, []squishtest.Msg{
		{UID: 1, From: "Alice", MsgID: "2:5083/444 1", Arrived: day},
		// The chain breaks here: the rest is found through the index.
		{UID: 2, From: "Bob", MsgID: "2:5083/444 2", Arrived: day.Add(time.Hour), Unchain: true},
		{UID: 3, From: "Carol", MsgID: "2:5083/444 3", Arrived: day.Add(2 * time.Hour)},
		// An old copy of message 3, left behind when it was rewritten.
		{UID: 3, From: "Carol", MsgID: "2:5083/444 3", Arrived: day.Add(2 * time.Hour), Unlisted: true},
		// A message both lists lost.
		{UID: 4, From: "Dave", MsgID: "2:5083/444 4", Arrived: day.Add(3 * time.Hour), Unlisted: true},
	})
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	msgs, rep, err := b.Messages()
	if err != nil {
		t.Fatal(err)
	}
	var from []string
	for _, m := range msgs {
		from = append(from, string(m.From))
	}
	if got := strings.Join(from, " "); got != "Alice Bob Carol Dave" {
		t.Fatalf("messages %v", from)
	}
	if rep.Live != 3 || rep.Recovered != 1 || rep.Stale != 1 || !msgs[3].Recovered || msgs[2].Recovered {
		t.Errorf("report %+v", rep)
	}
	if len(rep.Problems) != 4 {
		t.Errorf("problems %q", rep.Problems)
	}
}

func TestRejectsWhatIsNotSquish(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x")
	os.WriteFile(path+".sqd", []byte("not a squish base"), 0o644)
	if _, err := Open(path); err == nil {
		t.Error("a short file was accepted")
	}
	if _, err := Open(filepath.Join(t.TempDir(), "missing")); !os.IsNotExist(err) {
		t.Errorf("missing base: %v", err)
	}
}
