package toss

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uncleeugene/motoss/bso"
)

func TestHatch(t *testing.T) {
	e := newFileEnv(t)
	src := filepath.Join(e.dir, "nodediff.z48")
	os.WriteFile(src, []byte("diff 48"), 0o644)
	dir := filepath.Join(e.dir, "files", "nodediff")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "nodediff.z41"), []byte("old"), 0o644)

	st := &Stats{}
	err := e.ts.Hatch(Hatch{File: src, Area: "nodediff", Replaces: "nodediff.z*", Charset: "CP866",
		Desc: []string{"Нодлист", "zone 2"}}, st)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ts.Pack(st); err != nil {
		t.Fatal(err)
	}
	if st.Hatched != 1 || st.FilesForwarded != 3 {
		t.Errorf("hatched %d, sent %d (to all three links)", st.Hatched, st.FilesForwarded)
	}
	if _, err := os.Stat(src); err != nil {
		t.Error("the hatched file was moved, not copied")
	}
	if _, err := os.Stat(filepath.Join(dir, "nodediff.z41")); !os.IsNotExist(err) {
		t.Error("the replaced file is still there")
	}
	cp866 := "\x8d\xae\xa4\xab\xa8\xe1\xe2" // Нодлист
	bbs, _ := os.ReadFile(filepath.Join(dir, "files.bbs"))
	if string(bbs) != "nodediff.z48 "+cp866+"\r\n             zone 2\r\n" {
		t.Errorf("files.bbs: %q", bbs)
	}
	lines, tics := e.sentFiles("2:5083/444", bso.Normal)
	if len(lines) != 2 || lines[0] != filepath.Join(dir, "nodediff.z48") || len(tics) != 1 {
		t.Fatalf("flow file of 2:5083/444: %q", lines)
	}
	tk := tics[0]
	if tk.Origin != "2:5083/85" || tk.Replaces != "nodediff.z*" || tk.Desc[0] != cp866 || len(tk.LDesc) != 2 ||
		len(tk.Path) != 1 || !strings.HasPrefix(tk.Path[0], "2:5083/85 ") || tk.Pw != "TICPW" || tk.Size != 7 {
		t.Errorf("TIC: %+v", tk)
	}
	if want := "2:5083/85 2:5083/444 2:5083/1 2:5083/85.1"; strings.Join(tk.SeenBy, " ") != want {
		t.Errorf("Seenby %q, want %q", tk.SeenBy, want)
	}

	// Hatching the stored file itself again does not destroy it.
	if err := e.ts.Hatch(Hatch{File: filepath.Join(dir, "nodediff.z48"), Area: "NODEDIFF"}, &Stats{}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "nodediff.z48")); string(data) != "diff 48" {
		t.Errorf("stored file after hatching it in place: %q", data)
	}
}

func TestHatchPassthroughAndDiz(t *testing.T) {
	e := newFileEnv(t)
	src := filepath.Join(e.dir, "tool.zip")
	f, _ := os.Create(src)
	zw := zip.NewWriter(f)
	w, _ := zw.Create("FILE_ID.DIZ")
	w.Write([]byte("Tool 1.0\r\nDoes things\r\n\x1a"))
	zw.Close()
	f.Close()

	st := &Stats{}
	if err := e.ts.Hatch(Hatch{File: src, Area: "PASS.FILES"}, st); err != nil {
		t.Fatal(err)
	}
	e.ts.Pack(st)
	if _, err := os.Stat(filepath.Join(e.dir, "files", "pass.files")); !os.IsNotExist(err) {
		t.Error("a passthrough area got a directory")
	}
	lines, tics := e.sentFiles("2:5083/444", bso.Normal)
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "^"+filepath.Join(e.dir, "files", "passthrough")) || len(tics) != 1 {
		t.Fatalf("flow file: %q", lines)
	}
	if got := strings.Join(tics[0].LDesc, "|"); got != "Tool 1.0|Does things" || tics[0].Desc[0] != "Tool 1.0" {
		t.Errorf("description from FILE_ID.DIZ: %q", got)
	}
}

func TestHatchErrors(t *testing.T) {
	e := newFileEnv(t)
	ok := filepath.Join(e.dir, "a.zip")
	os.WriteFile(ok, []byte("a"), 0o644)
	spaced := filepath.Join(e.dir, "a b.zip")
	os.WriteFile(spaced, []byte("a"), 0o644)
	for name, h := range map[string]Hatch{
		"no area":   {File: ok, Area: "NO.SUCH"},
		"no file":   {File: filepath.Join(e.dir, "missing.zip"), Area: "NODEDIFF"},
		"directory": {File: e.dir, Area: "NODEDIFF"},
		"space":     {File: spaced, Area: "NODEDIFF"},
		"bad mask":  {File: ok, Area: "NODEDIFF", Replaces: "../*"},
	} {
		if err := e.ts.Hatch(h, &Stats{}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
