package sqlitebase

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uncleeugene/motoss/msgbase"
	"github.com/uncleeugene/motoss/pkt"
)

type packed struct {
	link string
	m    *pkt.Message
}

func realMessages(t *testing.T) []packed {
	t.Helper()
	bundles, _ := filepath.Glob("../../pieces/*")
	var out []packed
	for _, b := range bundles {
		zr, err := zip.OpenReader(b)
		if err != nil {
			continue
		}
		for _, f := range zr.File {
			if !strings.EqualFold(filepath.Ext(f.Name), ".pkt") {
				continue
			}
			rc, _ := f.Open()
			r, err := pkt.NewReader(rc)
			if err != nil {
				t.Fatal(err)
			}
			for {
				m, err := r.Next()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				out = append(out, packed{r.Header.Orig().String(), m})
			}
			rc.Close()
		}
		zr.Close()
	}
	if len(out) == 0 {
		t.Skip("no sample bundles in ../../pieces")
	}
	return out
}

// Real echomail goes into the base and comes out byte for byte as it
// arrived, through a reopen of the file.
func TestRealMessagesRoundTrip(t *testing.T) {
	msgs := realMessages(t)
	b, path := newBase(t)
	areas := map[string]int64{}
	ids := make([]int64, len(msgs))
	err := b.Update(func(tx msgbase.Base) error {
		for i, p := range msgs {
			conv, err := msgbase.FromPacked(p.m, p.link, 2, time.Now())
			if err != nil {
				return err
			}
			if _, ok := areas[conv.Area]; !ok {
				a := msgbase.Area{Tag: conv.Area, Kind: msgbase.Echo, DefaultCharset: "CP866"}
				if err := tx.CreateArea(&a); err != nil {
					return err
				}
				areas[conv.Area] = a.ID
			}
			conv.Message.AreaID = areas[conv.Area]
			if err := tx.Add(&conv.Message); err != nil {
				return err
			}
			ids[i] = conv.Message.ID
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	b.Close()
	b, err = Open(path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	tz := 0
	for i, p := range msgs {
		m, err := b.Get(ids[i])
		if err != nil {
			t.Fatal(err)
		}
		tag, _, _ := p.m.SplitArea()
		out := msgbase.ToPacked(m, tag, p.m.OrigNet, p.m.OrigNode, p.m.DestNet, p.m.DestNode)
		out.Attr, out.Cost = p.m.Attr, p.m.Cost
		if !bytes.Equal(out.Text, p.m.Text) || !bytes.Equal(out.DateTime, p.m.DateTime) ||
			!bytes.Equal(out.From, p.m.From) || !bytes.Equal(out.To, p.m.To) || !bytes.Equal(out.Subject, p.m.Subject) {
			t.Errorf("message %d does not come back byte for byte", i)
		}
		if m.MsgID == "" || m.OrigAddr == "" || m.FromLink == "" || m.WrittenAt.IsZero() {
			t.Errorf("message %d: msgid %q orig %q link %q written %v", i, m.MsgID, m.OrigAddr, m.FromLink, m.WrittenAt)
		}
		if tag == "RU.HOME" && m.Charset != "CP866" {
			t.Errorf("message %d: charset %q", i, m.Charset)
		}
		if m.TZOffset != nil {
			tz++
			local, _ := p.m.Date()
			if !m.WrittenAt.Equal(local.Add(-time.Duration(*m.TZOffset) * time.Minute)) {
				t.Errorf("message %d: TZUTC not applied", i)
			}
		}
	}
	if tz != 1 {
		t.Errorf("%d messages with TZUTC, the samples have 1", tz)
	}
	a, _ := b.Area("ru.home")
	if n, _ := b.Count(a.ID); n != 7 {
		t.Errorf("RU.HOME holds %d messages", n)
	}
}
