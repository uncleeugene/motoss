package config

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// writeNodeSources writes a node's three files, as a node has them today:
// the mailer's paths relative to its folder, the mailer's outbound the root
// and the tosser's its "outbound".
func writeNodeSources(t *testing.T) (dir string, src NodeSources, tosserPath string) {
	t.Helper()
	dir = t.TempDir()
	for _, d := range []string{"momail", "motoss", "moread"} {
		os.MkdirAll(filepath.Join(dir, d), 0o755)
	}
	files := map[string]string{
		"motoss/motoss.yaml": strings.ReplaceAll(`
system:
  name: Jazz Station
  sysop: Eugene Erokhin
  location: Almaty
  addresses: [2:5083/85, 2:5083/85.1]
paths:
  secure_inbound: DIR/inbound
  insecure_inbound: DIR/inbound/unprotected
  temp_inbound: DIR/inbound/temp
  outbound: DIR/outbound/outbound
  temp_outbound: DIR/outbound/temp
  message_base: DIR/mail/msgbase.sqlite
  nodelist_dir: DIR/nodelist
special_areas: {netmail: NETMAIL, bad: BAD, dupe: DUPE}
links:
  - address: 2:5083/444
    name: Peter Khanin
    password: secret
    areafix_password: afix
  - address: 2:5083/555
    password: pktpw
areas:
  - tag: RU.HOME
    links: [2:5083/444, 2:5083/555]
`, "DIR", dir),
		"momail/config.yaml": `
address: "2:5083/85.0"
system_name: Jazz Station
sysop: Eugene Erokhin
location: Almaty
port: 24554
log_file: ./logs/momail.log
secure_inbound: ../inbound
insecure_inbound: ../inbound/unprotected
temp_inbound: ../inbound/partial
outbound: ../outbound
nodelist_dir: ../nodelist
links:
  - address: 2:5083/444
    host: fido.example.org
    password: secret
  - address: 2:5083/555
    host: other.example.org
    password: a-long-session-password
  - address: 2:5020/1
    password: callme
`,
		"moread/moread.yaml": `
listen: 0.0.0.0:8090
message_base: ../mail/msgbase.sqlite
nodelist_index: ../nodelist/nodelist.sqlite
name: Eugene Erokhin
origin: Jazz Station
flags:
  poke: ../flags/moread.poke
`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) *NodeSource {
		p := filepath.Join(dir, name)
		b, _ := os.ReadFile(p)
		return &NodeSource{Data: b, Path: p}
	}
	return dir, NodeSources{Mailer: read("momail/config.yaml"), Tosser: read("motoss/motoss.yaml"), Reader: read("moread/moread.yaml")},
		filepath.Join(dir, "motoss/motoss.yaml")
}

