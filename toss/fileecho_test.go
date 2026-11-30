package toss

import (
	"bytes"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/uncleeugene/motoss/bso"
	"github.com/uncleeugene/motoss/tic"
)

// newFileEnv is newEnv with two file echoes: NODEDIFF, stored, and
// PASS.FILES, passthrough. 2:5083/444 has its own TIC password; the
// others use their packet passwords.
func newFileEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t, "pw444")
	e.cfg.FileBase = filepath.Join(e.dir, "files")
	e.cfg.FileAreas = []FileArea{
		{Tag: "NODEDIFF", Links: addrs("2:5083/444", "2:5083/1", "2:5083/85.1")},
		{Tag: "PASS.FILES", Passthrough: true, Links: addrs("2:5083/444", "2:5083/85.1", "2:5083/85.2")},
	}
	e.cfg.Links[1].TicPassword = "TICPW"
	e.rebuild()
	return e
}

func (e *env) rebuild() {
	e.t.Helper()
	var err error
	e.ts, err = New(e.cfg, e.base)
	if err != nil {
		e.t.Fatal(err)
	}
	e.ts.Now = func() time.Time { return friday }
}

// dropFile puts a file and its TIC into the secure inbound; extra lines
// are added to the TIC.
func (e *env) dropFile(area, name, content, from, pw string, extra ...string) string {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.cfg.SecureInbound, name), []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
	return e.dropTic(area, name, content, from, pw, extra...)
}

func (e *env) dropTic(area, name, content, from, pw string, extra ...string) string {
	e.t.Helper()
	text := fmt.Sprintf("Area %s\r\nFile %s\r\nDesc %s for testing\r\nSize %d\r\nCrc %08X\r\nOrigin 2:5020/1\r\nFrom %s\r\nTo 2:5083/85\r\nPath 2:5020/1 1764000000 Mon Nov 24 16:00:00 2026 UTC\r\nSeenby 2:5020/1\r\nSeenby %s\r\nPw %s\r\n",
		area, name, name, len(content), crc32.ChecksumIEEE([]byte(content)), from, from, pw)
	text += strings.Join(extra, "")
	p := filepath.Join(e.cfg.SecureInbound, strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))+".tic")
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		e.t.Fatal(err)
	}
	return p
}

// sentFiles reads a system's flow file: the files sent (without prefixes)
// and the TICs among them, parsed.
func (e *env) sentFiles(a string, f bso.Flavor) (lines []string, tics []*tic.Tic) {
	e.t.Helper()
	data, err := os.ReadFile(e.ts.ob.FlowPath(addr(a), f))
	if err != nil {
		return nil, nil
	}
	for _, l := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		lines = append(lines, l)
		if strings.HasSuffix(l, ".tic") {
			raw, err := os.ReadFile(strings.TrimPrefix(l, "^"))
			if err != nil {
				e.t.Fatalf("TIC in the flow file of %s: %v", a, err)
			}
			tk, err := tic.Parse(raw)
			if err != nil {
				e.t.Fatal(err)
			}
			tics = append(tics, tk)
		}
	}
	return lines, tics
}

