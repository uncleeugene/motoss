package pkt

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/uncleeugene/motoss/ftn"
)

func addr(s string) ftn.Addr {
	a, err := ftn.ParseAddr(s)
	if err != nil {
		panic(err)
	}
	return a
}

func sampleMessage() *Message {
	return &Message{
		OrigNode: 85, DestNode: 444, OrigNet: 5083, DestNet: 5083, Attr: 0x0100,
		DateTime: []byte("28 Nov 26  19:04:05"),
		To:       []byte("All"), From: []byte("Eugene Erokhin"), Subject: []byte("Test"),
		Text: []byte("AREA:85.TALKS\r\x01MSGID: 2:5083/85 6a2b3c4d\rHello\r--- motoss\r * Origin: Jazz Station (2:5083/85)\rSEEN-BY: 5083/85 444\r\x01PATH: 5083/85\r"),
	}
}

func build(t *testing.T, h Header, msgs ...*Message) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := NewWriter(&buf, &h)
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
	return buf.Bytes()
}

func TestNewHeaderRoundTrip(t *testing.T) {
	when := time.Date(2026, 11, 28, 19, 4, 5, 0, time.UTC)
	h, err := NewHeader(addr("2:5083/85.1"), addr("2:5083/85"), when, "Secret", 0x10ff, 1, 9)
	if err != nil {
		t.Fatal(err)
	}
	data := build(t, h, sampleMessage())
	r, msgs := readAll(t, data)
	if r.Header != h {
		t.Fatalf("header changed:\n got %+v\nwant %+v", r.Header, h)
	}
	if got := r.Header.Orig().String(); got != "2:5083/85.1" {
		t.Errorf("orig %s", got)
	}
	if got := r.Header.PasswordString(); got != "Secret" {
		t.Errorf("password %q (must be kept as given)", got)
	}
	if tm, ok := r.Header.Time(); !ok || !tm.Equal(when) {
		t.Errorf("time %v %v", tm, ok)
	}
	if len(msgs) != 1 || !bytes.Equal(msgs[0].Text, sampleMessage().Text) {
		t.Fatal("message changed")
	}
	if _, err := NewHeader(addr("2:5083/85"), addr("2:5083/444"), when, "123456789", 0, 0, 0); err == nil {
		t.Error("9-byte password accepted")
	}
}

// FSC-0048: a point may put 0xFFFF in the net field and its net in AuxNet.
func TestFSC0048PointNet(t *testing.T) {
	h, _ := NewHeader(addr("2:5083/85.2"), addr("2:5083/85"), time.Now(), "", 0, 0, 0)
	h.OrigNet, h.AuxNet = 0xFFFF, 5083
	data := build(t, h)
	r, _ := readAll(t, data)
	if got := r.Header.Orig().String(); got != "2:5083/85.2" {
		t.Errorf("orig %s, want 2:5083/85.2", got)
	}
}

func TestStoneAgeHeader(t *testing.T) {
	b := make([]byte, HeaderSize)
	p := func(off int, v uint16) { binary.LittleEndian.PutUint16(b[off:], v) }
	p(0, 85)
	p(2, 444)
	p(4, 1989)
	p(6, 11) // December
	p(8, 24)
	p(16, 2400)
	p(18, 2)
	p(20, 5083)
	p(22, 5083)
	p(34, 2)
	p(36, 2)
	copy(b[38:], "junk the spec calls fill") // must survive a round trip
	h, err := ParseHeader(b)
	if err != nil {
		t.Fatal(err)
	}
	if h.Format != Format2 || h.Orig().String() != "2:5083/85" || h.Baud != 2400 {
		t.Fatalf("parsed %+v", h)
	}
	if tm, ok := h.Time(); !ok || tm.Month() != time.December {
		t.Errorf("time %v", tm)
	}
	out, _ := h.MarshalBinary()
	if !bytes.Equal(out, b) {
		t.Error("type 2 header did not round-trip")
	}
}

func TestType22Header(t *testing.T) {
	b := make([]byte, HeaderSize)
	p := func(off int, v uint16) { binary.LittleEndian.PutUint16(b[off:], v) }
	p(0, 85)
	p(2, 444)
	p(4, 7) // orig point
	p(16, 2)
	p(18, 2)
	p(20, 5083)
	p(22, 5083)
	p(34, 2)
	p(36, 2)
	copy(b[38:], "fidonet")
	copy(b[46:], "fidonet")
	h, err := ParseHeader(b)
	if err != nil {
		t.Fatal(err)
	}
	if h.Format != Format22 || h.Orig().String5D() != "2:5083/85.7@fidonet" {
		t.Fatalf("parsed %v %s", h.Format, h.Orig().String5D())
	}
	if _, ok := h.Time(); ok {
		t.Error("type 2.2 has no date")
	}
	out, _ := h.MarshalBinary()
	if !bytes.Equal(out, b) {
		t.Error("type 2.2 header did not round-trip")
	}
}

