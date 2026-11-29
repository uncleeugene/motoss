package pkt

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

// realPackets returns the packets inside the echomail bundles in ../pieces.
// That folder holds private samples and is not in git; tests that need it
// skip when it is missing.
func realPackets(t *testing.T) map[string][]byte {
	t.Helper()
	bundles, _ := filepath.Glob("../pieces/*")
	out := map[string][]byte{}
	for _, b := range bundles {
		zr, err := zip.OpenReader(b)
		if err != nil {
			continue // not a ZIP bundle (configs)
		}
		for _, f := range zr.File {
			if !strings.EqualFold(filepath.Ext(f.Name), ".pkt") {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				t.Fatal(err)
			}
			out[filepath.Base(b)+"/"+f.Name] = data
		}
		zr.Close()
	}
	if len(out) == 0 {
		t.Skip("no sample bundles in ../pieces")
	}
	return out
}

func readAll(t *testing.T, data []byte) (*Reader, []*Message) {
	t.Helper()
	r, err := NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var msgs []*Message
	for {
		m, err := r.Next()
		if errors.Is(err, io.EOF) {
			return r, msgs
		}
		if err != nil {
			t.Fatalf("message %d: %v", len(msgs)+1, err)
		}
		msgs = append(msgs, m)
	}
}

func TestRealPacketsRoundTrip(t *testing.T) {
	total := 0
	for name, data := range realPackets(t) {
		r, msgs := readAll(t, data)
		if r.Offset() != int64(len(data)) {
			t.Errorf("%s: read %d of %d bytes", name, r.Offset(), len(data))
		}
		var out bytes.Buffer
		w, err := NewWriter(&out, &r.Header)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range msgs {
			if err := w.Write(m); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(out.Bytes(), data) {
			t.Errorf("%s: rewritten packet differs from the original", name)
		}

		// What the scan of these samples found: type 2+, 2:5083/85 as
		// destination, echomail from one of the two uplinks.
		if r.Header.Format != Format2Plus || r.Header.Dest().String() != "2:5083/85" {
			t.Errorf("%s: header %v to %s", name, r.Header.Format, r.Header.Dest())
		}
		if o := r.Header.Orig().String(); o != "2:5083/1" && o != "2:5083/444" {
			t.Errorf("%s: from %s", name, o)
		}
		if _, ok := r.Header.Time(); !ok {
			t.Errorf("%s: no packet time", name)
		}
		for _, m := range msgs {
			tag, rest, ok := m.SplitArea()
			if !ok || (tag != "2.5083.INFO" && tag != "RU.HOME") {
				t.Errorf("%s: area %q", name, tag)
			}
			if !bytes.Equal(append([]byte("AREA:"+tag+"\r"), rest...), m.Text) {
				t.Errorf("%s: AREA line does not rebuild", name)
			}
			if _, err := m.Date(); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			if err := m.Validate(); err != nil {
				t.Errorf("%s: real message fails FTS-0001 limits: %v", name, err)
			}
		}
		total += len(msgs)
	}
	if total != 14 {
		t.Errorf("%d messages, want 14", total)
	}
}