func inboundLeft(t *testing.T, dir string) []string {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		if e.Type().IsRegular() {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestTicStoredAndForwarded(t *testing.T) {
	e := newFileEnv(t)
	e.dropFile("NODEDIFF", "NODEDIFF.Z48", "diff 48", "2:5083/444", "ticpw")
	st := e.run()

	if st.Tics != 1 || st.FileBytes != 7 || st.FilesForwarded != 2 || st.FileAreas["NODEDIFF"].Received != 1 {
		t.Errorf("stats: %+v %+v", st, st.FileAreas["NODEDIFF"])
	}
	if left := inboundLeft(t, e.cfg.SecureInbound); len(left) != 0 {
		t.Errorf("left in the inbound: %v", left)
	}
	stored := filepath.Join(e.dir, "files", "nodediff", "NODEDIFF.Z48")
	if data, err := os.ReadFile(stored); err != nil || string(data) != "diff 48" {
		t.Fatalf("stored file: %q, %v", data, err)
	}
	bbs, _ := os.ReadFile(filepath.Join(e.dir, "files", "nodediff", "files.bbs"))
	if string(bbs) != "NODEDIFF.Z48 NODEDIFF.Z48 for testing\r\n" {
		t.Errorf("files.bbs: %q", bbs)
	}

	lines, tics := e.sentFiles("2:5083/1", bso.Normal)
	if len(lines) != 2 || lines[0] != stored || !strings.HasPrefix(lines[1], "^") || len(tics) != 1 {
		t.Fatalf("flow file of 2:5083/1: %q", lines)
	}
	tk := tics[0]
	if tk.From != "2:5083/85" || tk.To != "2:5083/1" || tk.Pw != "pw1" || tk.Origin != "2:5020/1" || tk.Area != "NODEDIFF" {
		t.Errorf("TIC for 2:5083/1: %+v", tk)
	}
	if len(tk.Path) != 2 || tic.PathAddr(tk.Path[1]) != "2:5083/85" || tk.Path[1] != fmt.Sprintf("2:5083/85 %d Fri Nov 27 12:00:00 2026 UTC", friday.Unix()) {
		t.Errorf("Path: %q", tk.Path)
	}
	if want := []string{"2:5020/1", "2:5083/444", "2:5083/85", "2:5083/1", "2:5083/85.1"}; !reflect.DeepEqual(tk.SeenBy, want) {
		t.Errorf("Seenby %q, want %q", tk.SeenBy, want)
	}
	// The point gets it too; the sender does not.
	if _, tics := e.sentFiles("2:5083/85.1", bso.Normal); len(tics) != 1 || tics[0].Pw != "pt1" {
		t.Errorf("2:5083/85.1 got %d TICs", len(tics))
	}
	if lines, _ := e.sentFiles("2:5083/444", bso.Normal); len(lines) != 0 {
		t.Errorf("the sender got the file back: %q", lines)
	}
	if st.Links["2:5083/444"].FilesIn != 1 || st.Links["2:5083/1"].FilesOut != 1 {
		t.Errorf("link stats: %+v %+v", st.Links["2:5083/444"], st.Links["2:5083/1"])
	}
}

func TestTicReplaces(t *testing.T) {
	e := newFileEnv(t)
	dir := filepath.Join(e.dir, "files", "nodediff")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "nodediff.z41"), []byte("old"), 0o644)
	os.WriteFile(filepath.Join(dir, "readme.txt"), []byte("keep"), 0o644)
	os.WriteFile(filepath.Join(dir, "files.bbs"), []byte("nodediff.z41 Old diff\n             second line\n\nreadme.txt Read me\n"), 0o644)

	e.dropFile("NODEDIFF", "nodediff.z48", "diff 48", "2:5083/444", "TICPW", "Replaces NODEDIFF.Z*\r\n")
	e.run()
	if _, err := os.Stat(filepath.Join(dir, "nodediff.z41")); !os.IsNotExist(err) {
		t.Error("nodediff.z41 was not replaced")
	}
	if _, err := os.Stat(filepath.Join(dir, "readme.txt")); err != nil {
		t.Error("readme.txt was removed")
	}
	bbs, _ := os.ReadFile(filepath.Join(dir, "files.bbs"))
	if want := "\nreadme.txt Read me\nnodediff.z48 nodediff.z48 for testing\n"; string(bbs) != want {
		t.Errorf("files.bbs: %q, want %q", bbs, want)
	}
}

