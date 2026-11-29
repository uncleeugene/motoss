package bundle

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/uncleeugene/motoss/ftn"
	"github.com/uncleeugene/motoss/pkt"
)

func countMessages(t *testing.T, path string) int {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := pkt.NewReader(f)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	n := 0
	for {
		_, err := r.Next()
		if errors.Is(err, io.EOF) {
			return n
		}
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		n++
	}
}

func TestRealBundles(t *testing.T) {
	bundles, _ := filepath.Glob("../pieces/*")
	var real []string
	for _, b := range bundles {
		if IsBundleName(b) {
			real = append(real, b)
		}
	}
	if len(real) == 0 {
		t.Skip("no sample bundles in ../pieces")
	}
	dest := t.TempDir()
	msgs := 0
	for _, b := range real {
		if f, _ := DetectFile(b); f != FormatZIP {
			t.Errorf("%s: detected %s", b, f)
		}
		res, err := Unpack(b, dest, Limits{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Packets) != 1 || len(res.Skipped) != 0 {
			t.Errorf("%s: %d packets, skipped %v", b, len(res.Packets), res.Skipped)
		}
		for _, p := range res.Packets {
			msgs += countMessages(t, p)
		}
	}
	if msgs != 14 {
		t.Errorf("%d messages, want 14", msgs)
	}
	entries, _ := os.ReadDir(dest)
	if len(entries) != len(real) {
		t.Errorf("%d files left in the destination, want %d packets only", len(entries), len(real))
	}
}

func TestIsBundleName(t *testing.T) {
	for _, n := range []string{"0000ffac.FR0", "02812b00.tu0", "a.we9", "x/y/0636a100.su0", "12345678.MoZ"} {
		if !IsBundleName(n) {
			t.Errorf("%q not a bundle", n)
		}
	}
	for _, n := range []string{"6b090f4c.pkt", "0000ffac.flo", "0000ffac.fr", "0000ffac.xx0", ".fr0", "0000ffac.fr!", "0000ffac.fr01"} {
		if IsBundleName(n) {
			t.Errorf("%q taken for a bundle", n)
		}
	}
}

func TestDetect(t *testing.T) {
	cases := map[string]string{
		"PK\x03\x04rest":             FormatZIP,
		"\x60\xEA\x00\x00":           FormatARJ,
		"Rar!\x1A\x07\x00":           FormatRAR,
		"\x24\x00-lh5-xxxx":          FormatLHA,
		"7z\xBC\xAF\x27\x1C\x00\x04": Format7Z,
		"\x1F\x8B\x08":               FormatGZIP,
		"\x02\x00\x55\x00":           FormatUnknown,
		"":                           FormatUnknown,
	}
	for in, want := range cases {
		got, err := Detect(strings.NewReader(in))
		if err != nil || got != want {
			t.Errorf("Detect(%q) = %s, %v; want %s", in, got, err, want)
		}
	}
}

// writeZip builds a ZIP with the given entries (name -> content). Names
// ending in "@link" become symlink entries.
func writeZip(t *testing.T, path string, entries [][2]string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		name, content := e[0], e[1]
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		if strings.HasSuffix(name, "@link") {
			h.Name = strings.TrimSuffix(name, "@link")
			h.SetMode(os.ModeSymlink | 0o777)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(content))
	}
	zw.Close()
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUnpackRefusesHostileEntries(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "in")
	os.Mkdir(dest, 0o755)
	b := filepath.Join(dir, "evil.fr0")
	writeZip(t, b, [][2]string{
		{"../escaped.pkt", "x"},
		{"sub/inner.pkt", "x"},
		{`..\win.pkt`, "x"},
		{"C:abs.pkt", "x"},
		{"link.pkt@link", "/etc/passwd"},
		{"readme.txt", "hello"},
		{"GOOD.PKT", "packet bytes"},
	})
	res, err := Unpack(b, dest, Limits{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Packets) != 1 || len(res.Skipped) != 6 {
		t.Fatalf("packets %v, skipped %v", res.Packets, res.Skipped)
	}
	if data, _ := os.ReadFile(res.Packets[0]); string(data) != "packet bytes" {
		t.Errorf("content %q", data)
	}
	if _, err := os.Stat(filepath.Join(dir, "escaped.pkt")); err == nil {
		t.Fatal("entry escaped the destination")
	}
	if !strings.HasSuffix(res.Packets[0], ".pkt") || filepath.Dir(res.Packets[0]) != dest {
		t.Errorf("packet path %s", res.Packets[0])
	}
}

func onlyFiles(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestUnpackLimitsAndDamage(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "in")
	os.Mkdir(dest, 0o755)

	// Second packet over the per-packet limit: nothing at all is kept.
	b := filepath.Join(dir, "big.fr0")
	writeZip(t, b, [][2]string{{"a.pkt", "small"}, {"b.pkt", strings.Repeat("x", 5000)}})
	if _, err := Unpack(b, dest, Limits{MaxPacket: 1000}, nil); !errors.Is(err, errTooLarge) {
		t.Errorf("limit: %v", err)
	}
	if left := onlyFiles(t, dest); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}

	// An entry that claims to be small but inflates to much more.
	var raw bytes.Buffer
	fw, _ := flate.NewWriter(&raw, flate.BestCompression)
	fw.Write(bytes.Repeat([]byte{0}, 1<<20))
	fw.Close()
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	w, _ := zw.CreateRaw(&zip.FileHeader{Name: "bomb.pkt", Method: zip.Deflate, CompressedSize64: uint64(raw.Len()), UncompressedSize64: 10})
	w.Write(raw.Bytes())
	zw.Close()
	bomb := filepath.Join(dir, "bomb.fr0")
	os.WriteFile(bomb, zbuf.Bytes(), 0o644)
	if _, err := Unpack(bomb, dest, Limits{MaxPacket: 4096}, nil); err == nil {
		t.Error("lying size accepted")
	}
	if left := onlyFiles(t, dest); len(left) != 0 {
		t.Errorf("left behind after bomb: %v", left)
	}

	// Truncated archive.
	writeZip(t, b, [][2]string{{"a.pkt", strings.Repeat("abc", 1000)}})
	data, _ := os.ReadFile(b)
	os.WriteFile(b, data[:len(data)/2], 0o644)
	if _, err := Unpack(b, dest, Limits{}, nil); err == nil {
		t.Error("truncated bundle accepted")
	}

	// Unknown archiver.
	arj := filepath.Join(dir, "x.we0")
	os.WriteFile(arj, []byte("\x60\xEAarj data"), 0o644)
	var ue *UnsupportedError
	if _, err := Unpack(arj, dest, Limits{}, nil); !errors.As(err, &ue) || ue.Format != FormatARJ {
		t.Errorf("arj: %v", err)
	}
}

