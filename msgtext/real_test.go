package msgtext

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uncleeugene/motoss/pkt"
)

// realTexts returns the texts (AREA line removed) of the messages in the
// sample bundles in ../pieces, which are not in git.
func realTexts(t *testing.T) (areas []string, texts [][]byte) {
	t.Helper()
	bundles, _ := filepath.Glob("../pieces/*")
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
				tag, rest, _ := m.SplitArea()
				areas = append(areas, tag)
				texts = append(texts, rest)
			}
			rc.Close()
		}
		zr.Close()
	}
	if len(texts) == 0 {
		t.Skip("no sample bundles in ../pieces")
	}
	return areas, texts
}

func TestRealTexts(t *testing.T) {
	areas, texts := realTexts(t)
	for i, raw := range texts {
		tx := Parse(raw)
		if !bytes.Equal(tx.Bytes(), raw) {
			t.Fatalf("message %d: Bytes() differs from input", i)
		}
		id, ok := tx.MsgID()
		if !ok || len(strings.Fields(id)) != 2 {
			t.Errorf("message %d: MSGID %q", i, id)
		}
		o, ok := tx.OriginAddr()
		if !ok || o.Zone != 2 {
			t.Errorf("message %d: origin %v %v", i, o, ok)
		}
		seen, path := tx.SeenBy(), tx.Path()
		if len(seen) == 0 || len(path) == 0 {
			t.Errorf("message %d: %d SEEN-BY, %d PATH nodes", i, len(seen), len(path))
		}
		// Every sample was routed via one of our uplinks to us.
		if last := path[len(path)-1]; last.Net != 5083 || (last.Node != 1 && last.Node != 444) {
			t.Errorf("message %d: path ends at %v", i, last)
		}
		if areas[i] == "RU.HOME" {
			if cs, lvl, ok := tx.Charset(); cs != "CP866" || lvl != 2 || !ok {
				t.Errorf("message %d: charset %q %d", i, cs, lvl)
			}
		}
		var nTear, nOrigin int
		for _, l := range tx.Lines {
			switch l.Kind {
			case Tearline:
				nTear++
			case Origin:
				nOrigin++
			}
		}
		if nTear != 1 || nOrigin != 1 {
			t.Errorf("message %d: %d tearlines, %d origins", i, nTear, nOrigin)
		}

		// Our SEEN-BY formatting reproduces what the uplinks wrote.
		before := tx.Bytes()
		tx.SetSeenBy(seen, DefaultLineWidth)
		if !bytes.Equal(tx.Bytes(), before) {
			t.Errorf("message %d: re-formatted SEEN-BY differs:\n%s\n---\n%s", i, seenLines(before), seenLines(tx.Bytes()))
		}
	}
}

func seenLines(b []byte) string {
	var out []string
	for _, l := range bytes.Split(b, []byte{'\r'}) {
		if bytes.HasPrefix(l, []byte("SEEN-BY")) {
			out = append(out, string(l))
		}
	}
	return strings.Join(out, "\n")
}