func TestTicPassthrough(t *testing.T) {
	e := newFileEnv(t)
	e.dropFile("PASS.FILES", "tool.zip", "zipped", "2:5083/444", "TICPW")
	st := e.run()
	if st.Tics != 1 || st.FilesForwarded != 2 {
		t.Errorf("stats: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "files", "pass.files")); !os.IsNotExist(err) {
		t.Error("a passthrough area got a directory")
	}
	for _, a := range []string{"2:5083/85.1", "2:5083/85.2"} {
		lines, tics := e.sentFiles(a, bso.Normal)
		want := "^" + filepath.Join(e.dir, "files", "passthrough", addrDirName(addr(a)), "tool.zip")
		if len(lines) != 2 || lines[0] != want || len(tics) != 1 {
			t.Errorf("%s: flow %q, want %s first", a, lines, want)
			continue
		}
		if data, _ := os.ReadFile(strings.TrimPrefix(lines[0], "^")); string(data) != "zipped" {
			t.Errorf("%s: file to send holds %q", a, data)
		}
	}
	if left := inboundLeft(t, e.cfg.SecureInbound); len(left) != 0 {
		t.Errorf("left in the inbound: %v", left)
	}
}

func TestTicRejected(t *testing.T) {
	for _, c := range []struct {
		name, area, from, pw, suffix string
		tamper                       func(e *env, ticPath string)
	}{
		{name: "wrong password", area: "NODEDIFF", from: "2:5083/444", pw: "pw444", suffix: ".sec"},
		{name: "not a link", area: "NODEDIFF", from: "2:5020/1", pw: "x", suffix: ".sec"},
		{name: "not subscribed", area: "NODEDIFF", from: "2:5083/85.2", pw: "pt2", suffix: ".bad"},
		{name: "unknown area", area: "NO.SUCH", from: "2:5083/444", pw: "TICPW", suffix: ".bad"},
		{name: "bad crc", area: "NODEDIFF", from: "2:5083/444", pw: "TICPW", suffix: ".bad", tamper: func(e *env, _ string) {
			os.WriteFile(filepath.Join(e.cfg.SecureInbound, "f.zip"), []byte("CONTENT"), 0o644)
		}},
		{name: "bad size", area: "NODEDIFF", from: "2:5083/444", pw: "TICPW", suffix: ".bad", tamper: func(e *env, _ string) {
			os.WriteFile(filepath.Join(e.cfg.SecureInbound, "f.zip"), []byte("content+"), 0o644)
		}},
		{name: "not for us", area: "NODEDIFF", from: "2:5083/444", pw: "TICPW", suffix: ".bad", tamper: func(e *env, p string) {
			data, _ := os.ReadFile(p)
			os.WriteFile(p, []byte(strings.Replace(string(data), "To 2:5083/85", "To Sysop, 2:5083/86", 1)), 0o644)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newFileEnv(t)
			p := e.dropFile(c.area, "f.zip", "content", c.from, c.pw)
			if c.tamper != nil {
				c.tamper(e, p)
			}
			st := e.run()
			if _, err := os.Stat(p + c.suffix); err != nil || len(st.Rejected) != 1 || st.Tics != 0 {
				t.Errorf("not set aside as %s: %v, %q", c.suffix, err, st.Rejected)
			}
			if _, err := os.Stat(filepath.Join(e.cfg.SecureInbound, "f.zip")); err != nil {
				t.Errorf("the file was not left in the inbound: %v", err)
			}
		})
	}
}

func TestTicInsecureInbound(t *testing.T) {
	e := newFileEnv(t)
	e.cfg.Links[0].Password = "" // 2:5083/1 has no password at all
	e.rebuild()
	// Both files and TICs arrive in the insecure inbound.
	toInsecure := func(ticPath, file string) string {
		n := filepath.Join(e.cfg.InsecureInbound, filepath.Base(ticPath))
		os.Rename(ticPath, n)
		os.Rename(filepath.Join(e.cfg.SecureInbound, file), filepath.Join(e.cfg.InsecureInbound, file))
		return n
	}
	a := toInsecure(e.dropFile("NODEDIFF", "a.zip", "aaa", "2:5083/1", ""), "a.zip")
	b := toInsecure(e.dropFile("NODEDIFF", "b.zip", "bbb", "2:5083/444", "TICPW"), "b.zip")
	st := e.run()
	if _, err := os.Stat(a + ".sec"); err != nil {
		t.Errorf("a TIC without password in the insecure inbound was accepted")
	}
	if _, err := os.Stat(b); !os.IsNotExist(err) || st.Tics != 1 {
		t.Errorf("a TIC with the right password in the insecure inbound was not accepted: %q", st.Rejected)
	}
}

func TestTicWaitsForItsFile(t *testing.T) {
	e := newFileEnv(t)
	p := e.dropTic("NODEDIFF", "late.zip", "late", "2:5083/444", "TICPW")
	if st := e.run(); st.Tics != 0 || len(st.Rejected) != 0 {
		t.Fatalf("stats: %+v", st)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal("the TIC did not wait for its file")
	}
	os.WriteFile(filepath.Join(e.cfg.SecureInbound, "LATE.ZIP"), []byte("late"), 0o644)
	if st := e.run(); st.Tics != 1 {
		t.Fatalf("the file arrived (in upper case) but was not tossed: %q", st.Rejected)
	}

	p = e.dropTic("NODEDIFF", "never.zip", "never", "2:5083/444", "TICPW")
	e.ts.Now = func() time.Time { return friday.Add(49 * time.Hour) }
	os.Chtimes(p, friday, friday)
	e.run()
	if _, err := os.Stat(p + ".bad"); err != nil {
		t.Error("a TIC whose file never came was not set aside")
	}
}

func TestTicDupeAndSeenBy(t *testing.T) {
	e := newFileEnv(t)
	e.dropFile("NODEDIFF", "loop.zip", "loop", "2:5083/444", "TICPW", "Path 2:5083/85 1764000000 Mon Nov 24 16:00:00 2026 UTC\r\n")
	e.dropFile("NODEDIFF", "seen.zip", "seen", "2:5083/444", "TICPW", "Seenby 2:5083/1\r\n")
	st := e.run()
	if st.FileDupes != 1 || st.Tics != 1 || st.FilesForwarded != 1 {
		t.Errorf("stats: dupes %d, tics %d, forwarded %d", st.FileDupes, st.Tics, st.FilesForwarded)
	}
	if left := inboundLeft(t, e.cfg.SecureInbound); len(left) != 0 {
		t.Errorf("left in the inbound: %v", left)
	}
	if lines, _ := e.sentFiles("2:5083/1", bso.Normal); len(lines) != 0 {
		t.Errorf("2:5083/1 is in Seenby but got the file: %q", lines)
	}
}

func TestTicAutoCreate(t *testing.T) {
	e := newFileEnv(t)
	e.cfg.Links[1].FileAutoCreate = true
	e.cfg.Links[1].FileAutoCreateArea = FileArea{Group: "FIDO"}
	e.rebuild()
	var changes []Change
	e.ts.OnChange = func(c []Change) error { changes = append(changes, c...); return nil }
	e.dropFile("new.area", "x.zip", "x", "2:5083/444", "TICPW", "Areadesc A new area\r\n")
	st := e.run()
	if st.Tics != 1 || len(changes) != 1 || changes[0].NewFileArea == nil {
		t.Fatalf("stats %+v, changes %+v", st, changes)
	}
	a := changes[0].NewFileArea
	if a.Tag != "NEW.AREA" || a.Group != "FIDO" || a.Description != "A new area" || len(a.Links) != 1 || !a.Links[0].Is4D(addr("2:5083/444")) {
		t.Errorf("created area: %+v", a)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "files", "new.area", "x.zip")); err != nil {
		t.Error(err)
	}
}

