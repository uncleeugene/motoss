package bundle

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The bundles we write must open with ordinary ZIP tools, which is what
// other tossers use.
func TestBundleOpensWithUnzip(t *testing.T) {
	unzip, err := exec.LookPath("unzip")
	if err != nil {
		t.Skip("no unzip")
	}
	bundles, _ := filepath.Glob("../pieces/*")
	dest := t.TempDir()
	var packets []string
	for _, b := range bundles {
		if IsBundleName(b) {
			res, err := Unpack(b, dest, Limits{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			packets = append(packets, res.Packets...)
		}
	}
	if len(packets) == 0 {
		t.Skip("no sample bundles in ../pieces")
	}
	out := filepath.Join(t.TempDir(), "abcd0001.sa0")
	if err := Add(out, packets[:3]); err != nil {
		t.Fatal(err)
	}
	if err := Add(out, packets[3:]); err != nil { // and appended to
		t.Fatal(err)
	}
	cmd := exec.Command(unzip, "-t", out)
	got, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("unzip -t: %v\n%s", err, got)
	}
	t.Logf("%s", got)
	x := t.TempDir()
	if got, err := exec.Command(unzip, "-q", out, "-d", x).CombinedOutput(); err != nil {
		t.Fatalf("unzip: %v %s", err, got)
	}
	for _, p := range packets {
		a, _ := os.ReadFile(p)
		b, err := os.ReadFile(filepath.Join(x, filepath.Base(p)))
		if err != nil || string(a) != string(b) {
			t.Errorf("%s differs after unzip", filepath.Base(p))
		}
	}
}
