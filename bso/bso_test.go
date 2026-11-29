package bso

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/uncleeugene/motoss/ftn"
	"github.com/uncleeugene/motoss/pkt"
)

func addr(s string) ftn.Addr {
	a, err := ftn.ParseAddr(s)
	if err != nil {
		panic(err)
	}
	return a
}

func TestPaths(t *testing.T) {
	o := Outbound{Root: "/ftn/outbound", DefaultZone: 2}
	cases := []struct{ a, flow, net string }{
		{"2:5083/444", "/ftn/outbound/13db01bc.flo", "/ftn/outbound/13db01bc.out"},
		{"2:5083/85.1", "/ftn/outbound/13db0055.pnt/00000001.flo", "/ftn/outbound/13db0055.pnt/00000001.out"},
		{"1:229/426", "/ftn/outbound.001/00e501aa.flo", "/ftn/outbound.001/00e501aa.out"},
	}
	for _, c := range cases {
		if got := o.FlowPath(addr(c.a), Normal); got != c.flow {
			t.Errorf("%s flow %s", c.a, got)
		}
		if got := o.NetmailPath(addr(c.a), Normal); got != c.net {
			t.Errorf("%s netmail %s", c.a, got)
		}
	}
	if got := o.FlowPath(addr("2:5083/444"), Hold); filepath.Ext(got) != ".hlo" {
		t.Error(got)
	}
	for f, ext := range map[Flavor]string{Crash: ".cut", Direct: ".dut", Hold: ".hut"} {
		if got := o.NetmailPath(addr("2:5083/444"), f); filepath.Ext(got) != ext {
			t.Errorf("%s: %s", f, got)
		}
	}
	for in, want := range map[string]Flavor{"": Normal, "HOLD": Hold, "crash": Crash, "immediate": Direct} {
		if f, err := ParseFlavor(in); f != want || err != nil {
			t.Errorf("ParseFlavor(%q) = %s %v", in, f, err)
		}
	}
	if _, err := ParseFlavor("urgent"); err == nil {
		t.Error("unknown flavor accepted")
	}
}

func TestLock(t *testing.T) {
	o := Outbound{Root: filepath.Join(t.TempDir(), "outbound"), DefaultZone: 2}
	a := addr("2:5083/85.1")
	unlock, err := o.Lock(a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.Lock(a); !errors.Is(err, ErrBusy) {
		t.Errorf("second lock: %v", err)
	}
	unlock()
	unlock2, err := o.Lock(a)
	if err != nil {
		t.Fatalf("after unlock: %v", err)
	}
	// A flag left by a crashed program is taken over once stale.
	dir, base := o.Dir(a)
	old := time.Now().Add(-25 * time.Hour)
	os.Chtimes(filepath.Join(dir, base+".bsy"), old, old)
	if unlock3, err := o.Lock(a); err != nil {
		t.Errorf("stale flag: %v", err)
	} else {
		unlock3()
	}
	unlock2()
}

func TestAddToFlow(t *testing.T) {
	o := Outbound{Root: filepath.Join(t.TempDir(), "outbound"), DefaultZone: 2}
	a := addr("2:5083/444")
	o.AddToFlow(a, Normal, "#/x/a.fr0")
	o.AddToFlow(a, Normal, "#/x/a.fr0")
	// A flow file written by another program without a final newline.
	f, _ := os.OpenFile(o.FlowPath(a, Normal), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("^/x/file.zip")
	f.Close()
	o.AddToFlow(a, Normal, "#/x/a.fr1")
	got, _ := os.ReadFile(o.FlowPath(a, Normal))
	if string(got) != "#/x/a.fr0\n^/x/file.zip\n#/x/a.fr1\n" {
		t.Errorf("flow file %q", got)
	}
	if e, _ := FlowEntries(o.FlowPath(a, Normal)); len(e) != 3 || e[1] != "/x/file.zip" {
		t.Errorf("entries %v", e)
	}
}

func TestAppendNetmail(t *testing.T) {
	o := Outbound{Root: filepath.Join(t.TempDir(), "outbound"), DefaultZone: 2}
	a := addr("2:5083/444")
	h, _ := pkt.NewHeader(addr("2:5083/85"), a, time.Now(), "pw", 0, 0, 0)
	m := func(s string) *pkt.Message {
		return &pkt.Message{DateTime: []byte("27 Nov 26  12:00:00"), Subject: []byte(s), Text: []byte(s + "\r")}
	}
	o.AppendNetmail(a, Normal, &h, []*pkt.Message{m("one")})
	o.AppendNetmail(a, Normal, &h, []*pkt.Message{m("two"), m("three")})
	// Another program left the packet without a terminator.
	path := o.NetmailPath(a, Normal)
	data, _ := os.ReadFile(path)
	os.WriteFile(path, data[:len(data)-2], 0o644)
	o.AppendNetmail(a, Normal, &h, []*pkt.Message{m("four")})

	data, _ = os.ReadFile(path)
	r, err := pkt.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var subjects []string
	for {
		msg, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		subjects = append(subjects, string(msg.Subject))
	}
	if len(subjects) != 4 || subjects[3] != "four" || r.Header.PasswordString() != "pw" {
		t.Errorf("subjects %v", subjects)
	}
}