func TestExternalUnpacker(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	dir := t.TempDir()
	dest := filepath.Join(dir, "in")
	os.Mkdir(dest, 0o755)
	arj := filepath.Join(dir, "x.we0")
	os.WriteFile(arj, []byte("\x60\xEApretend packet"), 0o644)
	// Stands in for "unarj e $a $p": copies the archive as a packet and
	// also drops a non-packet file.
	ext := External{Command: "sh", Args: []string{"-c", `cp "$0" "$1/one.pkt" && echo x > "$1/file_id.diz"`, "$a", "$p"}}
	res, err := Unpack(arj, dest, Limits{}, map[string]Unpacker{FormatARJ: ext})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Packets) != 1 || len(res.Skipped) != 1 {
		t.Fatalf("packets %v skipped %v", res.Packets, res.Skipped)
	}
	if left := onlyFiles(t, dest); len(left) != 1 {
		t.Errorf("work directory left behind: %v", left)
	}
	failing := External{Command: "sh", Args: []string{"-c", "echo broken archive >&2; exit 3"}}
	if _, err := Unpack(arj, dest, Limits{}, map[string]Unpacker{FormatARJ: failing}); err == nil || !strings.Contains(err.Error(), "broken archive") {
		t.Errorf("failing unpacker: %v", err)
	}
}

