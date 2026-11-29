package toss

import (
	"bytes"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"

	"github.com/uncleeugene/motoss/msgbase"
)

func TestPostEcho(t *testing.T) {
	e := newEnv(t, "pw444")
	e.ts.cfg.SystemName, e.ts.cfg.Sysop, e.ts.cfg.ProductName = "Jazz Station", "Eugene Erokhin", "motoss 0.1.0"
	// 2.5083.info is CP866: the text is converted.
	m, err := e.ts.Post(Post{Area: "2.5083.INFO", Subject: "Статистика", Text: "Hello\nПривет\n"})
	if err != nil {
		t.Fatal(err)
	}
	cp866 := func(s string) string { b, _ := charmap.CodePage866.NewEncoder().String(s); return b }
	if m.State != msgbase.LocalNew || string(m.From) != "Eugene Erokhin" || string(m.To) != "All" ||
		string(m.Subject) != cp866("Статистика") || m.Charset != "CP866" || m.OrigAddr != "2:5083/85" || *m.TZOffset != 0 {
		t.Errorf("message %+v", m)
	}
	want := "\x01MSGID: " + m.MsgID + "\r\x01TZUTC: 0000\r\x01PID: motoss 0.1.0\r\x01CHRS: CP866 2\r" +
		"Hello\r" + cp866("Привет") + "\r\r--- motoss 0.1.0\r * Origin: Jazz Station (2:5083/85)\r"
	if string(m.Text) != want {
		t.Errorf("text\n got %q\nwant %q", m.Text, want)
	}

	// The next export sends it to the area's links and counts it.
	st := e.run()
	if st.Exported != 1 || st.Areas["2.5083.info"].Local != 1 || st.Areas["2.5083.info"].Forwarded != 5 {
		t.Fatalf("stats %+v %+v", st, st.Areas["2.5083.info"])
	}
	msgs, _ := e.outbound(addr("2:5083/85.2"))
	if len(msgs) != 1 || !bytes.HasPrefix(msgs[0].msg.Text, []byte("AREA:2.5083.INFO\r\x01MSGID: ")) {
		t.Fatalf("sent %+v", msgs)
	}
	if st.Links["2:5083/85.2"].MessagesOut != 1 || st.Links["2:5083/85.2"].PacketsOut != 1 {
		t.Errorf("link stats %+v", st.Links["2:5083/85.2"])
	}
}

func TestPostCharsets(t *testing.T) {
	e := newEnv(t, "pw444")
	e.ts.cfg.Sysop = "Sysop"
	// No character set for the area: ASCII goes without CHRS, anything
	// else as UTF-8.
	m, err := e.ts.Post(Post{Area: "85.talks", Text: "plain"})
	if err != nil || bytes.Contains(m.Text, []byte("CHRS")) {
		t.Errorf("ascii: %v %q", err, m.Text)
	}
	m, err = e.ts.Post(Post{Area: "85.talks", Text: "Привет"})
	if err != nil || !bytes.Contains(m.Text, []byte("\x01CHRS: UTF-8 4\r")) || !bytes.Contains(m.Text, []byte("Привет")) {
		t.Errorf("utf-8: %v %q", err, m.Text)
	}
	// A CP866 area with text CP866 cannot hold: sent as UTF-8.
	m, err = e.ts.Post(Post{Area: "2.5083.info", Text: "Grüße 😀"})
	if err != nil || !bytes.Contains(m.Text, []byte("\x01CHRS: UTF-8 4\r")) || !bytes.Contains(m.Text, []byte("😀")) {
		t.Errorf("fallback: %v %q", err, m.Text)
	}
	// A long origin is cut to fit 79 characters, on a character boundary.
	m, err = e.ts.Post(Post{Area: "85.talks", Text: "x", Origin: strings.Repeat("Ж", 60)})
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(m.Text), "\r") {
		if strings.HasPrefix(l, " * Origin:") && (len(l) > 79 || !strings.HasSuffix(l, "(2:5083/85)")) {
			t.Errorf("origin line %q (%d bytes)", l, len(l))
		}
	}
}

func TestPostNetmail(t *testing.T) {
	e := newEnv(t, "pw444")
	e.ts.cfg.Sysop = "Eugene Erokhin"
	m, err := e.ts.Post(Post{Area: "netmail", To: "Point One", ToAddr: addr("2:5083/85.1"), Subject: "hello", Text: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if m.DestAddr != "2:5083/85.1" || m.Attr&0x0001 == 0 || !bytes.HasPrefix(m.Text, []byte("\x01INTL 2:5083/85 2:5083/85\r\x01TOPT 1\r\x01MSGID: ")) ||
		bytes.Contains(m.Text, []byte("Origin")) {
		t.Errorf("netmail %+v\n%q", m, m.Text)
	}
	st := e.run()
	msgs, _ := e.outbound(addr("2:5083/85.1"))
	if st.Exported != 1 || len(msgs) != 1 || string(msgs[0].msg.To) != "Point One" {
		t.Fatalf("exported %d, sent %+v", st.Exported, msgs)
	}
}

func TestPostErrors(t *testing.T) {
	e := newEnv(t, "pw444")
	for _, p := range []Post{
		{Area: "85.talks", Text: "no author"},
		{Area: "no.such", From: "X", Text: "x"},
		{Area: "NETMAIL", From: "X", To: "Bob", Text: "no address"},
	} {
		if _, err := e.ts.Post(p); err == nil {
			t.Errorf("%+v was posted", p)
		}
	}
}

func TestAreaAndLinkStats(t *testing.T) {
	e := newEnv(t, "pw444")
	e.packet(e.cfg.SecureInbound, "2:5083/444", "pw444",
		pm{area: "RU.HOME", from: "A", to: "All", subj: "1", text: echoText("2:5020/1 1", "one", "5020/1 5083/444", "5020/1 5083/444")},
		pm{area: "RU.HOME", from: "A", to: "All", subj: "1", text: echoText("2:5020/1 1", "one", "5020/1 5083/444", "5020/1 5083/444")},
		pm{area: "2.5083.INFO", from: "B", to: "All", subj: "2", text: echoText("2:5020/1 2", "two", "5020/1 5083/444", "5020/1 5083/444")},
	)
	st := e.run()
	home, info := st.Areas["ru.home"], st.Areas["2.5083.info"]
	if home == nil || info == nil || home.Received != 1 || home.Dupes != 1 || home.Forwarded != 1 || info.Received != 1 || info.Forwarded != 4 {
		t.Fatalf("areas %+v %+v", home, info)
	}
	up := st.Links["2:5083/444"]
	if st.Packets != 1 || st.BytesIn == 0 || up.PacketsIn != 1 || up.MessagesIn != 3 || up.BytesIn != st.BytesIn || up.MessagesOut != 0 {
		t.Errorf("packets %d, bytes %d, uplink %+v", st.Packets, st.BytesIn, up)
	}
	if p1 := st.Links["2:5083/85.1"]; p1.MessagesOut != 2 || p1.PacketsOut != 1 {
		t.Errorf("point 1 %+v", p1)
	}
	if st.Empty() || (&Stats{}).Empty() == false {
		t.Error("Empty is wrong")
	}
}
