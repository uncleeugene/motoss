package toss

import (
	"bytes"
	"strings"
	"testing"

	"uncleeugene.kz/motoss/ftn"
	"uncleeugene.kz/motoss/msgtext"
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
