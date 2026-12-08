package toss

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/uncleeugene/motoss/bso"
	"github.com/uncleeugene/motoss/bundle"
	"github.com/uncleeugene/motoss/ftn"
	"github.com/uncleeugene/motoss/msgbase"
	"github.com/uncleeugene/motoss/msgbase/sqlitebase"
	"github.com/uncleeugene/motoss/msgtext"
	"github.com/uncleeugene/motoss/pkt"
)

func addr(s string) ftn.Addr {
	a, err := ftn.ParseAddr(s)
	if err != nil {
		panic(err)
	}
	return a
}

func addrs(ss ...string) []ftn.Addr {
	var out []ftn.Addr
	for _, s := range ss {
		out = append(out, addr(s))
	}
	return out
}

var friday = time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

type env struct {
	t    *testing.T
	dir  string
	cfg  Config
	base *sqlitebase.Base
	ts   *Tosser
}

// newEnv mirrors the hpt setup this tosser replaces: node 2:5083/85 with
// two uplinks and three points.
func newEnv(t *testing.T, pw444 string) *env {
	t.Helper()
	dir := t.TempDir()
	e := &env{t: t, dir: dir}
	e.cfg = Config{
		Addresses:       addrs("2:5083/85"),
		SecureInbound:   filepath.Join(dir, "inbound"),
		InsecureInbound: filepath.Join(dir, "inbound", "unprotected"),
		TempInbound:     filepath.Join(dir, "inbound", "temp"),
		Outbound:        filepath.Join(dir, "outbound", "outbound"),
		TempOutbound:    filepath.Join(dir, "outbound", "temp"),
		NetmailArea:     "NETMAIL", BadArea: "BAD", DupeArea: "DUPE",
		CarbonTo: []string{"Eugene Erokhin"}, CarbonArea: "1.MY.MAIL",
		Links: []Link{
			{Addr: addr("2:5083/1"), Password: "pw1", AllowEmptyPktPwd: true, AutoCreate: true},
			{Addr: addr("2:5083/444"), Password: pw444, AutoCreate: true, AutoCreateArea: Area{Group: "FIDO", Charset: "CP866"}},
			{Addr: addr("2:5083/85.1"), Password: "pt1", EchoFlavor: bso.Hold, NetFlavor: bso.Hold},
			{Addr: addr("2:5083/85.2"), Password: "pt2", EchoFlavor: bso.Hold, NetFlavor: bso.Hold},
			{Addr: addr("2:5083/85.100"), Password: "pt100", EchoFlavor: bso.Hold, NetFlavor: bso.Hold},
		},
		Areas: []Area{
			{Tag: "2.5083.info", Group: "FIDO", Charset: "CP866", Links: addrs("2:5083/444", "2:5083/1", "2:5083/85.2", "2:5083/85.1", "2:5083/85.100")},
			{Tag: "ru.home", Group: "FIDO", Links: addrs("2:5083/444", "2:5083/85.1")},
			{Tag: "85.talks", Group: "FIDO", Links: addrs("2:5083/85.2", "2:5083/85.1", "2:5083/85.100")},
			{Tag: "1.my.mail", Kind: msgbase.Local},
		},
		// As in links.cfg: every point has its own route, which takes
		// precedence over the default route.
		Routes: []Route{
			{Flavor: bso.Hold, Via: addr("2:5083/85.1"), Patterns: []string{"2:5083/85.1"}},
			{Flavor: bso.Hold, Via: addr("2:5083/85.2"), Patterns: []string{"2:5083/85.2"}},
			{Flavor: bso.Hold, Via: addr("2:5083/85.100"), Patterns: []string{"2:5083/85.100"}},
			{Flavor: bso.Direct, Via: addr("2:5083/1"), Patterns: []string{"2:5083/1.*"}},
			{Flavor: bso.Normal, Via: addr("2:5083/444"), Patterns: []string{"*"}},
		},
	}
	for _, d := range []string{e.cfg.SecureInbound, e.cfg.InsecureInbound} {
		os.MkdirAll(d, 0o755)
	}
	b, err := sqlitebase.Open(filepath.Join(dir, "msgbase.sqlite"), sqlitebase.Options{Create: true, SystemAddress: "2:5083/85"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	e.base = b
	e.ts, err = New(e.cfg, b)
	if err != nil {
		t.Fatal(err)
	}
	e.ts.Now = func() time.Time { return friday }
	return e
}

func (e *env) run() *Stats {
	e.t.Helper()
	st, err := e.ts.Run()
	if err != nil {
		e.t.Fatal(err)
	}
	return st
}

func (e *env) count(tag string) int {
	e.t.Helper()
	a, err := e.base.Area(tag)
	if err != nil {
		e.t.Fatalf("area %s: %v", tag, err)
	}
	n, _ := e.base.Count(a.ID)
	return n
}

func (e *env) messages(tag string) []msgbase.Message {
	e.t.Helper()
	a, _ := e.base.Area(tag)
	ids, _ := e.base.IDs(a.ID)
	var out []msgbase.Message
	for _, id := range ids {
		m, _ := e.base.Get(id)
		out = append(out, *m)
	}
	return out
}

// outboundMessages reads every echomail bundle and netmail packet in the
// outbound for a system.
type outMsg struct {
	header pkt.Header
	msg    *pkt.Message
	echo   bool
}

func (e *env) outbound(a ftn.Addr) (msgs []outMsg, flows []string) {
	e.t.Helper()
	ob := bso.Outbound{Root: e.cfg.Outbound, DefaultZone: 2}
	for _, f := range []bso.Flavor{bso.Normal, bso.Hold, bso.Crash, bso.Direct} {
		fp := ob.FlowPath(a, f)
		entries, err := bso.FlowEntries(fp)
		if err == nil {
			flows = append(flows, filepath.Base(fp))
		}
		for _, b := range entries {
			if !bundle.IsBundleName(filepath.Base(b)) {
				continue // a file of a file echo, or its TIC
			}
			zr, err := zip.OpenReader(b)
			if err != nil {
				e.t.Fatalf("bundle %s: %v", b, err)
			}
			for _, f := range zr.File {
				rc, _ := f.Open()
				data, _ := io.ReadAll(rc)
				rc.Close()
				for _, m := range readPkt(e.t, data) {
					msgs = append(msgs, outMsg{m.header, m.msg, true})
				}
			}
			zr.Close()
		}
		if data, err := os.ReadFile(ob.NetmailPath(a, f)); err == nil {
			flows = append(flows, filepath.Base(ob.NetmailPath(a, f)))
			for _, m := range readPkt(e.t, data) {
				msgs = append(msgs, outMsg{m.header, m.msg, false})
			}
		}
	}
	return msgs, flows
}

type pktMsg struct {
	header pkt.Header
	msg    *pkt.Message
}

func readPkt(t *testing.T, data []byte) []pktMsg {
	t.Helper()
	r, err := pkt.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var out []pktMsg
	for {
		m, err := r.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, pktMsg{r.Header, m})
	}
}

// realBundles copies the sample bundles into dir and returns the
// password the 2:5083/444 packets carry (read, never printed).
func realBundles(t *testing.T, dir string) string {
	t.Helper()
	bundles, _ := filepath.Glob("../pieces/*")
	pw := ""
	n := 0
	for _, b := range bundles {
		if !bundle.IsBundleName(b) {
			continue
		}
		data, _ := os.ReadFile(b)
		os.WriteFile(filepath.Join(dir, filepath.Base(b)), data, 0o644)
		n++
		zr, _ := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		for _, f := range zr.File {
			rc, _ := f.Open()
			hdr := make([]byte, pkt.HeaderSize)
			io.ReadFull(rc, hdr)
			rc.Close()
			if h, err := pkt.ParseHeader(hdr); err == nil && h.Orig().String() == "2:5083/444" {
				pw = h.PasswordString()
			}
		}
	}
	if n == 0 {
		t.Skip("no sample bundles in ../pieces")
	}
	return pw
}

func TestTossRealBundles(t *testing.T) {
	probe := t.TempDir()
	pw := realBundles(t, probe)
	e := newEnv(t, pw)
	realBundles(t, e.cfg.SecureInbound)

	st := e.run()
	if st.Packets != 6 || st.Echomail != 14 || st.Stored != 14 || st.Bad != 0 || st.Dupes != 0 || len(st.Rejected) != 0 {
		t.Fatalf("stats %+v", st)
	}
	if e.count("2.5083.INFO") != 7 || e.count("RU.HOME") != 7 {
		t.Errorf("stored %d / %d", e.count("2.5083.INFO"), e.count("RU.HOME"))
	}
	// 2.5083.INFO goes to the three points (the uplinks are in SEEN-BY or
	// are the source); RU.HOME to point 1 only.
	if st.Forwarded != 7*3+7 {
		t.Errorf("forwarded %d, want 28", st.Forwarded)
	}
	if left, _ := os.ReadDir(e.cfg.SecureInbound); len(onlyFiles(left)) != 0 {
		t.Errorf("inbound not emptied: %v", names(left))
	}

	// Stored messages are byte-identical to what came in (spec principle 1).
	for _, m := range e.messages("RU.HOME") {
		if m.FromLink != "2:5083/444" || m.Charset != "CP866" || !bytes.HasSuffix(m.Text, []byte("\x01PATH: 5023/24 5020/715 1042 5083/444\r")) && !bytes.Contains(m.Text, []byte("5083/444\r")) {
			t.Errorf("stored message changed: link %q charset %q", m.FromLink, m.Charset)
		}
	}

	p1, flows := e.outbound(addr("2:5083/85.1"))
	if len(p1) != 14 || strings.Join(flows, ",") != "00000001.hlo" {
		t.Fatalf("point 1: %d messages, flow files %v", len(p1), flows)
	}
	for _, om := range p1 {
		h := om.header
		if h.Orig().String() != "2:5083/85" || h.Dest().String() != "2:5083/85.1" || h.PasswordString() != "pt1" {
			t.Fatalf("packet header %s -> %s", h.Orig(), h.Dest())
		}
		tag, text, ok := om.msg.SplitArea()
		if !ok || (tag != "2.5083.INFO" && tag != "RU.HOME") {
			t.Fatalf("area %q", tag)
		}
		tx := msgtext.Parse(text)
		path := tx.Path()
		if path[len(path)-1] != (msgtext.Node2D{Net: 5083, Node: 85}) {
			t.Errorf("PATH does not end with us: %v", path)
		}
		seen := map[msgtext.Node2D]bool{}
		for _, n := range tx.SeenBy() {
			seen[n] = true
		}
		if !seen[msgtext.Node2D{Net: 5083, Node: 85}] {
			t.Error("SEEN-BY lacks us")
		}
		if err := om.msg.Validate(); err != nil {
			t.Errorf("forwarded message: %v", err)
		}
	}
	if p2, _ := e.outbound(addr("2:5083/85.2")); len(p2) != 7 {
		t.Errorf("point 2 got %d messages, want 7 (2.5083.INFO only)", len(p2))
	}
	for _, uplink := range []string{"2:5083/1", "2:5083/444"} {
		if m, _ := e.outbound(addr(uplink)); len(m) != 0 {
			t.Errorf("%s got %d messages back", uplink, len(m))
		}
	}

	// The same mail again: every message is a duplicate, moved to DUPE,
	// and nothing is forwarded.
	realBundles(t, e.cfg.SecureInbound)
	st = e.run()
	if st.Dupes != 14 || st.Stored != 0 || st.Forwarded != 0 || e.count("DUPE") != 14 {
		t.Fatalf("second run %+v, dupe area %d", st, e.count("DUPE"))
	}
	if d := e.messages("DUPE")[0]; d.OrigArea == "" || !strings.HasPrefix(d.Reason, "duplicate") {
		t.Errorf("dupe row %q %q", d.OrigArea, d.Reason)
	}
}

func onlyFiles(entries []os.DirEntry) []os.DirEntry {
	var out []os.DirEntry
	for _, e := range entries {
		if !e.IsDir() {
			out = append(out, e)
		}
	}
	return out
}

func names(entries []os.DirEntry) []string {
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// ---- synthetic packets -----------------------------------------------------

type pm struct {
	area, from, to, subj, text string
	orig, dest                 string // netmail addresses for INTL
}

func echoText(id, body string, seen string, path string) string {
	return "\x01MSGID: " + id + "\r" + body + "\r--- test\r * Origin: test (2:5083/444)\rSEEN-BY: " + seen + "\r\x01PATH: " + path + "\r"
}

func (e *env) packet(dir, from, pw string, msgs ...pm) string {
	e.t.Helper()
	h, _ := pkt.NewHeader(addr(from), addr("2:5083/85"), friday, pw, 0, 0, 0)
	path := filepath.Join(dir, strings.ReplaceAll(from, "/", "_")+"_"+time.Now().Format("150405.000000000")+".pkt")
	f, _ := os.Create(path)
	w, _ := pkt.NewWriter(f, &h)
	for _, m := range msgs {
		text := m.text
		if m.area != "" {
			text = "AREA:" + m.area + "\r" + text
		}
		o, d := addr(from), addr("2:5083/85")
		if m.orig != "" {
			o, d = addr(m.orig), addr(m.dest)
			text = "\x01INTL " + ftn.Addr{Zone: d.Zone, Net: d.Net, Node: d.Node}.String() + " " + ftn.Addr{Zone: o.Zone, Net: o.Net, Node: o.Node}.String() + "\r" +
				pointKludges(o, d) + text
		}
		w.Write(&pkt.Message{OrigNet: o.Net, OrigNode: o.Node, DestNet: d.Net, DestNode: d.Node,
			DateTime: []byte("27 Nov 26  12:00:00"), From: []byte(m.from), To: []byte(m.to), Subject: []byte(m.subj), Text: []byte(text)})
	}
	w.Close()
	f.Close()
	return path
}

func pointKludges(o, d ftn.Addr) string {
	s := ""
	if o.Point != 0 {
		s += "\x01FMPT " + itoa(o.Point) + "\r"
	}
	if d.Point != 0 {
		s += "\x01TOPT " + itoa(d.Point) + "\r"
	}
	return s
}

func itoa(n uint16) string { return strconv.Itoa(int(n)) }

func TestSecurity(t *testing.T) {
	e := newEnv(t, "pw444")
	msg := pm{area: "RU.HOME", from: "A", to: "All", subj: "s", text: echoText("2:5083/444 1", "hi", "5083/444", "5083/444")}

	// Wrong password: the packet is set aside, nothing stored.
	p := e.packet(e.cfg.SecureInbound, "2:5083/444", "WRONG", msg)
	st := e.run()
	if len(st.Rejected) != 1 || e.count("RU.HOME") != 0 || e.count("BAD") != 0 {
		t.Fatalf("wrong password: %+v", st)
	}
	if _, err := os.Stat(p + ".sec"); err != nil {
		t.Error("packet not renamed .sec")
	}

	// Echomail through the insecure inbound goes to BAD.
	e.packet(e.cfg.InsecureInbound, "2:5083/444", "pw444", msg)
	st = e.run()
	if st.Bad != 1 || e.count("BAD") != 1 || e.count("RU.HOME") != 0 {
		t.Fatalf("insecure echomail: %+v", st)
	}
	if b := e.messages("BAD")[0]; b.OrigArea != "RU.HOME" || !strings.Contains(b.Reason, "insecure") {
		t.Errorf("bad row %q %q", b.OrigArea, b.Reason)
	}

	// Empty packet password: accepted from 2:5083/1 (allowed in the secure
	// inbound), refused from 2:5083/444.
	m1 := msg
	m1.text = echoText("2:5083/1 9", "hi", "5083/1", "5083/1")
	m1.area = "2.5083.INFO"
	e.packet(e.cfg.SecureInbound, "2:5083/1", "", m1)
	e.packet(e.cfg.SecureInbound, "2:5083/444", "", msg)
	st = e.run()
	if e.count("2.5083.INFO") != 1 || len(st.Rejected) != 1 {
		t.Fatalf("empty passwords: %+v", st)
	}

	// A subscriber may only post to areas it is subscribed to.
	notSub := pm{area: "85.TALKS", from: "A", to: "All", subj: "s", text: echoText("2:5083/444 2", "hi", "5083/444", "5083/444")}
	e.packet(e.cfg.SecureInbound, "2:5083/444", "pw444", notSub)
	e.run()
	if e.count("85.TALKS") != 0 || !strings.Contains(e.messages("BAD")[1].Reason, "not subscribed") {
		t.Error("post from a link not subscribed to the area accepted")
	}

	// A damaged packet: set aside, nothing from it stored.
	good := e.packet(t.TempDir(), "2:5083/444", "pw444", msg, msg)
	data, _ := os.ReadFile(good)
	bad := filepath.Join(e.cfg.SecureInbound, "damaged.pkt")
	os.WriteFile(bad, data[:len(data)-40], 0o644)
	st = e.run()
	if _, err := os.Stat(bad + ".bad"); err != nil || e.count("RU.HOME") != 0 {
		t.Errorf("damaged packet: %+v", st)
	}
}

func TestAutoCreate(t *testing.T) {
	e := newEnv(t, "pw444")
	e.packet(e.cfg.SecureInbound, "2:5083/444", "pw444",
		pm{area: "SU.NEW", from: "A", to: "All", subj: "s", text: echoText("2:5083/444 1", "hi", "5083/444", "5083/444")})
	st := e.run()
	if strings.Join(st.AutoCreated, ",") != "SU.NEW" || e.count("SU.NEW") != 1 {
		t.Fatalf("autocreate: %+v", st)
	}
	if a, _ := e.base.Area("su.new"); a.Group != "FIDO" || a.DefaultCharset != "CP866" {
		t.Errorf("template not applied: %+v", a)
	}
	// The points are not subscribed to the new area, so nothing is sent.
	if st.Forwarded != 0 {
		t.Errorf("forwarded %d", st.Forwarded)
	}
	// Points have no autocreate: unknown areas from them go to BAD.
	e.packet(e.cfg.SecureInbound, "2:5083/85.1", "pt1",
		pm{area: "SU.OTHER", from: "A", to: "All", subj: "s", text: echoText("2:5083/85.1 1", "hi", "5083/85", "5083/85")})
	if st := e.run(); st.Bad != 1 || !strings.Contains(e.messages("BAD")[0].Reason, "unknown area") {
		t.Errorf("unknown area from a point: %+v", st)
	}
}

func TestNetmail(t *testing.T) {
	e := newEnv(t, "pw444")
	e.packet(e.cfg.SecureInbound, "2:5083/444", "pw444",
		pm{from: "Ward", to: "Eugene", subj: "for us", text: "\x01MSGID: 1:1/1 1\rhi\r", orig: "1:229/426", dest: "2:5083/85"},
		pm{from: "Ward", to: "Point", subj: "for a point", text: "\x01MSGID: 1:1/1 2\rhi\r", orig: "1:229/426", dest: "2:5083/85.1"},
	)
	e.packet(e.cfg.SecureInbound, "2:5083/85.2", "pt2",
		pm{from: "Me", to: "Sysop", subj: "onwards", text: "\x01MSGID: 2:5083/85.2 3\rhi\r", orig: "2:5083/85.2", dest: "2:5020/1042"},
	)
	e.packet(e.cfg.InsecureInbound, "2:9999/1", "",
		pm{from: "X", to: "Y", subj: "relay?", text: "hi\r", orig: "2:9999/1", dest: "2:5020/1042"},
	)
	st := e.run()
	if st.Netmail != 4 || st.Stored != 1 || st.Routed != 2 || st.Bad != 1 {
		t.Fatalf("stats %+v", st)
	}
	nm := e.messages("NETMAIL")
	if len(nm) != 1 || nm[0].DestAddr != "2:5083/85" || nm[0].OrigAddr != "1:229/426" {
		t.Fatalf("netmail area %+v", nm)
	}
	if !strings.Contains(e.messages("BAD")[0].Reason, "not relayed") {
		t.Error("netmail from a stranger relayed")
	}

	// To our point: straight to it, hold flavor, with our Via line.
	p1, files := e.outbound(addr("2:5083/85.1"))
	if len(p1) != 1 || strings.Join(files, ",") != "00000001.hut" {
		t.Fatalf("point 1: %d messages in %v", len(p1), files)
	}
	if !bytes.Contains(p1[0].msg.Text, []byte("\x01Via 2:5083/85 @20261127.120000.UTC motoss")) || !bytes.Contains(p1[0].msg.Text, []byte("\x01TOPT 1")) {
		t.Errorf("forwarded text %q", p1[0].msg.Text)
	}
	if p1[0].header.Dest().String() != "2:5083/85.1" {
		t.Errorf("packet to %s", p1[0].header.Dest())
	}
	// Onwards: by the default route via 2:5083/444, normal flavor.
	up, files := e.outbound(addr("2:5083/444"))
	if len(up) != 1 || strings.Join(files, ",") != "13db01bc.out" || up[0].msg.DestNode != 1042 {
		t.Fatalf("uplink: %d in %v", len(up), files)
	}
}

func TestExportLocal(t *testing.T) {
	e := newEnv(t, "pw444")
	talks, _ := e.base.Area("85.TALKS")
	netmail, _ := e.base.Area("NETMAIL")
	off := 300
	local := []msgbase.Message{
		{AreaID: talks.ID, From: []byte("Eugene Erokhin"), To: []byte("All"), Subject: []byte("Hi points"),
			Text:  []byte("\x01MSGID: 2:5083/85 1\rHello\r--- gossiped\r * Origin: Jazz Station (2:5083/85)\r"),
			MsgID: "2:5083/85 1", State: msgbase.LocalNew, WrittenAt: friday, TZOffset: &off, Attr: 0x100},
		{AreaID: netmail.ID, From: []byte("Eugene Erokhin"), To: []byte("Sysop"), Subject: []byte("Hi"),
			Text: []byte("\x01INTL 2:5020/1042 2:5083/85\r\x01MSGID: 2:5083/85 2\rHello\r"), OrigAddr: "2:5083/85", DestAddr: "2:5020/1042",
			MsgID: "2:5083/85 2", State: msgbase.LocalNew, WrittenAt: friday, Attr: 0x101},
	}
	for i := range local {
		if err := e.base.Add(&local[i]); err != nil {
			t.Fatal(err)
		}
	}
	st := e.run()
	if st.Exported != 2 || st.Forwarded != 3 {
		t.Fatalf("stats %+v", st)
	}
	if p, _ := e.base.Pending(); len(p) != 0 {
		t.Error("still pending")
	}
	for _, pt := range []string{"2:5083/85.1", "2:5083/85.2", "2:5083/85.100"} {
		msgs, _ := e.outbound(addr(pt))
		if len(msgs) != 1 {
			t.Fatalf("%s got %d", pt, len(msgs))
		}
		tx := msgtext.Parse(msgs[0].msg.Text)
		want := "SEEN-BY: 5083/85\r\x01PATH: 5083/85\r"
		if !bytes.HasSuffix(msgs[0].msg.Text, []byte(want)) || len(tx.Path()) != 1 {
			t.Errorf("%s: text %q", pt, msgs[0].msg.Text)
		}
		if string(msgs[0].msg.DateTime) != "27 Nov 26  17:00:00" {
			t.Errorf("date %q (12:00 UTC at UTC+5)", msgs[0].msg.DateTime)
		}
	}
	up, _ := e.outbound(addr("2:5083/444"))
	if len(up) != 1 || !bytes.Contains(up[0].msg.Text, []byte("\x01Via 2:5083/85")) {
		t.Fatalf("local netmail via uplink: %+v", up)
	}
	// Exported messages stay in the base, marked as such.
	if m := e.messages("85.TALKS")[0]; m.State != msgbase.Exported {
		t.Errorf("state %s", m.State)
	}
}

// Netmail written here to one of this system's own addresses has
// arrived: the catch-all route must not send it to the uplink. A point
// of ours is not ours, and is routed as usual.
func TestExportNetmailToSelf(t *testing.T) {
	e := newEnv(t, "pw444")
	netmail, _ := e.base.Area("NETMAIL")
	note := func(id, to string) msgbase.Message {
		return msgbase.Message{AreaID: netmail.ID, From: []byte("Eugene Erokhin"), To: []byte("Eugene Erokhin"), Subject: []byte("Note"),
			Text: []byte("\x01MSGID: 2:5083/85 " + id + "\rRemember\r"), OrigAddr: "2:5083/85", DestAddr: to,
			MsgID: "2:5083/85 " + id, State: msgbase.LocalNew, WrittenAt: friday, Attr: 0x101}
	}
	local := []msgbase.Message{note("1", "2:5083/85"), note("2", "2:5083/85.100")}
	for i := range local {
		if err := e.base.Add(&local[i]); err != nil {
			t.Fatal(err)
		}
	}
	st := e.run()
	if st.Delivered != 1 || st.Exported != 1 {
		t.Fatalf("stats %+v", st)
	}
	if p, _ := e.base.Pending(); len(p) != 0 {
		t.Error("still pending")
	}
	if up, _ := e.outbound(addr("2:5083/444")); len(up) != 0 {
		t.Errorf("sent to the uplink: %d", len(up))
	}
	if pt, _ := e.outbound(addr("2:5083/85.100")); len(pt) != 1 {
		t.Errorf("the point got %d", len(pt))
	}
	m, err := e.base.Get(local[0].ID)
	if err != nil || m.State != msgbase.Exported || m.AreaID != netmail.ID {
		t.Errorf("kept: %+v %v", m, err)
	}
}

func TestCarbonCopy(t *testing.T) {
	e := newEnv(t, "pw444")
	e.packet(e.cfg.SecureInbound, "2:5083/444", "pw444",
		pm{area: "RU.HOME", from: "A", to: "Eugene Erokhin", subj: "to me", text: echoText("2:5083/444 1", "hi", "5083/444", "5083/444")},
		pm{area: "RU.HOME", from: "A", to: "All", subj: "to all", text: echoText("2:5083/444 2", "hi", "5083/444", "5083/444")})
	e.run()
	cc := e.messages("1.MY.MAIL")
	orig := e.messages("RU.HOME")
	if len(cc) != 1 || cc[0].CopyOfID != orig[0].ID || string(cc[0].Subject) != "to me" {
		t.Fatalf("carbon copies %+v", cc)
	}
}

func TestBusyLinkWaits(t *testing.T) {
	e := newEnv(t, "pw444")
	ob := bso.Outbound{Root: e.cfg.Outbound, DefaultZone: 2}
	unlock, err := ob.Lock(addr("2:5083/85.1")) // momail is in a session with point 1
	if err != nil {
		t.Fatal(err)
	}
	e.packet(e.cfg.SecureInbound, "2:5083/444", "pw444",
		pm{area: "RU.HOME", from: "A", to: "All", subj: "s", text: echoText("2:5083/444 1", "hi", "5083/444", "5083/444")})
	st := e.run()
	if strings.Join(st.Waiting, ",") != "2:5083/85.1" {
		t.Fatalf("waiting %v", st.Waiting)
	}
	if m, _ := e.outbound(addr("2:5083/85.1")); len(m) != 0 {
		t.Fatal("wrote to a busy link's outbound")
	}
	unlock()
	st = e.run()
	if m, _ := e.outbound(addr("2:5083/85.1")); len(m) != 1 || len(st.Waiting) != 0 {
		t.Fatalf("after the session: %d messages, waiting %v", len(m), st.Waiting)
	}
	if left, _ := os.ReadDir(e.cfg.TempOutbound); len(left) != 0 {
		t.Errorf("temporary outbound not emptied: %v", names(left))
	}
}

func TestBundlesAcrossRuns(t *testing.T) {
	e := newEnv(t, "pw444")
	ob := bso.Outbound{Root: e.cfg.Outbound, DefaultZone: 2}
	send := func(id string) {
		e.packet(e.cfg.SecureInbound, "2:5083/444", "pw444",
			pm{area: "RU.HOME", from: "A", to: "All", subj: "s", text: echoText("2:5083/444 "+id, "hi", "5083/444", "5083/444")})
		e.run()
	}
	send("1")
	send("2") // appended to the same bundle, listed once
	entries, _ := bso.FlowEntries(ob.FlowPath(addr("2:5083/85.1"), bso.Hold))
	if len(entries) != 1 {
		t.Fatalf("flow entries %v", entries)
	}
	if m, _ := e.outbound(addr("2:5083/85.1")); len(m) != 2 {
		t.Fatalf("%d messages in the bundle", len(m))
	}
	// momail sends it and truncates it ("#") on the same day; the flow
	// file is removed.
	os.Truncate(entries[0], 0)
	os.Chtimes(entries[0], friday, friday)
	os.Remove(ob.FlowPath(addr("2:5083/85.1"), bso.Hold))
	send("3")
	after, _ := bso.FlowEntries(ob.FlowPath(addr("2:5083/85.1"), bso.Hold))
	if len(after) != 1 || after[0] == entries[0] || !strings.HasSuffix(after[0], ".fr1") {
		t.Fatalf("after truncation: %v (was %v)", after, entries)
	}
	// Next week the truncated .fr0 from last Friday is cleaned up and reused.
	os.Truncate(after[0], 0)
	os.Remove(ob.FlowPath(addr("2:5083/85.1"), bso.Hold))
	week := friday.AddDate(0, 0, 7)
	for _, p := range []string{entries[0], after[0]} {
		os.Chtimes(p, friday, friday)
	}
	e.ts.Now = func() time.Time { return week }
	send("4")
	final, _ := bso.FlowEntries(ob.FlowPath(addr("2:5083/85.1"), bso.Hold))
	if len(final) != 1 || final[0] != entries[0] {
		t.Fatalf("next week: %v", final)
	}
}

// Local netmail marked crash goes straight to its destination, even one
// that is not a link; unmarked netmail follows the routes.
func TestLocalCrashAndPurge(t *testing.T) {
	e := newEnv(t, "pw444")
	nm, _ := e.base.Area("NETMAIL")
	crash := msgbase.Message{AreaID: nm.ID, From: []byte("Eugene"), To: []byte("Sysop"), Subject: []byte("urgent"),
		Text: []byte("\x01INTL 2:5020/1042 2:5083/85\rhi\r"), OrigAddr: "2:5083/85", DestAddr: "2:5020/1042",
		State: msgbase.LocalNew, WrittenAt: friday, Attr: 0x0100 | attrCrash}
	e.base.Add(&crash)
	e.run()
	msgs, files := e.outbound(addr("2:5020/1042"))
	if len(msgs) != 1 || strings.Join(files, ",") != "139c0412.cut" || msgs[0].header.PasswordString() != "" {
		t.Fatalf("crash netmail: %d in %v", len(msgs), files)
	}
	if up, _ := e.outbound(addr("2:5083/444")); len(up) != 0 {
		t.Error("crash netmail also routed via the uplink")
	}

	// Purge: keep at most 2 messages in RU.HOME.
	e.ts.cfg.area("ru.home").MaxMessages = 2
	for i := 0; i < 4; i++ {
		e.packet(e.cfg.SecureInbound, "2:5083/444", "pw444",
			pm{area: "RU.HOME", from: "A", to: "All", subj: "s", text: echoText("2:5083/444 "+strconv.Itoa(i), "hi", "5083/444", "5083/444")})
	}
	e.run()
	st := e.run() // the purge runs at the start of a pass
	if e.count("RU.HOME") != 2 || st.Purged != 2 {
		t.Errorf("after purge: %d messages, purged %d", e.count("RU.HOME"), st.Purged)
	}
}

// A passthrough area forwards echomail and checks it for duplicates but
// does not store it, and is not in the message base.
func TestPassthrough(t *testing.T) {
	e := newEnv(t, "pw444")
	e.ts.cfg.Areas = append(e.ts.cfg.Areas, Area{Tag: "fido.pass", Kind: msgbase.Echo, Passthrough: true,
		Links: addrs("2:5083/444", "2:5083/85.1", "2:5083/85.2"), DupeCheck: DupeMove, DupeHistory: 14})
	msg := pm{area: "FIDO.PASS", from: "A", to: "All", subj: "s", text: echoText("2:5083/444 1", "hi", "5083/444", "5083/444")}
	e.packet(e.cfg.SecureInbound, "2:5083/444", "pw444", msg)
	st := e.run()
	if st.Passthrough != 1 || st.Stored != 0 || st.Forwarded != 2 {
		t.Fatalf("stats %+v", st)
	}
	if _, err := e.base.Area("FIDO.PASS"); err == nil {
		t.Error("passthrough area is in the message base")
	}
	for _, pt := range []string{"2:5083/85.1", "2:5083/85.2"} {
		if m, _ := e.outbound(addr(pt)); len(m) != 1 {
			t.Errorf("%s got %d", pt, len(m))
		}
	}
	// Still checked for duplicates.
	e.packet(e.cfg.SecureInbound, "2:5083/444", "pw444", msg)
	if st := e.run(); st.Dupes != 1 || st.Forwarded != 0 {
		t.Errorf("duplicate through passthrough: %+v", st)
	}
}

func seenOf(t *testing.T, m *pkt.Message) map[string]bool {
	t.Helper()
	_, text, _ := m.SplitArea()
	out := map[string]bool{}
	for _, n := range msgtext.Parse(text).SeenBy() {
		out[n.String()] = true
	}
	return out
}

// Zone gating: echomail from zone 1 reaches zone 2 links without zone 1's
// SEEN-BY; echomail leaving zone 2 keeps its SEEN-BY (the gate on the other
// side strips it).
func TestZoneGating(t *testing.T) {
	e := newEnv(t, "pw444")
	e.ts.cfg.Links = append(e.ts.cfg.Links,
		Link{Addr: addr("1:229/426"), Password: "z1", EchoFlavor: bso.Normal, NetFlavor: bso.Normal},
		Link{Addr: addr("1:229/100"), Password: "z1b", EchoFlavor: bso.Normal, NetFlavor: bso.Normal})
	e.ts.cfg.Areas = append(e.ts.cfg.Areas, Area{Tag: "fido.intl", Kind: msgbase.Echo, DupeCheck: DupeMove, DupeHistory: 14,
		Links: addrs("2:5083/444", "1:229/426", "1:229/100", "2:5083/85.1")})
	e.ts.areaIDs = nil
	if err := e.ts.syncAreas(); err != nil {
		t.Fatal(err)
	}

	// From zone 1. Its SEEN-BY happens to contain 5083/444 (a zone 1 node
	// with the same net/node as our uplink): that must not stop delivery.
	e.packet(e.cfg.SecureInbound, "1:229/426", "z1",
		pm{area: "FIDO.INTL", from: "A", to: "All", subj: "s", text: echoText("1:229/426 1", "hi", "229/426 5083/444", "229/426")})
	st := e.run()
	if st.Forwarded != 3 {
		t.Fatalf("forwarded %d, want 3 (444, 85.1 and 1:229/100)", st.Forwarded)
	}
	up, _ := e.outbound(addr("2:5083/444"))
	if len(up) != 1 {
		t.Fatal("zone 1 SEEN-BY entry 5083/444 stopped delivery to 2:5083/444")
	}
	sb := seenOf(t, up[0].msg)
	if sb["229/426"] || !sb["5083/85"] || !sb["5083/444"] || len(sb) != 2 {
		t.Errorf("SEEN-BY into zone 2: %v (zone 1 entries must be gone)", sb)
	}
	_, text, _ := up[0].msg.SplitArea()
	if p := msgtext.Parse(text).Path(); len(p) != 2 || p[0].String() != "229/426" {
		t.Errorf("PATH must be kept: %v", p)
	}
	// The other zone 1 link gets the full SEEN-BY (same zone as the source).
	z1, _ := e.outbound(addr("1:229/100"))
	if len(z1) != 1 || !seenOf(t, z1[0].msg)["229/426"] || !seenOf(t, z1[0].msg)["229/100"] {
		t.Errorf("zone 1 copy: %v", z1)
	}

	// From zone 2 out to zone 1: SEEN-BY is kept.
	e.packet(e.cfg.SecureInbound, "2:5083/444", "pw444",
		pm{area: "FIDO.INTL", from: "A", to: "All", subj: "s", text: echoText("2:5083/444 2", "hi", "5020/1042 5083/444", "5083/444")})
	e.run()
	out, _ := e.outbound(addr("1:229/426"))
	if len(out) != 1 || !seenOf(t, out[0].msg)["5020/1042"] || !seenOf(t, out[0].msg)["229/426"] {
		t.Errorf("leaving zone 2: %+v", out)
	}
}

func TestZoneGatingKeep(t *testing.T) {
	for _, tc := range []struct {
		name    string
		keepAll bool
		keep    []msgtext.Node2D
		want    []string // zone 1 entries expected in the copy for 2:5083/444
	}{
		{"strip", false, nil, nil},
		{"keep list", false, []msgtext.Node2D{{Net: 229, Node: 0}}, []string{"229/0"}},
		{"keep all", true, nil, []string{"229/0", "229/426"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, "pw444")
			e.ts.cfg.Links = append(e.ts.cfg.Links, Link{Addr: addr("1:229/426"), Password: "z1", EchoFlavor: bso.Normal, NetFlavor: bso.Normal})
			e.ts.cfg.Areas = append(e.ts.cfg.Areas, Area{Tag: "fido.intl", Kind: msgbase.Echo, DupeCheck: DupeMove, DupeHistory: 14,
				Links: addrs("2:5083/444", "1:229/426"), SeenByKeepAll: tc.keepAll, SeenByKeep: tc.keep})
			e.ts.areaIDs = nil
			e.ts.syncAreas()
			e.packet(e.cfg.SecureInbound, "1:229/426", "z1",
				pm{area: "FIDO.INTL", from: "A", to: "All", subj: "s", text: echoText("1:229/426 1", "hi", "229/0 426", "229/426")})
			e.run()
			up, _ := e.outbound(addr("2:5083/444"))
			if len(up) != 1 {
				t.Fatal("not delivered")
			}
			sb := seenOf(t, up[0].msg)
			var z1 []string
			for k := range sb {
				if strings.HasPrefix(k, "229/") {
					z1 = append(z1, k)
				}
			}
			sort.Strings(z1)
			if strings.Join(z1, ",") != strings.Join(tc.want, ",") {
				t.Errorf("zone 1 SEEN-BY kept: %v, want %v", z1, tc.want)
			}
		})
	}
}
