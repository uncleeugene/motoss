package msgbase

import (
	"bytes"
	"testing"
	"time"

	"github.com/uncleeugene/motoss/pkt"
)

func TestFromPackedNetmail(t *testing.T) {
	m := &pkt.Message{OrigNet: 229, OrigNode: 426, DestNet: 5083, DestNode: 85, Attr: 1,
		DateTime: []byte("28 Nov 26  10:00:00"), From: []byte("Ward"), To: []byte("Eugene"), Subject: []byte("Hi"),
		Text: []byte("\x01INTL 2:5083/85 1:229/426\x0d\x01FMPT 7\x0d\x01TOPT 1\x0d\x01MSGID: 1:229/426.7 1\x0d\x01TZUTC: -0500\x0dHello\x0d")}
	p, err := FromPacked(m, "2:5083/444", 2, time.Unix(1764320000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if p.Area != "" || p.Message.OrigAddr != "1:229/426.7" || p.Message.DestAddr != "2:5083/85.1" {
		t.Fatalf("netmail: area %q %s -> %s", p.Area, p.Message.OrigAddr, p.Message.DestAddr)
	}
	if want := time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC); !p.Message.WrittenAt.Equal(want) {
		t.Errorf("written %v, want %v (10:00 at -0500)", p.Message.WrittenAt, want)
	}
	if !bytes.Equal(p.Message.Text, m.Text) || p.Message.State != Received || p.Message.FromLink != "2:5083/444" {
		t.Errorf("%+v", p.Message)
	}
	back := ToPacked(&p.Message, "", 229, 426, 5083, 85)
	if !bytes.Equal(back.Text, m.Text) || !bytes.Equal(back.DateTime, m.DateTime) {
		t.Error("netmail does not round-trip")
	}

	m.Text = []byte("\x01INTL broken\x0dHi\x0d")
	if _, err := FromPacked(m, "", 2, time.Now()); err == nil {
		t.Error("bad INTL accepted")
	}
}

// A message written locally has no raw date; one is generated in the
// writer's time zone when it is packed.
func TestToPackedLocalDate(t *testing.T) {
	off := 300 // UTC+5, Almaty
	m := &Message{WrittenAt: time.Date(2026, 11, 28, 14, 30, 0, 0, time.UTC), TZOffset: &off, Text: []byte("x\x0d")}
	out := ToPacked(m, "85.TALKS", 5083, 85, 5083, 444)
	if string(out.DateTime) != "28 Nov 26  19:30:00" {
		t.Errorf("date %q", out.DateTime)
	}
	if err := out.Validate(); err != nil {
		t.Error(err)
	}
	if string(out.Text) != "AREA:85.TALKS\x0dx\x0d" {
		t.Errorf("text %q", out.Text)
	}
}