func TestBaseName(t *testing.T) {
	from := ftn.Addr{Zone: 2, Net: 5083, Node: 85}
	p1 := BaseName(from, ftn.Addr{Zone: 2, Net: 5083, Node: 85, Point: 1})
	p2 := BaseName(from, ftn.Addr{Zone: 2, Net: 5083, Node: 85, Point: 2})
	if p1 == p2 || len(p1) != 8 || p1 != BaseName(from, ftn.Addr{Zone: 2, Net: 5083, Node: 85, Point: 1}) {
		t.Errorf("base names %s %s", p1, p2)
	}
}

func TestChoose(t *testing.T) {
	dir := t.TempDir()
	fri := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC) // a Friday
	c, err := Choose(dir, "abcd0001", fri, 1000)
	if err != nil || filepath.Base(c.Path) != "abcd0001.fr0" || c.Append {
		t.Fatalf("empty dir: %+v %v", c, err)
	}
	os.WriteFile(filepath.Join(dir, "ABCD0001.FR0"), nil, 0o644)                // sent and truncated
	os.WriteFile(filepath.Join(dir, "abcd0001.fr1"), make([]byte, 1000), 0o644) // full
	os.WriteFile(filepath.Join(dir, "ABCD0001.FR2"), make([]byte, 10), 0o644)   // room left
	c, _ = Choose(dir, "abcd0001", fri, 1000)
	if filepath.Base(c.Path) != "ABCD0001.FR2" || !c.Append {
		t.Fatalf("got %+v, want to append to ABCD0001.FR2", c)
	}
	os.WriteFile(filepath.Join(dir, "ABCD0001.FR2"), make([]byte, 2000), 0o644)
	c, _ = Choose(dir, "abcd0001", fri, 1000)
	if filepath.Base(c.Path) != "abcd0001.fr3" || c.Append {
		t.Fatalf("got %+v, want new abcd0001.fr3", c)
	}
	for _, ch := range Counters {
		os.WriteFile(filepath.Join(dir, "abcd0002.fr"+string(ch)), nil, 0o644)
	}
	if _, err := Choose(dir, "abcd0002", fri, 1000); err == nil {
		t.Error("all names used but no error")
	}
	if c, _ := Choose(dir, "abcd0001", fri.AddDate(0, 0, 2), 1000); filepath.Base(c.Path) != "abcd0001.su0" {
		t.Errorf("Sunday: %s", c.Path)
	}
}

func TestAddAndAppend(t *testing.T) {
	dir := t.TempDir()
	mk := func(name, content string) string {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(content), 0o644)
		return p
	}
	a, b := mk("aaaa0001.pkt", "first packet"), mk("bbbb0002.pkt", "second packet")
	bundlePath := filepath.Join(dir, "out", "abcd0001.fr0")
	os.Mkdir(filepath.Dir(bundlePath), 0o755)
	if err := Add(bundlePath, []string{a}); err != nil {
		t.Fatal(err)
	}
	// Appending, including a packet whose name is already in the bundle.
	sameName := filepath.Join(dir, "other")
	os.Mkdir(sameName, 0o755)
	dup := filepath.Join(sameName, "aaaa0001.pkt")
	os.WriteFile(dup, []byte("different packet, same name"), 0o644)
	if err := Add(bundlePath, []string{b, dup}); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(bundlePath)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	zr.Close()
	if strings.Join(names, ",") != "aaaa0001.pkt,bbbb0002.pkt,aaaa0001_1.pkt" {
		t.Fatalf("entries %v", names)
	}

	dest := t.TempDir()
	res, err := Unpack(bundlePath, dest, Limits{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range res.Packets {
		d, _ := os.ReadFile(p)
		got = append(got, string(d))
	}
	if strings.Join(got, "|") != "first packet|second packet|different packet, same name" {
		t.Errorf("contents %v", got)
	}

	// A failing Add leaves the bundle as it was and no temporary files.
	before, _ := os.ReadFile(bundlePath)
	if err := Add(bundlePath, []string{filepath.Join(dir, "missing.pkt")}); err == nil {
		t.Fatal("missing packet accepted")
	}
	after, _ := os.ReadFile(bundlePath)
	if !bytes.Equal(before, after) {
		t.Error("bundle changed by a failed Add")
	}
	if left := onlyFiles(t, filepath.Dir(bundlePath)); len(left) != 1 {
		t.Errorf("files in outbound: %v", left)
	}
}
