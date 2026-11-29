package toss

import (
	"bytes"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/uncleeugene/motoss/ftn"
	"github.com/uncleeugene/motoss/msgtext"
)

func afixRequest(pw string, lines ...string) pm {
	return pm{from: "Uncle Eugene", to: "AreaFix", subj: pw,
		text: "\x01MSGID: 2:5083/85.1 aaaa0001\r" + strings.Join(lines, "\r") + "\r--- GoldED+\r",
		orig: "2:5083/85.1", dest: "2:5083/85"}
}

func TestAreafix(t *testing.T) {
	e := newEnv(t, "pw444")
	e.ts.cfg.area("ru.home").Description = "Дом и семья"
	var saved []Change
	e.ts.OnChange = func(c []Change) error { saved = append(saved, c...); return nil }

	// The point unsubscribes from 85.TALKS, subscribes back, asks for an
	// area that does not exist, and asks for the list.
	e.packet(e.cfg.SecureInbound, "2:5083/85.1", "pt1",
		afixRequest("PT1", "-85.talks", "+85.TALKS", "+su.nosuch", "%LIST"))
	st := e.run()
	if st.Areafix != 1 || st.Stored != 0 {
		t.Fatalf("stats %+v (requests are not stored by default)", st)
	}
	if len(saved) != 2 || !saved[0].Unsubscribe || !saved[1].Subscribe || saved[1].Tag != "85.talks" {
		t.Fatalf("saved changes %+v", saved)
	}
	msgs, files := e.outbound(addr("2:5083/85.1"))
	if strings.Join(files, ",") != "00000001.hut" || len(msgs) != 2 {
		t.Fatalf("replies: %d in %v", len(msgs), files)
	}
	nc, list := msgs[0].msg, msgs[1].msg
	if string(nc.Subject) != "Areafix reply: node change request" || string(nc.To) != "Uncle Eugene" || string(nc.From) != "Areafix robot" {
		t.Errorf("reply header: %q to %q from %q", nc.Subject, nc.To, nc.From)
	}
	tx := msgtext.Parse(nc.Text)
	if r, _ := tx.Reply(); r != "2:5083/85.1 aaaa0001" {
		t.Errorf("REPLY kludge %q", r)
	}
	o, d, _ := tx.NetmailAddrs(nc.OrigNet, nc.OrigNode, nc.DestNet, nc.DestNode, 2)
	if o.String() != "2:5083/85" || d.String() != "2:5083/85.1" {
		t.Errorf("reply addressed %s -> %s", o, d)
	}
	for _, want := range []string{"85.TALKS", "unlinked", "added", "SU.NOSUCH", "not found"} {
		if !bytes.Contains(nc.Text, []byte(want)) {
			t.Errorf("node change reply lacks %q:\n%s", want, nc.Text)
		}
	}
	// The list carries a Cyrillic description: encoded in CP866 and named.
	if cs, _, _ := msgtext.Parse(list.Text).Charset(); cs != "CP866" || !bytes.Contains(list.Text, []byte{0x84, 0xAE, 0xAC}) {
		t.Errorf("list charset %q:\n%q", cs, list.Text)
	}

	// A new area the point is not linked to: once it subscribes, the next
	// echomail in the area reaches it.
	e.ts.cfg.Areas = append(e.ts.cfg.Areas, Area{Tag: "su.general", Kind: "echo", Links: []ftn.Addr{addr("2:5083/444")}, DupeCheck: DupeMove, DupeHistory: 14})
	e.ts.areaIDs = nil
	if err := e.ts.syncAreas(); err != nil {
		t.Fatal(err)
	}
	e.packet(e.cfg.SecureInbound, "2:5083/85.1", "pt1", afixRequest("pt1", "+SU.GENERAL"))
	e.run()
	e.packet(e.cfg.SecureInbound, "2:5083/444", "pw444",
		pm{area: "SU.GENERAL", from: "A", to: "All", subj: "s", text: echoText("2:5083/444 77", "hi", "5083/444", "5083/444")})
	if st := e.run(); st.Forwarded != 1 {
		t.Errorf("echomail after subscribing: forwarded %d", st.Forwarded)
	}
}

func TestAreafixSecurity(t *testing.T) {
	e := newEnv(t, "pw444")
	changed := false
	e.ts.OnChange = func([]Change) error { changed = true; return nil }

	e.packet(e.cfg.SecureInbound, "2:5083/85.1", "pt1", afixRequest("wrong", "-85.talks"))
	e.run()
	msgs, _ := e.outbound(addr("2:5083/85.1"))
	if changed || len(msgs) != 1 || string(msgs[0].msg.Subject) != "Areafix reply: security violation" || !bytes.Contains(msgs[0].msg.Text, []byte("password error")) {
		t.Fatalf("wrong password: changed=%v replies=%d", changed, len(msgs))
	}
	if !e.ts.cfg.area("85.talks").subscribed(addr("2:5083/85.1")) {
		t.Error("subscription changed despite the wrong password")
	}

	// A message claiming to be from point 2 inside a packet from point 1.
	spoof := afixRequest("pt2", "-85.talks")
	spoof.orig = "2:5083/85.2"
	e.packet(e.cfg.SecureInbound, "2:5083/85.1", "pt1", spoof)
	e.run()
	if changed {
		t.Error("spoofed request accepted")
	}

	// Areafix password separate from the packet password.
	e.ts.cfg.link(addr("2:5083/85.1")).AreafixPassword = "AFIX"
	e.packet(e.cfg.SecureInbound, "2:5083/85.1", "pt1", afixRequest("pt1", "-85.talks"))
	e.run()
	if changed {
		t.Error("packet password accepted where the areafix password is set")
	}
	e.packet(e.cfg.SecureInbound, "2:5083/85.1", "pt1", afixRequest("afix", "-85.talks"))
	e.run()
	if !changed {
		t.Error("right areafix password refused")
	}
}

