package config

import (
	"strings"
	"testing"

	"github.com/uncleeugene/motoss/bso"
	"github.com/uncleeugene/motoss/msgbase"
	"github.com/uncleeugene/motoss/toss"
)

const sample = `
system:
  name: Jazz Station
  addresses: ["2:5083/85"]
paths:
  secure_inbound: /ftn/in
  insecure_inbound: /ftn/in/unprotected
  temp_inbound: /ftn/in/temp
  outbound: /ftn/out/outbound
  temp_outbound: /ftn/out/temp
  message_base: /ftn/msgbase.sqlite
special_areas: {netmail: NETMAIL, bad: BAD, dupe: DUPE}
carbon_copy: {to: [Eugene Erokhin], area: 1.MY.MAIL}
link_defaults:
  allow_empty_pkt_password: true
  autocreate: false
  autocreate_area: {group: FIDO, dupe_check: del, dupe_history_days: 14}
area_defaults: {group: FIDO, charset: cp866, dupe_check: del, dupe_history_days: 14}
links:
  - address: 2:5083/444
    password: secret
    autocreate: true
  - address: 2:5083/85.1
    password: pt1
    echo_flavor: hold
    netmail_flavor: hold
    allow_empty_pkt_password: false
areas:
  - tag: RU.HOME
    links: [2:5083/444, 2:5083/85.1]
  - tag: 1.MY.MAIL
    type: local
    dupe_check: "off"
    purge_days: 30
routes:
  - {flavor: hold, via: 2:5083/85.1, to: ["2:5083/85.1"]}
  - {flavor: normal, via: 2:5083/444, to: ["*"]}
`

func TestParseSample(t *testing.T) {
	c, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	tc, err := c.Toss()
	if err != nil {
		t.Fatal(err)
	}
	up, pt := tc.Links[0], tc.Links[1]
	if !up.AllowEmptyPktPwd || !up.AutoCreate || up.EchoFlavor != bso.Normal || up.AutoCreateArea.DupeCheck != toss.DupeDelete || up.AutoCreateArea.Group != "FIDO" {
		t.Errorf("uplink with defaults: %+v", up)
	}
	if pt.AllowEmptyPktPwd || pt.AutoCreate || pt.EchoFlavor != bso.Hold || pt.NetFlavor != bso.Hold {
		t.Errorf("point overriding defaults: %+v", pt)
	}
	home, mine := tc.Areas[0], tc.Areas[1]
	if home.Kind != msgbase.Echo || home.Charset != "CP866" || home.DupeCheck != toss.DupeDelete || home.DupeHistory != 14 || len(home.Links) != 2 {
		t.Errorf("RU.HOME: %+v", home)
	}
	if mine.Kind != msgbase.Local || mine.DupeCheck != toss.DupeOff || mine.PurgeDays != 30 {
		t.Errorf("1.MY.MAIL: %+v", mine)
	}
	if len(tc.Routes) != 2 || tc.Routes[1].Patterns[0] != "*" || tc.CarbonArea != "1.MY.MAIL" {
		t.Errorf("routes %+v", tc.Routes)
	}
	// Marshal and parse again: the same configuration.
	out, err := c.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	c2, err := Parse(out)
	if err != nil {
		t.Fatalf("re-parse: %v\n%s", err, out)
	}
	tc2, _ := c2.Toss()
	if len(tc2.Links) != 2 || len(tc2.Areas) != 2 || tc2.Links[0].Password != "secret" {
		t.Error("marshal round trip lost settings")
	}
}

func TestValidationReportsEverything(t *testing.T) {
	bad := strings.NewReplacer(
		"2:5083/444\n    password: secret", "2:5083/444\n    password: muchtoolongpassword",
		"to: [\"2:5083/85.1\"]", "to: []",
		"tag: 1.MY.MAIL", "tag: ru.home",
		"via: 2:5083/444", "via: 2:9999/9",
		"echo_flavor: hold", "echo_flavor: slow",
		"links: [2:5083/444, 2:5083/85.1]", "links: [2:5083/444, 2:5083/85.7]",
	).Replace(sample)
	_, err := Parse([]byte(bad))
	if err == nil {
		t.Fatal("bad configuration accepted")
	}
	for _, want := range []string{"at most 8 characters", "no destinations", "used twice", "2:9999/9 is not a link", "unknown flavor", "2:5083/85.7 is not a link"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%v", want, err)
		}
	}
	if _, err := Parse([]byte(sample + "\nunknown_key: 1\n")); err == nil || !strings.Contains(err.Error(), "unknown_key") {
		t.Errorf("unknown key: %v", err)
	}
}

const fileEchoes = `
paths:
  file_base: /ftn/files
link_defaults:
  file_autocreate_area: {group: FILES}
file_areas:
  - tag: NODEDIFF
    aka: 2:5083/85
    links: [2:5083/444, 2:5083/85.1]
  - tag: FIDO.SOFT
    passthrough: true
    links: [2:5083/444]
`

