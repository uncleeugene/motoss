package pkt

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"time"
)

// FuzzReader feeds arbitrary bytes to the reader. It must never panic, and
// any packet it reads completely must be written back byte for byte.
func FuzzReader(f *testing.F) {
	h, _ := NewHeader(addr("2:5083/444"), addr("2:5083/85"), time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC), "PW", 0x10ff, 1, 9)
	var buf bytes.Buffer
	w, _ := NewWriter(&buf, &h)
	w.Write(sampleMessage())
	w.Close()
	f.Add(buf.Bytes())
	f.Add(buf.Bytes()[:HeaderSize+3])
	f.Fuzz(func(t *testing.T, data []byte) {
		r, err := NewReader(bytes.NewReader(data))
		if err != nil {
			return
		}
		r.MaxText = 1 << 16
		var msgs []*Message
		for {
			m, err := r.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return // damaged: fine, as long as it did not panic
			}
			msgs = append(msgs, m)
		}
		var out bytes.Buffer
		w, err := NewWriter(&out, &r.Header)
		if err != nil {
			t.Fatalf("header that parsed does not marshal: %v", err)
		}
		for _, m := range msgs {
			if err := w.Write(m); err != nil {
				t.Fatal(err)
			}
		}
		w.Close()
		if !bytes.Equal(out.Bytes(), data[:r.Offset()]) {
			t.Fatalf("round trip differs:\n in  %x\n out %x", data[:r.Offset()], out.Bytes())
		}
	})
}