func TestRescan(t *testing.T) {
	e := newEnv(t, "pw444")
	for i := 1; i <= 5; i++ {
		e.packet(e.cfg.SecureInbound, "2:5083/444", "pw444",
			pm{area: "RU.HOME", from: "A", to: "All", subj: "m" + strconv.Itoa(i), text: echoText("2:5083/444 "+strconv.Itoa(i), "hi", "5020/1042 5083/444", "5020/1042 5083/444")})
	}
	e.run()
	pw2 := "pt2"
	countRU := func(a string) (n int, msgs []outMsg) {
		all, _ := e.outbound(addr(a))
		for _, m := range all {
			if tag, _, ok := m.msg.SplitArea(); ok && tag == "RU.HOME" {
				msgs = append(msgs, m)
			}
		}
		return len(msgs), msgs
	}
	if n, _ := countRU("2:5083/85.2"); n != 0 {
		t.Fatalf("point 2 is not subscribed but has %d", n)
	}

	// Subscribe and rescan the newest 2.
	e.packet(e.cfg.SecureInbound, "2:5083/85.2", pw2, pm{from: "P2", to: "AreaFix", subj: pw2,
		text: "+RU.HOME /R=2\r--- x\r", orig: "2:5083/85.2", dest: "2:5083/85"})
	e.run()
	n, msgs := countRU("2:5083/85.2")
	if n != 2 || string(msgs[0].msg.Subject) != "m4" || string(msgs[1].msg.Subject) != "m5" {
		t.Fatalf("rescan /R=2: %d messages", n)
	}
	_, text, _ := msgs[0].msg.SplitArea()
	if !bytes.HasPrefix(text, []byte("\x01RESCANNED 2:5083/85\r\x01MSGID: 2:5083/444 4\r")) {
		t.Errorf("RESCANNED kludge must follow the AREA line:\n%q", text)
	}
	tx := msgtext.Parse(text)
	if p := tx.Path(); p[len(p)-1].String() != "5083/85" {
		t.Errorf("PATH %v", p)
	}
	if !seenOf(t, msgs[0].msg)["5083/85"] {
		t.Error("SEEN-BY lacks us")
	}
	reply, _ := e.outbound(addr("2:5083/85.2"))
	found := false
	for _, m := range reply {
		if !m.echo && bytes.Contains(m.msg.Text, []byte("rescanned 2 mails")) && bytes.Contains(m.msg.Text, []byte("added")) {
			found = true
		}
	}
	if !found {
		t.Error("no reply reporting the rescan")
	}

	// %RESCAN without a count sends all 5 again; by days counts from arrival.
	e.packet(e.cfg.SecureInbound, "2:5083/85.2", pw2, pm{from: "P2", to: "AreaFix", subj: pw2,
		text: "%RESCAN RU.HOME\r", orig: "2:5083/85.2", dest: "2:5083/85"})
	e.run()
	if n, _ := countRU("2:5083/85.2"); n != 2+5 {
		t.Errorf("after %%RESCAN: %d", n)
	}
	e.ts.Now = func() time.Time { return friday.AddDate(0, 0, 3) }
	for _, c := range []struct {
		cmd  string
		want int
	}{{"%RESCAN RU.HOME 2 D", 0}, {"%RESCAN RU.HOME 5D", 5}} {
		before, _ := countRU("2:5083/85.2")
		e.packet(e.cfg.SecureInbound, "2:5083/85.2", pw2, pm{from: "P2", to: "AreaFix", subj: pw2,
			text: c.cmd + "\r", orig: "2:5083/85.2", dest: "2:5083/85"})
		e.run()
		after, _ := countRU("2:5083/85.2")
		if after-before != c.want {
			t.Errorf("%s: %d messages, want %d", c.cmd, after-before, c.want)
		}
	}

	// The uplink is in SEEN-BY of every message, but asked for them.
	e.packet(e.cfg.SecureInbound, "2:5083/444", "pw444", pm{from: "Sysop", to: "AreaFix", subj: "pw444",
		text: "%RESCAN RU.HOME 1\r", orig: "2:5083/444", dest: "2:5083/85"})
	e.run()
	if n, _ := countRU("2:5083/444"); n != 1 {
		t.Errorf("rescan to the uplink: %d", n)
	}
}