// sampleWith adds the YAML in extra to sample, merging the paths and
// link_defaults sections.
func sampleWith(extra string) string {
	s := sample
	for _, sec := range []string{"paths:\n", "link_defaults:\n", "routes:\n"} {
		i := strings.Index(extra, sec)
		if i < 0 {
			continue
		}
		end := i + len(sec)
		for end < len(extra) && strings.HasPrefix(extra[end:], "  ") {
			end += strings.Index(extra[end:], "\n") + 1
		}
		s = strings.Replace(s, sec, extra[i:end], 1)
		extra = extra[:i] + extra[end:]
	}
	return s + extra
}

func TestFileAreas(t *testing.T) {
	c, err := Parse([]byte(sampleWith(fileEchoes + "\n# per link\n")))
	if err != nil {
		t.Fatal(err)
	}
	tc, _ := c.Toss()
	if tc.FileBase != "/ftn/files" || len(tc.FileAreas) != 2 {
		t.Fatalf("file areas: %+v", tc)
	}
	nd, soft := tc.FileAreas[0], tc.FileAreas[1]
	if nd.Tag != "NODEDIFF" || nd.AKA.String() != "2:5083/85" || len(nd.Links) != 2 || nd.Passthrough || !soft.Passthrough {
		t.Errorf("areas: %+v %+v", nd, soft)
	}
	if up := tc.Links[0]; up.FileAutoCreateArea.Group != "FILES" || up.FileFlavor != bso.Normal {
		t.Errorf("link defaults not applied: %+v", up)
	}
}

func TestFileAreaErrors(t *testing.T) {
	for name, c := range map[string]struct{ yaml, want string }{
		"no file_base": {"file_areas:\n  - tag: X\n", "file_base is not set"},
		"twice":        {"paths:\n  file_base: /f\nfile_areas:\n  - tag: X\n  - tag: x\n", "used twice"},
		"not a link":   {"paths:\n  file_base: /f\nfile_areas:\n  - tag: X\n    links: [2:9999/1]\n", "not a link"},
		"pass path":    {"paths:\n  file_base: /f\nfile_areas:\n  - tag: X\n    passthrough: true\n    path: /x\n", "has no path"},
		"slash":        {"paths:\n  file_base: /f\nfile_areas:\n  - tag: ../X\n", "cannot contain"},
	} {
		_, err := Parse([]byte(sampleWith(c.yaml)))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

func TestFileAnnounce(t *testing.T) {
	c, err := Parse([]byte(sampleWith(fileEchoes + "file_announce:\n  area: ru.home\n  exclude: [FIDO.*]\n  show_from: true\n")))
	if err != nil {
		t.Fatal(err)
	}
	tc, _ := c.Toss()
	fa := tc.FileAnnounce
	if fa == nil || fa.Area != "ru.home" || fa.Spool != "/ftn/file-announce.jsonl" || !fa.ShowFrom || fa.Exclude[0] != "FIDO.*" {
		t.Errorf("file announce: %+v", fa)
	}
	for name, c := range map[string]struct{ yaml, want string }{
		"no area":      {"file_announce:\n  subject: x\n", "file_announce.area is not set"},
		"unknown area": {"file_announce:\n  area: NO.SUCH\n", "is not an area"},
	} {
		if _, err := Parse([]byte(sampleWith(c.yaml))); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

func TestNodelistsAndRouteTargets(t *testing.T) {
	ok := "paths:\n  nodelist_dir: /ftn/nodelist\nnodelists:\n  - name: NODELIST\n    full_update: /ftn/files/nodelist\n" +
		"routes:\n  - {flavor: crash, via: HUB, to: [\"2:5020/*\"]}\n  - {flavor: direct, via: boss, to: [\"2:*.*\"]}\n"
	c, err := Parse([]byte(sampleWith(ok)))
	if err != nil {
		t.Fatal(err)
	}
	tc, _ := c.Toss()
	if tc.NodelistDir != "/ftn/nodelist" || len(tc.Nodelists) != 1 || tc.IndexPath() != "/ftn/nodelist/nodelist.sqlite" {
		t.Errorf("nodelists %+v", tc.Nodelists)
	}
	if r := tc.Routes[0]; r.Target != toss.ViaHub || r.Flavor != bso.Crash || tc.Routes[1].Target != toss.ViaBoss {
		t.Errorf("hub route %+v", r)
	}
	for name, c := range map[string]struct{ yaml, want string }{
		"hub without nodelist": {"routes:\n  - {flavor: crash, via: hub, to: [\"*\"]}\n", "via hub needs a nodelist"},
		"unknown target":       {"routes:\n  - {flavor: crash, via: hubb, to: [\"*\"]}\n", "or host, hub, boss, noroute"},
		"no nodelist_dir":      {"nodelists:\n  - name: NODELIST\n    full_update: /x\n", "paths.nodelist_dir is not set"},
		"no updates":           {"paths:\n  nodelist_dir: /n\nnodelists:\n  - name: NODELIST\n", "give full_update, diff_update or both"},
		"name with extension":  {"paths:\n  nodelist_dir: /n\nnodelists:\n  - name: NODELIST.331\n    full_update: /x\n", "without extension"},
		"bad charset":          {"paths:\n  nodelist_dir: /n\nnodelists:\n  - name: N\n    full_update: /x\n    charset: EBCDIC\n", "not known"},
	} {
		if _, err := Parse([]byte(sampleWith(c.yaml))); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}