func TestDamagedPackets(t *testing.T) {
	h, _ := NewHeader(addr("2:5083/444"), addr("2:5083/85"), time.Now(), "", 0, 0, 0)
	good := build(t, h, sampleMessage(), sampleMessage())
	hdr := good[:HeaderSize]

	if _, err := NewReader(bytes.NewReader(good[:40])); !errors.Is(err, ErrShortHeader) {
		t.Errorf("short header: %v", err)
	}
	bad := append([]byte{}, hdr...)
	bad[18] = 3
	if _, err := NewReader(bytes.NewReader(bad)); err == nil || !strings.Contains(err.Error(), "version 3") {
		t.Errorf("bad version: %v", err)
	}

	// Missing terminator: both messages are delivered, then ErrNoTerminator.
	r, _ := NewReader(bytes.NewReader(good[:len(good)-2]))
	n := 0
	for {
		_, err := r.Next()
		if err != nil {
			if !errors.Is(err, ErrNoTerminator) || n != 2 {
				t.Errorf("no terminator: %d messages, %v", n, err)
			}
			break
		}
		n++
	}

	// Cut off inside the second message: first is fine, then a FormatError
	// pointing at the second message's start.
	secondStart := HeaderSize + (len(good)-HeaderSize-2)/2
	for _, cut := range []int{secondStart + 1, secondStart + 5, secondStart + 20, len(good) - 10} {
		r, _ := NewReader(bytes.NewReader(good[:cut]))
		if _, err := r.Next(); err != nil {
			t.Fatalf("cut %d: first message: %v", cut, err)
		}
		_, err := r.Next()
		var fe *FormatError
		if !errors.As(err, &fe) || fe.Offset != int64(secondStart) || !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("cut %d: %v", cut, err)
		}
		if _, err := r.Next(); !errors.Is(err, io.EOF) {
			t.Errorf("cut %d: reader continued after damage: %v", cut, err)
		}
	}

	// Wrong message type.
	bad = append(append([]byte{}, hdr...), 1, 0)
	r, _ = NewReader(bytes.NewReader(bad))
	if _, err := r.Next(); err == nil || !strings.Contains(err.Error(), "message type 1") {
		t.Errorf("message type: %v", err)
	}

	// A text without NUL longer than the limit stops the reader.
	r, _ = NewReader(bytes.NewReader(good[:len(good)-2]))
	r.MaxText = 10
	if _, err := r.Next(); err == nil || !strings.Contains(err.Error(), "text") {
		t.Errorf("text limit: %v", err)
	}
}

func TestWriterRefusesNUL(t *testing.T) {
	h, _ := NewHeader(addr("2:5083/85"), addr("2:5083/444"), time.Now(), "", 0, 0, 0)
	w, _ := NewWriter(io.Discard, &h)
	m := sampleMessage()
	m.Subject = []byte("bad\x00subject")
	if err := w.Write(m); err == nil {
		t.Error("NUL in subject accepted")
	}
}

func TestSplitArea(t *testing.T) {
	cases := []struct {
		text, tag, rest string
		ok              bool
	}{
		{"AREA:RU.HOME\rHello\r", "RU.HOME", "Hello\r", true},
		{"AREA: ru.home \rHello\r", "ru.home", "Hello\r", true},
		{"AREA:2.5083.INFO\r\n\xbaline\r\n", "2.5083.INFO", "\n\xbaline\r\n", true}, // ParToss CR LF
		{"\x01INTL 2:5083/85 2:5083/444\rHi\r", "", "\x01INTL 2:5083/85 2:5083/444\rHi\r", false},
		{"AREA:\rHi\r", "", "AREA:\rHi\r", false},
		{"AREA:LAST", "LAST", "", true},
	}
	for _, c := range cases {
		m := &Message{Text: []byte(c.text)}
		tag, rest, ok := m.SplitArea()
		if tag != c.tag || string(rest) != c.rest || ok != c.ok {
			t.Errorf("SplitArea(%q) = %q %q %v", c.text, tag, rest, ok)
		}
	}
}

func TestDates(t *testing.T) {
	cases := []struct {
		in   string
		want time.Time
	}{
		{"27 Nov 26  14:02:11", time.Date(2026, 11, 27, 14, 2, 11, 0, time.UTC)},
		{"01 Jan 80  00:00:00", time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"31 Dec 79  23:59:59", time.Date(2079, 12, 31, 23, 59, 59, 0, time.UTC)},
		{"Fri  1 Dec 89 12:34", time.Date(1989, 12, 1, 12, 34, 0, 0, time.UTC)}, // SEAdog
		{"5 may 03 1:02:03", time.Date(2003, 5, 5, 1, 2, 3, 0, time.UTC)},
	}
	for _, c := range cases {
		got, err := ParseDate([]byte(c.in))
		if err != nil || !got.Equal(c.want) {
			t.Errorf("ParseDate(%q) = %v, %v", c.in, got, err)
		}
	}
	for _, bad := range []string{"", "32 Jan 26  00:00:00", "01 Foo 26  00:00:00", "01 Jan 2026  00:00:00", "01 Jan 26  25:00:00", "01 Jan 26", "01 Jan 26  1:-2:3", "30 Feb 26  00:00:00"} {
		if _, err := ParseDate([]byte(bad)); err == nil {
			t.Errorf("ParseDate(%q) succeeded", bad)
		}
	}
	d := time.Date(2026, 3, 5, 7, 8, 9, 0, time.UTC)
	if got := FormatDate(d); string(got) != "05 Mar 26  07:08:09" || len(got) != DateTimeLen {
		t.Errorf("FormatDate = %q", got)
	}
	if back, _ := ParseDate(FormatDate(d)); !back.Equal(d) {
		t.Error("FormatDate does not round-trip")
	}
}

func TestValidate(t *testing.T) {
	if err := sampleMessage().Validate(); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("x", 36)
	for name, mod := range map[string]func(*Message){
		"to":      func(m *Message) { m.To = []byte(long) },
		"from":    func(m *Message) { m.From = []byte(long) },
		"subject": func(m *Message) { m.Subject = []byte(strings.Repeat("x", 72)) },
		"date":    func(m *Message) { m.DateTime = []byte("1 Jan 26 00:00") },
		"text":    func(m *Message) { m.Text = []byte("a\x00b") },
	} {
		m := sampleMessage()
		mod(m)
		if err := m.Validate(); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