func TestMakeNodeRoundTrip(t *testing.T) {
	dir, src, tosserPath := writeNodeSources(t)
	out, notes, err := MakeNode(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 0 {
		t.Errorf("notes for files that agree: %q", notes)
	}
	nodePath := filepath.Join(dir, "etc", "node.yaml")
	os.MkdirAll(filepath.Dir(nodePath), 0o755)
	os.WriteFile(nodePath, out, 0o600)

	// motoss reads the same configuration from the node file.
	want, err := Load(tosserPath)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Load(nodePath)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !reflect.DeepEqual(want, got) {
		t.Errorf("motoss reads another configuration.\nwant %+v\ngot  %+v\n%s", want, got, out)
	}

	// The shape of the file.
	var doc struct {
		Node struct {
			Sysop     string
			Addresses []string
		}
		Paths map[string]string
		Links []struct {
			Address  string
			Password string
			Mailer   map[string]any
			Tosser   map[string]any
		}
		Mailer map[string]any
		Tosser map[string]any
		Reader map[string]any
	}
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Node.Sysop != "Eugene Erokhin" || len(doc.Node.Addresses) != 2 {
		t.Errorf("node: %+v", doc.Node)
	}
	wantPaths := map[string]string{
		"secure_inbound":   filepath.Join(dir, "inbound"),
		"insecure_inbound": filepath.Join(dir, "inbound/unprotected"),
		"outbound":         filepath.Join(dir, "outbound"),
		"message_base":     filepath.Join(dir, "mail/msgbase.sqlite"),
		"nodelist_dir":     filepath.Join(dir, "nodelist"),
		"flags":            filepath.Join(dir, "flags"),
	}
	if !reflect.DeepEqual(doc.Paths, wantPaths) {
		t.Errorf("paths:\n got %v\nwant %v", doc.Paths, wantPaths)
	}
	if len(doc.Links) != 3 {
		t.Fatalf("links: %+v", doc.Links)
	}
	l0, l1, l2 := doc.Links[0], doc.Links[1], doc.Links[2]
	if l0.Password != "secret" || l0.Mailer["host"] != "fido.example.org" || l0.Tosser["areafix_password"] != "afix" || l0.Tosser["password"] != nil {
		t.Errorf("shared password link: %+v", l0)
	}
	if l1.Password != "a-long-session-password" || l1.Tosser["password"] != "pktpw" {
		t.Errorf("different passwords: %+v", l1)
	}
	if l2.Address != "2:5020/1" || l2.Tosser != nil || l2.Mailer == nil {
		t.Errorf("mailer-only link: %+v", l2)
	}
	// Moved keys are gone from the sections; the rest stays, absolute.
	for _, k := range []string{"address", "system_name", "sysop", "outbound", "secure_inbound", "links"} {
		if doc.Mailer[k] != nil {
			t.Errorf("mailer keeps %s", k)
		}
	}
	if doc.Mailer["log_file"] != filepath.Join(dir, "momail/logs/momail.log") || doc.Mailer["temp_inbound"] != filepath.Join(dir, "inbound/partial") {
		t.Errorf("mailer paths: %v %v", doc.Mailer["log_file"], doc.Mailer["temp_inbound"])
	}
	tp, _ := doc.Tosser["paths"].(map[string]any)
	if tp["temp_inbound"] != filepath.Join(dir, "inbound/temp") || tp["outbound"] != nil || tp["message_base"] != nil {
		t.Errorf("tosser paths: %v", tp)
	}
	for _, k := range []string{"message_base", "nodelist_index", "name", "flags"} {
		if doc.Reader[k] != nil {
			t.Errorf("reader keeps %s: %v", k, doc.Reader[k])
		}
	}
	if doc.Reader["listen"] != "0.0.0.0:8090" {
		t.Errorf("reader: %v", doc.Reader)
	}
}

func TestMakeNodeNotesDisagreements(t *testing.T) {
	dir, src, _ := writeNodeSources(t)
	src.Mailer.Data = []byte(strings.Replace(string(src.Mailer.Data), "sysop: Eugene Erokhin", "sysop: Someone Else", 1))
	src.Mailer.Data = []byte(strings.Replace(string(src.Mailer.Data), "outbound: ../outbound", "outbound: ../spool", 1))
	out, notes, err := MakeNode(src)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(notes, "\n")
	if !strings.Contains(all, "sysop differs") || !strings.Contains(all, "is not the default zone") {
		t.Errorf("notes: %s", all)
	}
	// Each program still reads what it had: the mailer its sysop, the
	// tosser its outbound.
	nodePath := filepath.Join(dir, "node.yaml")
	os.WriteFile(nodePath, out, 0o600)
	c, err := Load(nodePath)
	if err != nil {
		t.Fatal(err)
	}
	if c.Paths.Outbound != filepath.Join(dir, "outbound/outbound") {
		t.Errorf("tosser outbound: %s", c.Paths.Outbound)
	}
	if !strings.Contains(string(out), "sysop: Someone Else") {
		t.Errorf("the mailer lost its sysop:\n%s", out)
	}
}

func TestNodeConfigEdits(t *testing.T) {
	dir, src, _ := writeNodeSources(t)
	out, _, _ := MakeNode(src)
	nodePath := filepath.Join(dir, "node.yaml")
	os.WriteFile(nodePath, out, 0o600)
	// Areafix subscribes a link, and an area is created: only the tosser
	// section changes.
	err := Apply(nodePath, []Edit{
		{NewArea: &AreaConfig{Tag: "RU.NEW", Links: []string{"2:5083/444"}}},
		{Tag: "RU.NEW", Link: "2:5083/555", Subscribe: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(nodePath)
	var before, now map[string]any
	yaml.Unmarshal(out, &before)
	yaml.Unmarshal(after, &now)
	for _, k := range []string{"node", "paths", "links", "mailer", "reader"} {
		if !reflect.DeepEqual(before[k], now[k]) {
			t.Errorf("%s changed", k)
		}
	}
	c, err := Load(nodePath)
	if err != nil {
		t.Fatal(err)
	}
	var tags []string
	for _, a := range c.EchoAreas {
		tags = append(tags, a.Tag)
	}
	if strings.Join(tags, ",") != "RU.HOME,RU.NEW" {
		t.Errorf("areas after the edits: %v", tags)
	}
	if links := c.EchoAreas[1].Links; strings.Join(links, ",") != "2:5083/444,2:5083/555" {
		t.Errorf("RU.NEW links: %v", links)
	}
	// A link only the mailer knows cannot be subscribed: the edit is
	// refused and the file left as it was.
	if err := Apply(nodePath, []Edit{{Tag: "RU.HOME", Link: "2:5020/1", Subscribe: true}}); err == nil {
		t.Error("subscribed a mailer-only link")
	}
	if again, _ := os.ReadFile(nodePath); string(again) != string(after) {
		t.Error("a refused edit changed the file")
	}
}

func TestFromNodeChecks(t *testing.T) {
	for body, want := range map[string]string{
		"node: {name: x}\nnodes: {}\n": "unknown section",
		"node: {name: x}\nlinks:\n  - address: 2:1/1\n    password: muchtoolong\n    tosser: {}\n": "longer than the 8 characters",
		"node: {name: x}\ntosser:\n  links: []\n":                                                  "tosser.links",
	} {
		_, err := FromNode([]byte(body), "/etc/ftn/node.yaml")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", body, err, want)
		}
	}
}

func TestMakeNodeKeepsTosserAsItWas(t *testing.T) {
	// The tosser has no nodelist folder; the mailer has one. The tosser
	// must not gain it: it stays the mailer's.
	dir, src, tosserPath := writeNodeSources(t)
	src.Tosser.Data = []byte(strings.Replace(string(src.Tosser.Data), "  nodelist_dir: "+dir+"/nodelist\n", "", 1))
	os.WriteFile(tosserPath, src.Tosser.Data, 0o600)
	out, _, err := MakeNode(src)
	if err != nil {
		t.Fatal(err)
	}
	nodePath := filepath.Join(dir, "node.yaml")
	os.WriteFile(nodePath, out, 0o600)
	want, _ := Load(tosserPath)
	got, err := Load(nodePath)
	if err != nil || !reflect.DeepEqual(want, got) {
		t.Errorf("tosser changed: %v\nwant %+v\ngot  %+v", err, want.Paths, got.Paths)
	}
	if !strings.Contains(string(out), "mailer:\n") || !strings.Contains(string(out), "  nodelist_dir: "+filepath.Join(dir, "nodelist")) {
		t.Errorf("the mailer's nodelist folder is lost:\n%s", out)
	}
}

func TestFind(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	os.MkdirAll(filepath.Join(home, ".config", "ftn"), 0o755)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("MOTOSS_CONFIG", "")
	t.Setenv("FTN_CONFIG", "")
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	os.Chdir(dir)

	if _, err := Find(); err == nil {
		t.Error("found a configuration where there is none")
	}
	node := filepath.Join(home, ".config", "ftn", "node.yaml")
	os.WriteFile(node, []byte("node: {name: x}\n"), 0o600)
	if p, _ := Find(); p != node {
		t.Errorf("user's node configuration: %q", p)
	}
	os.WriteFile("motoss.yaml", []byte("system: {}\n"), 0o600)
	if p, _ := Find(); p != "motoss.yaml" {
		t.Errorf("own file here: %q", p)
	}
	t.Setenv("FTN_CONFIG", "/etc/ftn/other.yaml")
	if p, _ := Find(); p != "/etc/ftn/other.yaml" {
		t.Errorf("FTN_CONFIG: %q", p)
	}
	t.Setenv("MOTOSS_CONFIG", "/srv/motoss.yaml")
	if p, _ := Find(); p != "/srv/motoss.yaml" {
		t.Errorf("MOTOSS_CONFIG: %q", p)
	}
}

// The node configuration example must stay a working configuration.
func TestNodeExample(t *testing.T) {
	c, err := Load("../node.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if c.Paths.Outbound != "/home/ftn/outbound/outbound" || len(c.Links) != 2 || len(c.EchoAreas) != 2 || !c.SearchIndex {
		t.Errorf("example as motoss reads it: outbound %s, %d links, %d areas", c.Paths.Outbound, len(c.Links), len(c.EchoAreas))
	}
	if c.Links[1].Password != "pktpw" {
		t.Errorf("packet password of 2:5020/1: %q", c.Links[1].Password)
	}
}

// node.reference.yaml explains every setting: it must load, and every
// motoss key must be in it (set, or shown commented out).
func TestNodeReference(t *testing.T) {
	data, err := os.ReadFile("../node.reference.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Load("../node.reference.yaml")
	if err != nil {
		t.Fatalf("node.reference.yaml does not load: %v", err)
	}
	if _, err := c.Toss(); err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	collectKeys(reflect.TypeOf(Config{}), keys)
	for k := range keys {
		if !regexp.MustCompile(`(?m)^\s*(#\s*)?(- )?` + regexp.QuoteMeta(k) + `:`).Match(data) {
			t.Errorf("option %q is not in node.reference.yaml", k)
		}
	}
}
