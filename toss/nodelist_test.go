package toss

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uncleeugene/motoss/bso"
	"github.com/uncleeugene/motoss/nodelist"
)

func testList(day int, body ...string) []byte {
	var b strings.Builder
	for _, l := range body {
		b.WriteString(l + "\r\n")
	}
	return []byte(fmt.Sprintf(";A FidoNet Nodelist for Friday, November 27, 2026 -- Day number %d : %05d\r\n", day,
		nodelist.CRC16([]byte(b.String()))) + b.String() + "\x1a")
}

var testBody = []string{
	"Zone,2,Europe,Somewhere,ZC,-Unpublished-,300,CM",
	"Host,5020,Moscow,Moscow,Host_5020,-Unpublished-,300,CM",
	"Hub,100,The_Hub,Moscow,Hub_Sysop,-Unpublished-,300,CM",
	",200,Behind_Hub,Moscow,Node_Sysop,-Unpublished-,300,CM",
	"Host,5083,Almaty,Almaty,Host_5083,-Unpublished-,300,CM",
	",85,Jazz_Station,Almaty,Eugene_Erokhin,-Unpublished-,300,CM",
}

// newNodelistEnv: the weekly nodelist arrives in the NODELIST file echo's
// directory, NODEDIFFs in NODEDIFF's.
func newNodelistEnv(t *testing.T) *env {
	e := newFileEnv(t)
	e.cfg.FileAreas = append(e.cfg.FileAreas, FileArea{Tag: "NODELIST", Links: addrs("2:5083/444")})
	e.cfg.NodelistDir = filepath.Join(e.dir, "nodelist")
	e.cfg.Nodelists = []Nodelist{{Name: "NODELIST",
		FullUpdate: filepath.Join(e.dir, "files", "nodelist"), DiffUpdate: filepath.Join(e.dir, "files", "nodediff")}}
	e.rebuild()
	t.Cleanup(func() { e.ts.Close() })
	return e
}

func TestNodelistFromFileEchoes(t *testing.T) {
	e := newNodelistEnv(t)
	l331 := testList(331, testBody...)
	var zipped strings.Builder
	zw := zip.NewWriter(&zipped)
	w, _ := zw.Create("NODELIST.331")
	w.Write(l331)
	zw.Close()
	e.dropFile("NODELIST", "nodelist.z31", zipped.String(), "2:5083/444", "TICPW")
	st := e.run()
	if st.NodelistsUpdated != 1 {
		t.Fatalf("nodelists updated %d; warnings %q", st.NodelistsUpdated, st.Warnings)
	}
	x, _ := e.ts.index()
	if n, _ := x.Lookup(addr("2:5020/200")); n == nil || n.Sysop != "Node Sysop" {
		t.Fatalf("2:5020/200 in the index: %+v", n)
	}
	if st := e.run(); st.NodelistsUpdated != 0 {
		t.Error("updated again without anything new")
	}

	// A NODEDIFF adding a node arrives through the file echo and is
	// applied in the same run.
	add := ",86,New_Station,Almaty,New_Sysop,-Unpublished-,300,CM"
	l338 := testList(338, append(append([]string(nil), testBody...), add)...)
	diff := fmt.Sprintf("%s\r\nD1\r\nA1\r\n%s\r\nC%d\r\nA1\r\n%s\r\n", nodelist.FirstLine(l331), nodelist.FirstLine(l338), len(testBody), add)
	e.dropFile("NODEDIFF", "nodediff.338", diff, "2:5083/444", "TICPW")
	if st := e.run(); st.NodelistsUpdated != 1 {
		t.Fatalf("after the diff: updated %d; warnings %q", st.NodelistsUpdated, st.Warnings)
	}
	if n, _ := x.Lookup(addr("2:5083/86")); n == nil {
		t.Error("the node the diff added is not in the index")
	}
	var names []string
	left, _ := os.ReadDir(e.cfg.NodelistDir)
	for _, l := range left {
		names = append(names, l.Name())
	}
	if !contains(names, "NODELIST.338") || contains(names, "NODELIST.331") {
		t.Errorf("nodelist directory: %q (the new list only)", names)
	}
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func TestRouteTargets(t *testing.T) {
	e := newNodelistEnv(t)
	os.MkdirAll(filepath.Join(e.dir, "files", "nodelist"), 0o755)
	os.WriteFile(filepath.Join(e.dir, "files", "nodelist", "NODELIST.331"), testList(331, testBody...), 0o644)
	e.cfg.Routes = append([]Route{
		{Flavor: bso.Crash, Target: ViaHub, Patterns: []string{"2:5020/*", "2:5021/*"}},
		{Flavor: bso.Direct, Target: ViaBoss, Patterns: []string{"2:5030/*.*", "2:5083/85.*"}},
		{Flavor: bso.Hold, Target: ViaHost, Patterns: []string{"1:*"}},
		{Flavor: bso.Crash, Target: ViaNoRoute, Patterns: []string{"2:5040/*"}},
	}, e.cfg.Routes...)
	e.rebuild()
	if err := e.ts.UpdateNodelists(&Stats{}); err != nil {
		t.Fatal(err)
	}
	for dest, want := range map[string]string{
		"2:5020/200":  "2:5020/100 crash",   // its hub
		"2:5020/100":  "2:5020/100 crash",   // a hub itself
		"2:5021/7":    "2:5021/0 crash",     // not in the nodelist: its host
		"2:5030/1.4":  "2:5030/1 direct",    // a point: its boss
		"2:5083/85.5": "2:5083/85.5 direct", // our own point: itself
		"1:229/426":   "1:229/0 hold",       // its host
		"2:5040/3":    "2:5040/3 crash",     // directly
		"2:5083/85.1": "2:5083/85.1 direct", // a link reached by the boss route
		"2:9999/1":    "2:5083/444 normal",  // the default route
	} {
		l, f, err := e.ts.route(addr(dest))
		if err != nil {
			t.Errorf("%s: %v", dest, err)
			continue
		}
		if got := l.Addr.String() + " " + string(f); got != want {
			t.Errorf("%s goes to %s, want %s", dest, got, want)
		}
	}
}
