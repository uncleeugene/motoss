package msgbase

import (
	"strings"
	"testing"
)

func TestDupeID(t *testing.T) {
	from, to, date, subj := []byte("A"), []byte("All"), []byte("27 Nov 26  12:00:00"), []byte("S")
	withID := []byte("\x01MSGID: 2:5083/444 6a1f00c2\rhi\r")
	if id := DupeID(withID, from, to, date, subj); id != "2:5083/444 6a1f00c2" {
		t.Errorf("MSGID: %q", id)
	}

	// Without MSGID: the same message via two routes (different SEEN-BY
	// and PATH) is the same; a different body or header is not.
	viaA := []byte("\x01PID: x\rhello\r--- t\r * Origin: o (2:1/1)\rSEEN-BY: 1/1 2\r\x01PATH: 1/1\r")
	viaB := []byte("\x01PID: x\rhello\r--- t\r * Origin: o (2:1/1)\rSEEN-BY: 1/1 3 5083/444\r\x01PATH: 1/1 5083/444\r")
	a, b := DupeID(viaA, from, to, date, subj), DupeID(viaB, from, to, date, subj)
	if a != b || !strings.HasPrefix(a, "crc ") || len(a) != len("crc ")+8 {
		t.Fatalf("routes give %q and %q", a, b)
	}
	changed := []byte(strings.Replace(string(viaA), "hello", "hello!", 1))
	if DupeID(changed, from, to, date, subj) == a {
		t.Error("different body, same ID")
	}
	if DupeID(viaA, from, to, date, []byte("other")) == a {
		t.Error("different subject, same ID")
	}
}