// A busy link's files wait in the temporary outbound, like its mail.
func TestTicBusyLink(t *testing.T) {
	e := newFileEnv(t)
	unlock, err := e.ts.ob.Lock(addr("2:5083/1"))
	if err != nil {
		t.Fatal(err)
	}
	e.dropFile("NODEDIFF", "busy.zip", "busy", "2:5083/444", "TICPW")
	st := e.run()
	if lines, _ := e.sentFiles("2:5083/1", bso.Normal); len(lines) != 0 || len(st.Waiting) != 1 {
		t.Fatalf("flow file of a busy link changed: %q; waiting %q", lines, st.Waiting)
	}
	unlock()
	e.run()
	if lines, tics := e.sentFiles("2:5083/1", bso.Normal); len(lines) != 2 || len(tics) != 1 {
		t.Errorf("after the link was free: %q", lines)
	}
}

func TestSetDescription(t *testing.T) {
	dir := t.TempDir()
	if err := setDescription(dir, "a.zip", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "files.bbs")); !os.IsNotExist(err) {
		t.Error("removing from a missing files.bbs created it")
	}
	setDescription(dir, "a.zip", []string{"first", "second"})
	setDescription(dir, "b.zip", []string{})
	setDescription(dir, "A.ZIP", []string{"again"})
	data, _ := os.ReadFile(filepath.Join(dir, "files.bbs"))
	if want := "b.zip\r\nA.ZIP again\r\n"; string(data) != want {
		t.Errorf("files.bbs: %q, want %q", data, want)
	}
}

