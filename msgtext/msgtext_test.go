package msgtext

import (
	"bytes"
	"strings"
	"testing"
)

func text(lines ...string) []byte { return []byte(strings.Join(lines, "\r") + "\r") }

func kinds(t *Text) string {
	var s []string
	for _, l := range t.Lines {
		s = append(s, l.Kind.String())
	}
	return strings.Join(s, ",")
}

func TestClassify(t *testing.T) {
	raw := text(
		"\x01MSGID: 2:5083/85 6a2b3c4d",
		"\x01FLAGS DIR",
		"Hi,",
		"SEEN-BY: 1/1 2  <- quoted in the body, not a control line",
		"---",
		"--- GoldED+/W64",
		"---- not a tearline",
		" * Origin: Jazz Station (2:5083/85)",
		"SEEN-BY: 5083/85 444",
		"\x01PATH: 5083/85",
	)
	tx := Parse(raw)
	want := "kludge,kludge,body,body,tearline,tearline,body,origin,seen-by,kludge"
	if got := kinds(tx); got != want {
		t.Fatalf("kinds:\n got %s\nwant %s", got, want)
	}
	if !bytes.Equal(tx.Bytes(), raw) {
		t.Fatal("rebuild differs")
	}
	if got := tx.SeenBy(); len(got) != 2 {
		t.Errorf("SEEN-BY nodes %v (the quoted line must not count)", got)
	}
	ks := tx.Kludges()
	if ks[1].Name != "FLAGS" || string(ks[1].Value) != "DIR" {
		t.Errorf("FLAGS kludge without colon: %+v", ks[1])
	}
	if ks[2].Name != "PATH" || string(ks[2].Value) != "5083/85" {
		t.Errorf("PATH kludge: %+v", ks[2])
	}
}

func TestCRLFLines(t *testing.T) {
	raw := []byte("\x01MSGID: 2:5083/1 1\r\n line one\r\n line two\r\n--- ParToss\r * Origin: X (2:5083/1)\rSEEN-BY: 5083/1\r\x01PATH: 5083/1\r")
	tx := Parse(raw)
	if got := kinds(tx); got != "kludge,body,body,tearline,origin,seen-by,kludge" {
		t.Errorf("kinds %s", got)
	}
	if !bytes.Equal(tx.Bytes(), raw) {
		t.Error("rebuild differs")
	}
}

func TestEmptyAndUnterminated(t *testing.T) {
	for _, raw := range []string{"", "\r", "no final CR", "a\r\rb", "\r\r"} {
		tx := Parse([]byte(raw))
		if got := string(tx.Bytes()); got != raw {
			t.Errorf("Parse(%q).Bytes() = %q", raw, got)
		}
	}
}

func TestKludgeValues(t *testing.T) {
	tx := Parse(text("\x01CHARSET: koi8-r", "\x01TZUTC: -0530", "\x01REPLY: 2:5020/1042 abcdef01", "body"))
	if cs, lvl, ok := tx.Charset(); cs != "KOI8-R" || lvl != 0 || !ok {
		t.Errorf("charset %q %d %v", cs, lvl, ok)
	}
	if m, ok := tx.TZUTC(); m != -330 || !ok {
		t.Errorf("TZUTC %d %v", m, ok)
	}
	if r, ok := tx.Reply(); r != "2:5020/1042 abcdef01" || !ok {
		t.Errorf("reply %q", r)
	}
	for _, v := range []string{"0300", "+0300", "1400"} {
		if _, ok := Parse(text("\x01TZUTC: " + v)).TZUTC(); !ok {
			t.Errorf("TZUTC %q rejected", v)
		}
	}
	for _, v := range []string{"300", "1500", "03x0", "0360"} {
		if _, ok := Parse(text("\x01TZUTC: " + v)).TZUTC(); ok {
			t.Errorf("TZUTC %q accepted", v)
		}
	}
	if _, ok := Parse(text("body")).MsgID(); ok {
		t.Error("MSGID in a text without one")
	}
}

func TestOriginAddr(t *testing.T) {
	cases := map[string]string{
		" * Origin: Jazz Station (2:5083/85)":             "2:5083/85",
		" * Origin: Кузбасс (жемчужина) (2:5023/24.3636)": "2:5023/24.3636",
		" * Origin:  (2:5083/444)":                        "2:5083/444",
		" * Origin: with domain (2:5083/85.1@fidonet)  ":  "2:5083/85.1",
		" * Origin: no address":                           "",
		" * Origin: broken (5083/85)":                     "",
	}
	for line, want := range cases {
		a, ok := Parse(text(line)).OriginAddr()
		got := ""
		if ok {
			got = a.String()
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", line, got, want)
		}
	}
}

func TestParseNodes(t *testing.T) {
	n, bad := ParseNodes([]byte("5020/101 113 290 5083/85.1 444 x 7/ /9"))
	want := []Node2D{{5020, 101}, {5020, 113}, {5020, 290}, {5083, 85}, {5083, 444}}
	if len(n) != len(want) || bad != 3 {
		t.Fatalf("got %v, bad %d", n, bad)
	}
	for i := range want {
		if n[i] != want[i] {
			t.Errorf("%d: %v", i, n[i])
		}
	}
	if _, bad := ParseNodes([]byte("85 444")); bad != 2 {
		t.Error("bare nodes without a net accepted")
	}
}

