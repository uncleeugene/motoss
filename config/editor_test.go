package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uncleeugene/motoss/ftn"
	"github.com/uncleeugene/motoss/toss"
)

const commented = `# My system. This comment must survive.
system:
  addresses: ["2:5083/85"] # main AKA
paths:
  secure_inbound: /in
  insecure_inbound: /in/u
  temp_inbound: /in/t
  outbound: /out/outbound
  temp_outbound: /out/t
  message_base: /m.sqlite
special_areas: {netmail: NETMAIL, bad: BAD, dupe: DUPE}
area_defaults: {group: FIDO, charset: CP866, dupe_check: del, dupe_history_days: 14}
links:
  - address: 2:5083/444
  - address: 2:5083/85.1
areas:
  # Russian home talk
  - tag: RU.HOME
    links: [2:5083/444, 2:5083/85.1]
  - tag: SU.GENERAL
`

func TestApplyKeepsComments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "motoss.yaml")
	os.WriteFile(path, []byte(commented), 0o600)
	c, _ := Parse([]byte(commented))
	pt := ftn.Addr{Zone: 2, Net: 5083, Node: 85, Point: 1}
	edits := c.EditsFor([]toss.Change{
		{Tag: "su.general", Link: pt, Subscribe: true},
		{Tag: "ru.home", Link: pt, Unsubscribe: true},
		{Tag: "RU.NEW", NewArea: &toss.Area{Tag: "RU.NEW", Group: "FIDO", Charset: "CP866", DupeCheck: toss.DupeMove, DupeHistory: 14,
			Links: []ftn.Addr{{Zone: 2, Net: 5083, Node: 444}}}},
	})
	if err := Apply(path, edits); err != nil {
		t.Fatal(err)
	}
	out, _ := os.ReadFile(path)
	s := string(out)
	for _, want := range []string{"# My system. This comment must survive.", "# main AKA", "# Russian home talk"} {
		if !strings.Contains(s, want) {
			t.Errorf("comment %q lost:\n%s", want, s)
		}
	}
	c2, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	tc, _ := c2.Toss()
	got := map[string]string{}
	for _, a := range tc.Areas {
		var l []string
		for _, x := range a.Links {
			l = append(l, x.String())
		}
		got[a.Tag] = strings.Join(l, ",") + "|" + string(a.DupeCheck)
	}
	if got["RU.HOME"] != "2:5083/444|del" || got["SU.GENERAL"] != "2:5083/85.1|del" || got["RU.NEW"] != "2:5083/444|move" {
		t.Errorf("after edits: %v\n%s", got, s)
	}
	// The new area only carries what differs from area_defaults.
	if strings.Contains(s[strings.Index(s, "RU.NEW"):], "charset") {
		t.Errorf("defaults repeated in the new area:\n%s", s)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("permissions %v", info.Mode().Perm())
	}
}

func TestApplyRefusesInvalidResult(t *testing.T) {
	path := filepath.Join(t.TempDir(), "motoss.yaml")
	os.WriteFile(path, []byte(commented), 0o600)
	// Subscribing a system that is not a link would make the file invalid.
	err := Apply(path, []Edit{{Tag: "RU.HOME", Link: "2:9999/1", Subscribe: true}})
	if err == nil || !strings.Contains(err.Error(), "not a link") {
		t.Fatalf("invalid edit: %v", err)
	}
	if data, _ := os.ReadFile(path); string(data) != commented {
		t.Error("file changed by a refused edit")
	}
	if err := Apply(path, []Edit{{Tag: "NO.SUCH", Link: "2:5083/444", Subscribe: true}}); err == nil {
		t.Error("edit of a missing area accepted")
	}
}

func TestApplyNewFileArea(t *testing.T) {
	path := filepath.Join(t.TempDir(), "motoss.yaml")
	text := strings.Replace(commented, "  message_base: /m.sqlite\n", "  message_base: /m.sqlite\n  file_base: /files\n", 1)
	os.WriteFile(path, []byte(text), 0o600)
	c, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	up := ftn.Addr{Zone: 2, Net: 5083, Node: 444}
	for i := 0; i < 2; i++ { // the second time changes nothing
		edits := c.EditsFor([]toss.Change{{Tag: "NODEDIFF", NewFileArea: &toss.FileArea{Tag: "NODEDIFF", Group: "FILES", Links: []ftn.Addr{up}}}})
		if err := Apply(path, edits); err != nil {
			t.Fatal(err)
		}
	}
	c2, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(c2.FileAreas) != 1 || c2.FileAreas[0].Tag != "NODEDIFF" || c2.FileAreas[0].Group != "FILES" || c2.FileAreas[0].Links[0] != "2:5083/444" {
		t.Errorf("file areas after the edit: %+v", c2.FileAreas)
	}
	if out, _ := os.ReadFile(path); !strings.Contains(string(out), "# Russian home talk") {
		t.Error("comments lost")
	}
}

func TestApplyFilefixSubscription(t *testing.T) {
	path := filepath.Join(t.TempDir(), "motoss.yaml")
	text := strings.Replace(commented, "  message_base: /m.sqlite\n", "  message_base: /m.sqlite\n  file_base: /files\n", 1) +
		"file_areas:\n  # Nodelist diffs\n  - tag: NODEDIFF\n    links: [2:5083/444]\n"
	os.WriteFile(path, []byte(text), 0o600)
	c, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	pt := ftn.Addr{Zone: 2, Net: 5083, Node: 85, Point: 1}
	// An echo area of the same name must not be touched.
	if err := Apply(path, c.EditsFor([]toss.Change{{Tag: "nodediff", Link: pt, Subscribe: true, File: true}})); err != nil {
		t.Fatal(err)
	}
	c2, _ := Load(path)
	if got := strings.Join(c2.FileAreas[0].Links, ","); got != "2:5083/444,2:5083/85.1" {
		t.Errorf("NODEDIFF links %q", got)
	}
	if out, _ := os.ReadFile(path); !strings.Contains(string(out), "# Nodelist diffs") {
		t.Error("comment lost")
	}
	if err := Apply(path, []Edit{{Tag: "RU.HOME", Link: "2:5083/444", Subscribe: true, File: true}}); err == nil || !strings.Contains(err.Error(), "file area RU.HOME") {
		t.Errorf("an echo area edited as a file area: %v", err)
	}
}