func ffixRequest(pw string, lines ...string) pm {
	return pm{from: "Point Two", to: "FileFix", subj: pw,
		text: "\x01MSGID: 2:5083/85.2 bbbb0001\r" + strings.Join(lines, "\r") + "\r--- GoldED+\r",
		orig: "2:5083/85.2", dest: "2:5083/85"}
}

func TestFilefix(t *testing.T) {
	e := newFileEnv(t)
	dir := filepath.Join(e.dir, "files", "nodediff")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "nodediff.z41"), []byte("diff 41"), 0o644)
	os.WriteFile(filepath.Join(dir, "files.bbs"), []byte("nodediff.z41 Nodediff 41\r\n             zone 2\r\n"), 0o644)
	var saved []Change
	e.ts.OnChange = func(c []Change) error { saved = append(saved, c...); return nil }

	// Point 2 subscribes to NODEDIFF, asks for a file again, and for its
	// subscriptions.
	e.packet(e.cfg.SecureInbound, "2:5083/85.2", "pt2",
		ffixRequest("PT2", "+nodediff", "%RESEND NODEDIFF.Z41 nodediff", "%RESEND gone.zip NODEDIFF", "%QUERY"))
	st := e.run()
	if st.Filefix != 1 || st.Areafix != 0 || st.FilesForwarded != 1 {
		t.Fatalf("stats: filefix %d, areafix %d, files sent %d", st.Filefix, st.Areafix, st.FilesForwarded)
	}
	if len(saved) != 1 || !saved[0].File || !saved[0].Subscribe || saved[0].Tag != "NODEDIFF" || !saved[0].Link.Is4D(addr("2:5083/85.2")) {
		t.Fatalf("saved changes %+v", saved)
	}
	if !e.ts.cfg.fileArea("NODEDIFF").subscribed(addr("2:5083/85.2")) {
		t.Error("not subscribed in the running configuration")
	}

	lines, tics := e.sentFiles("2:5083/85.2", bso.Normal)
	if len(lines) != 2 || lines[0] != filepath.Join(dir, "nodediff.z41") || len(tics) != 1 {
		t.Fatalf("flow file: %q", lines)
	}
	tk := tics[0]
	if tk.File != "nodediff.z41" || tk.Size != 7 || !tk.HasCRC || tk.Pw != "pt2" || tk.To != "2:5083/85.2" ||
		strings.Join(tk.Desc, "|") != "Nodediff 41" || strings.Join(tk.LDesc, "|") != "Nodediff 41|zone 2" {
		t.Errorf("resent TIC: %+v", tk)
	}

	msgs, _ := e.outbound(addr("2:5083/85.2"))
	if len(msgs) != 2 {
		t.Fatalf("%d replies", len(msgs))
	}
	nc, q := msgs[0].msg, msgs[1].msg
	if string(nc.Subject) != "Filefix reply: node change request" || string(nc.From) != "Filefix robot" || string(q.Subject) != "Filefix reply: linked request" {
		t.Errorf("replies: %q from %q, %q", nc.Subject, nc.From, q.Subject)
	}
	for _, want := range []string{"NODEDIFF", "added", "sent", "gone.zip NODEDIFF", "no such file"} {
		if !bytes.Contains(nc.Text, []byte(want)) {
			t.Errorf("reply lacks %q:\n%s", want, nc.Text)
		}
	}
}

func TestFilefixPassword(t *testing.T) {
	e := newFileEnv(t)
	e.cfg.Links[3].FilefixPassword = "ffix2"
	e.rebuild()
	e.ts.OnChange = func([]Change) error { t.Error("changed despite a wrong password"); return nil }
	e.packet(e.cfg.SecureInbound, "2:5083/85.2", "pt2", ffixRequest("pt2", "+NODEDIFF"))
	e.run()
	msgs, _ := e.outbound(addr("2:5083/85.2"))
	if len(msgs) != 1 || string(msgs[0].msg.Subject) != "Filefix reply: security violation" {
		t.Fatalf("replies %d", len(msgs))
	}
	e.ts.OnChange = nil
	e.packet(e.cfg.SecureInbound, "2:5083/85.2", "pt2", ffixRequest("FFIX2", "+NODEDIFF"))
	e.run()
	if !e.ts.cfg.fileArea("NODEDIFF").subscribed(addr("2:5083/85.2")) {
		t.Error("the filefix password was not accepted")
	}
}