func TestFormatNodesWraps(t *testing.T) {
	var nodes []Node2D
	for i := 1; i <= 40; i++ {
		nodes = append(nodes, Node2D{5020, uint16(i * 100)})
	}
	lines := FormatNodes("SEEN-BY: ", nodes, 30)
	for _, l := range lines {
		if len(l) > 30 || !bytes.HasPrefix(l, []byte("SEEN-BY: 5020/")) {
			t.Errorf("line %q", l)
		}
	}
	var back []Node2D
	for _, l := range lines {
		n, _ := ParseNodes(l[len("SEEN-BY: "):])
		back = append(back, n...)
	}
	if len(back) != 40 {
		t.Errorf("%d nodes after wrapping", len(back))
	}
}

// A message written locally has no SEEN-BY or PATH; exporting it adds them
// after the origin line.
func TestExportLocalMessage(t *testing.T) {
	tx := Parse(text("\x01MSGID: 2:5083/85 1", "Hello", "--- gossiped", " * Origin: Jazz Station (2:5083/85)"))
	tx.SetSeenBy([]Node2D{{5083, 444}, {5083, 85}, {5083, 444}, {5020, 1042}}, DefaultLineWidth)
	tx.AddPath(Node2D{5083, 85}, DefaultLineWidth)
	want := text("\x01MSGID: 2:5083/85 1", "Hello", "--- gossiped", " * Origin: Jazz Station (2:5083/85)",
		"SEEN-BY: 5020/1042 5083/85 444", "\x01PATH: 5083/85")
	if got := tx.Bytes(); !bytes.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestAddPath(t *testing.T) {
	tx := Parse(text(" * Origin: X (2:5083/444)", "SEEN-BY: 5083/444", "\x01PATH: 5020/1042 5083/444"))
	tx.AddPath(Node2D{5083, 444}, DefaultLineWidth) // already last: unchanged
	tx.AddPath(Node2D{5083, 85}, DefaultLineWidth)  // same net: node only
	tx.AddPath(Node2D{2, 1}, DefaultLineWidth)      // other net: net/node
	if p := tx.Lines[len(tx.Lines)-1].Raw; string(p) != "\x01PATH: 5020/1042 5083/444 85 2/1" {
		t.Fatalf("PATH line %q", p)
	}
	// A full line gets a second PATH line.
	tx = Parse(text("\x01PATH: " + strings.Repeat("5083/444 ", 7) + "5083/444"))
	tx.AddPath(Node2D{5083, 85}, 40)
	if len(tx.Lines) != 2 || string(tx.Lines[1].Raw) != "\x01PATH: 5083/85" {
		t.Fatalf("lines %q", tx.Bytes())
	}
	if got := tx.Path(); got[len(got)-1] != (Node2D{5083, 85}) {
		t.Errorf("path %v", got)
	}
}

func TestNetmailAddrs(t *testing.T) {
	tx := Parse(text("\x01INTL 2:5083/85 1:229/426", "\x01FMPT 7", "\x01TOPT 1", "Hi"))
	o, d, err := tx.NetmailAddrs(229, 426, 5083, 85, 2)
	if err != nil || o.String() != "1:229/426.7" || d.String() != "2:5083/85.1" {
		t.Fatalf("got %v -> %v, %v", o, d, err)
	}
	o, d, err = Parse(text("Hi")).NetmailAddrs(5083, 444, 5083, 85, 2)
	if err != nil || o.String() != "2:5083/444" || d.String() != "2:5083/85" {
		t.Fatalf("no INTL: %v -> %v, %v", o, d, err)
	}
	for _, bad := range []string{"\x01INTL 2:5083/85", "\x01INTL a b", "\x01FMPT x"} {
		if _, _, err := Parse(text(bad)).NetmailAddrs(1, 1, 1, 1, 2); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestAddVia(t *testing.T) {
	tx := Parse(text("\x01INTL 2:5083/85 2:5083/444", "Hi"))
	tx.AddVia("2:5083/444 @20261128.190405.UTC motoss 0.1")
	want := text("\x01INTL 2:5083/85 2:5083/444", "Hi", "\x01Via 2:5083/444 @20261128.190405.UTC motoss 0.1")
	if !bytes.Equal(tx.Bytes(), want) {
		t.Fatalf("got %q", tx.Bytes())
	}
	if ks := tx.Kludges(); ks[len(ks)-1].Name != "Via" {
		t.Errorf("Via kludge %+v", ks[len(ks)-1])
	}
}

// Parsing must never change a byte, whatever the input.
func FuzzParse(f *testing.F) {
	f.Add(text("\x01MSGID: 2:5083/85 1", "Hi", "SEEN-BY: 1/1", "--- x", " * Origin: X (2:5083/85)", "SEEN-BY: 5083/85", "\x01PATH: 5083/85"))
	f.Add([]byte("a\r\n\r\x01\r\r"))
	f.Fuzz(func(t *testing.T, b []byte) {
		tx := Parse(b)
		if !bytes.Equal(tx.Bytes(), b) {
			t.Fatalf("rebuild differs for %q", b)
		}
		tx.Kludges()
		tx.SeenBy()
		tx.Path()
		tx.OriginAddr()
		tx.Charset()
		tx.TZUTC()
		tx.NetmailAddrs(1, 1, 1, 1, 2)
		tx.SetSeenBy(tx.SeenBy(), DefaultLineWidth)
		tx.AddPath(Node2D{5083, 85}, DefaultLineWidth)
		if Parse(tx.Bytes()).Path()[len(Parse(tx.Bytes()).Path())-1] != (Node2D{5083, 85}) {
			t.Fatalf("PATH not extended: %q", tx.Bytes())
		}
	})
}