// A file replaced before a link fetched it is no longer offered to the
// link, nor is its TIC: whether its lines were in the flow file already or
// still queued (the link was busy).
func TestReplacedFileLeavesFlow(t *testing.T) {
	e := newFileEnv(t)
	e.dropFile("NODEDIFF", "nodediff.z48", "diff 48", "2:5083/444", "TICPW")
	e.run()
	_, before := e.sentFiles("2:5083/1", bso.Normal)
	lines, _ := e.sentFiles("2:5083/1", bso.Normal)
	oldTic := strings.TrimPrefix(lines[1], "^")

	unlock, err := e.ts.ob.Lock(addr("2:5083/85.1"))
	if err != nil {
		t.Fatal(err)
	}
	e.dropFile("NODEDIFF", "nodediff.z49", "diff 49", "2:5083/444", "TICPW", "Replaces nodediff.z*\r\n")
	e.run()
	unlock()
	e.dropFile("NODEDIFF", "nodediff.z50", "diff 50", "2:5083/444", "TICPW", "Replaces nodediff.z*\r\n")
	e.run()

	for _, a := range []string{"2:5083/1", "2:5083/85.1"} {
		lines, tics := e.sentFiles(a, bso.Normal)
		if len(lines) != 2 || filepath.Base(lines[0]) != "nodediff.z50" || len(tics) != 1 || tics[0].File != "nodediff.z50" {
			t.Errorf("%s: flow %q", a, lines)
		}
	}
	if len(before) != 1 {
		t.Fatal("setup: the first file was not sent")
	}
	if _, err := os.Stat(oldTic); !os.IsNotExist(err) {
		t.Error("the TIC of the replaced file was not removed")
	}
	if left, _ := os.ReadDir(e.cfg.TempOutbound); len(left) != 0 {
		t.Errorf("left in the temporary outbound: %d", len(left))
	}
}

func TestPurgeFiles(t *testing.T) {
	e := newFileEnv(t)
	e.cfg.FileAreas[0].PurgeDays = 10
	e.rebuild()
	dir := filepath.Join(e.dir, "files", "nodediff")
	os.MkdirAll(dir, 0o755)
	old := filepath.Join(dir, "old.zip")
	os.WriteFile(old, []byte("old"), 0o644)
	os.Chtimes(old, friday.AddDate(0, 0, -30), friday.AddDate(0, 0, -30))
	os.WriteFile(filepath.Join(dir, "files.bbs"), []byte("old.zip Old file\r\n"), 0o644)

	// The new file comes with the sender's (old) time; it counts from its
	// arrival.
	e.dropFile("NODEDIFF", "new.zip", "new", "2:5083/444", "TICPW")
	os.Chtimes(filepath.Join(e.cfg.SecureInbound, "new.zip"), friday.AddDate(-1, 0, 0), friday.AddDate(-1, 0, 0))
	// A full pass purges too (before tossing).
	if st := e.run(); st.FilesPurged != 1 {
		t.Errorf("purged %d files, want 1", st.FilesPurged)
	}

	e.ts.Now = func() time.Time { return friday.AddDate(0, 0, 5) }
	st := &Stats{}
	if err := e.ts.Purge(st); err != nil || st.FilesPurged != 0 {
		t.Fatalf("5 days later: purged %d, %v", st.FilesPurged, err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("old.zip was kept")
	}
	if _, err := os.Stat(filepath.Join(dir, "new.zip")); err != nil {
		t.Error("new.zip was purged although it arrived 5 days ago")
	}
	if bbs, _ := os.ReadFile(filepath.Join(dir, "files.bbs")); strings.Contains(string(bbs), "old.zip") || !strings.Contains(string(bbs), "new.zip") {
		t.Errorf("files.bbs: %q", bbs)
	}

	e.ts.Now = func() time.Time { return friday.AddDate(0, 0, 11) }
	st = &Stats{}
	e.ts.Purge(st)
	if st.FilesPurged != 1 {
		t.Errorf("after 11 days: purged %d", st.FilesPurged)
	}
	if bbs, _ := os.ReadFile(filepath.Join(dir, "files.bbs")); len(bbs) != 0 {
		t.Errorf("files.bbs after purging everything: %q", bbs)
	}
}
