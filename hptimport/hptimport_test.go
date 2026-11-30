package hptimport

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uncleeugene/motoss/config"
)

func TestTokens(t *testing.T) {
	cases := map[string]string{
		`EchoArea ru.c-- /p -b squish -d "C minus minus" 2:5083/444 # comment`: `EchoArea|ru.c--|/p|-b|squish|-d|C minus minus|2:5083/444`,
		`# whole line`:            ``,
		`  name   Jazz Station  `: `name|Jazz|Station`,
		`password a#b`:            `password|a#b`,
	}
	for in, want := range cases {
		if got := strings.Join(tokens(in), "|"); got != want {
			t.Errorf("tokens(%q) = %q, want %q", in, got, want)
		}
	}
}

func write(t *testing.T, dir, name, content string) string {
	p := filepath.Join(dir, name)
	os.WriteFile(p, []byte(content), 0o644)
	return p
}

func TestImportSynthetic(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "links.cfg", `
link Uplink
aka 2:5083/444
password up4
areafixautocreate on
route normal 2:5083/444 *
link Point One
aka 2:5083/85.1
password pt1
pktpwd pkt1
echomailflavour hold
flavour hold
route hold 2:5083/85.1 2:5083/85.1
route normal boss 2:5083/85.?
`)
	main := write(t, dir, "husky.cfg", `
name Test Station
address 2:5083/85
inbound /in/unprot
protinbound /in
tempinbound /in/temp
outbound /out/outbound
msgbasedir /data/mail/echomail
netmailarea NETMAIL /data/netmail -b squish
badarea BAD /data/bad -b squish
dupearea DUPE /data/dupe -b squish
linkdefaults begin
allowemptypktpwd secure
areafixautocreate off
areafixautocreatedefaults -b squish -g FIDO -dupecheck del -dupehistory 14
linkdefaults end
robotsarea NETMAIL
include /etc/ftn/links.cfg
include /etc/ftn/fechoes.cfg
EchoArea ru.home /m/ru.home -b squish -g FIDO -dupecheck del -dupehistory 14 2:5083/444 2:5083/85.1
EchoArea fido.test passthrough -g FIDO -dupecheck del -dupehistory 14 -$m 200 2:5083/444 -r
EchoArea 1.my.mail /m/my -b squish
EchoArea fido.intl /m/intl -sbkeep(229/0 5020/1042) -sbkeepall 2:5083/444
`)
	res, err := Import(main, Options{Charset: "CP866"})
	if err != nil {
		t.Fatal(err)
	}
	c := res.Config
	if _, err := c.Toss(); err != nil {
		t.Fatalf("converted configuration is invalid: %v", err)
	}
	out, _ := c.Marshal()
	if _, err := config.Parse(out); err != nil {
		t.Fatalf("written YAML does not load: %v\n%s", err, out)
	}
	if len(c.Links) != 2 || c.Links[1].Password != "pkt1" || c.Links[1].EchoFlavor != "hold" || c.Links[0].AutoCreate == nil || !*c.Links[0].AutoCreate {
		t.Errorf("links %+v", c.Links)
	}
	if c.Links[1].AutoCreate != nil {
		t.Error("a setting equal to link_defaults was repeated on the link")
	}
	if c.LinkDefaults.AutoCreateArea == nil || c.LinkDefaults.AutoCreateArea.DupeCheck != "del" {
		t.Errorf("link defaults %+v", c.LinkDefaults)
	}
	// Two areas have no group, so the group is not a default.
	if c.AreaDefaults.Group != "" || c.EchoAreas[0].Group != "FIDO" || c.EchoAreas[3].Group != "" ||
		c.AreaDefaults.DupeCheck != "del" || c.AreaDefaults.DupeHistory != 14 || c.AreaDefaults.Charset != "CP866" {
		t.Errorf("area defaults %+v", c.AreaDefaults)
	}
	var bases []string
	for _, b := range res.Bases {
		bases = append(bases, b.Tag+"="+b.Path+":"+b.Format)
	}
	if got, want := strings.Join(bases, " "), "NETMAIL=/data/netmail:squish BAD=/data/bad:squish DUPE=/data/dupe:squish ru.home=/m/ru.home:squish 1.my.mail=/m/my:squish fido.intl=/m/intl:msg"; got != want {
		t.Errorf("bases\n got %s\nwant %s", got, want)
	}
	if intl := c.EchoAreas[3]; len(intl.SeenByKeep) != 2 || intl.SeenByKeep[1] != "5020/1042" || intl.SeenByKeepAll == nil || !*intl.SeenByKeepAll {
		t.Errorf("sbkeep import: %+v", intl)
	}
	if len(c.EchoAreas) != 4 || c.EchoAreas[2].DupeCheck != "off" || c.EchoAreas[1].MaxMessages != 200 {
		t.Errorf("areas %+v", c.EchoAreas)
	}
	if c.Paths.MessageBase != "/data/mail/msgbase.sqlite" || len(c.Routes) != 3 || c.Routes[2].Via != "boss" {
		t.Errorf("message base %q, routes %+v", c.Paths.MessageBase, c.Routes)
	}
	notes := strings.Join(res.Notes, "\n")
	if !c.EchoAreas[1].Passthrough || c.EchoAreas[0].Passthrough {
		t.Errorf("passthrough: %+v", c.EchoAreas[:2])
	}
	for _, want := range []string{"used " + filepath.Join(dir, "links.cfg"), "link option -r", "robotsarea", "fechoes.cfg not found"} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes lack %q:\n%s", want, notes)
		}
	}
	for _, secret := range []string{"up4", "pt1", "pkt1"} {
		if strings.Contains(notes, secret) {
			t.Fatal("a password appears in the notes")
		}
	}
}

// The real hpt configuration in ../pieces (not in git).
func TestImportRealConfig(t *testing.T) {
	path := "../pieces/husky.cfg"
	if _, err := os.Stat(path); err != nil {
		t.Skip("no ../pieces/husky.cfg")
	}
	res, err := Import(path, Options{Charset: "CP866"})
	if err != nil {
		t.Fatal(err)
	}
	c := res.Config
	tc, err := c.Toss()
	if err != nil {
		t.Fatalf("converted configuration is invalid: %v", err)
	}
	if len(res.Files) != 5 || c.System.Addresses[0] != "2:5083/85" || c.System.Name != "Jazz Station" {
		t.Errorf("files %d, system %+v", len(res.Files), c.System)
	}
	if len(tc.Links) != 6 || len(tc.Areas) != 42 || len(tc.Routes) != 6 {
		t.Errorf("%d links, %d areas, %d routes", len(tc.Links), len(tc.Areas), len(tc.Routes))
	}
	var withPassword, autocreate int
	for _, l := range tc.Links {
		if l.Password != "" {
			withPassword++
		}
		if l.AutoCreate {
			autocreate++
		}
	}
	if withPassword != 5 || autocreate != 2 || !strings.Contains(strings.Join(res.Notes, "\n"), "LoopBack") {
		t.Errorf("%d links with password, %d with autocreate", withPassword, autocreate)
	}
	// 42 areas, of which the passthrough ones have no base, plus the three
	// special areas.
	squish := 0
	for _, b := range res.Bases {
		if b.Format == "squish" && strings.HasPrefix(b.Path, "/home/ftn/") {
			squish++
		}
	}
	if squish != len(res.Bases) || squish < 3 {
		t.Errorf("%d bases, %d of them Squish under /home/ftn: %+v", len(res.Bases), squish, res.Bases)
	}
	if c.Areafix == nil || c.Areafix.FromName != "Areafix robot" || c.Areafix.HelpFile != "/home/ftn/.config/areafix.hlp" || c.Areafix.KeepRequests {
		t.Errorf("areafix from the robot blocks: %+v", c.Areafix)
	}
	for _, l := range tc.Links {
		// The areafix password is left out when it is the packet password,
		// motoss's default; either way there is one.
		if l.Addr.Point == 1 && ((l.AreafixPassword == "" && l.Password == "") || strings.Join(l.Groups, ",") != "LOCAL,FIDO") {
			t.Errorf("point 1 areafix password %q, groups %v", l.AreafixPassword, l.Groups)
		}
	}
	if c.CarbonCopy == nil || !strings.EqualFold(c.CarbonCopy.Area, "1.my.mail") || c.Areas.Netmail != "NETMAIL" {
		t.Errorf("carbon %+v, special %+v", c.CarbonCopy, c.Areas)
	}
	out, _ := c.Marshal()
	if _, err := config.Parse(out); err != nil {
		t.Fatalf("written YAML does not load: %v", err)
	}
	if strings.Contains(string(out), "our_aka") {
		t.Error("our_aka repeated although it is the main address")
	}
	for _, l := range tc.Links {
		if l.Password != "" && strings.Contains(strings.Join(res.Notes, "\n"), l.Password) {
			t.Fatal("a password appears in the notes")
		}
	}
	t.Logf("notes:\n%s", strings.Join(res.Notes, "\n"))
}

func TestImportFileEchoes(t *testing.T) {
	dir := t.TempDir()
	main := write(t, dir, "husky.cfg", `
address 2:5083/85
inbound /in/unprot
protinbound /in
tempinbound /in/temp
outbound /out/outbound
msgbasedir /data/mail/echomail
netmailarea NETMAIL /data/netmail -b squish
badarea BAD /data/bad -b squish
FileAreaBaseDir /data/files
PassFileAreaDir /data/files/pass
linkdefaults begin
filefixautocreatedefaults -g FILES
linkdefaults end
link Uplink
aka 2:5083/444
password up4
ticpwd tic4
fileEchoFlavour hold
filefixautocreate on
link Point
aka 2:5083/85.1
password sess1
pktpwd pkt1
FileArea NODEDIFF /data/files/nodediff -g FILES -d "Nodelist diffs" 2:5083/444 2:5083/85.1
FileArea MY.FILES /srv/myfiles -a 2:5083/85 -p 30 2:5083/444
FileArea FIDO.SOFT passthrough 2:5083/444 2:5083/85.1
EchoArea 85.talks /m/talks -b squish 2:5083/85.1
AnnounceSpool /var/spool/ann
AnnAreaTag 85.talks
AnnInclude *
AnnExclude FIDO.*
AnnSubj New files
AnnFrom Filefix Robot
AnnAddrFrom 2:5083/85.1
AnnFileRFrom on
AnnFileOrigin off
AnnAreaTag other.area
AnnSubj Ignored
`)
	res, err := Import(main, Options{})
	if err != nil {
		t.Fatal(err)
	}
	c := res.Config
	if _, err := c.Toss(); err != nil {
		t.Fatalf("converted configuration is invalid: %v", err)
	}
	if c.Paths.FileBase != "/data/files" || c.Paths.PassFileDir != "/data/files/pass" || len(c.FileAreas) != 3 {
		t.Fatalf("paths %+v, file areas %+v", c.Paths, c.FileAreas)
	}
	nd, my, soft := c.FileAreas[0], c.FileAreas[1], c.FileAreas[2]
	if nd.Path != "" || nd.Group != "FILES" || nd.Description != "Nodelist diffs" || len(nd.Links) != 2 {
		t.Errorf("NODEDIFF: %+v", nd)
	}
	if my.Path != "/srv/myfiles" || my.AKA != "" {
		t.Errorf("MY.FILES keeps its own path and drops the main address as aka: %+v", my)
	}
	if !soft.Passthrough || soft.Path != "" {
		t.Errorf("FIDO.SOFT: %+v", soft)
	}
	up, pt := c.Links[0], c.Links[1]
	if up.TicPassword != "tic4" || up.FileFlavor != "hold" || up.FileAutoCreate == nil || !*up.FileAutoCreate {
		t.Errorf("uplink: %+v", up)
	}
	// htick checks TICs against the session password, not pktpwd.
	if pt.Password != "pkt1" || pt.TicPassword != "sess1" {
		t.Errorf("point: password %q, tic password %q", pt.Password, pt.TicPassword)
	}
	if c.LinkDefaults.FileAutoCreateArea == nil || c.LinkDefaults.FileAutoCreateArea.Group != "FILES" || up.FileAutoCreateArea != nil {
		t.Errorf("file autocreate defaults: %+v, on the link %+v", c.LinkDefaults.FileAutoCreateArea, up.FileAutoCreateArea)
	}
	if a := c.FileAnnounce; a == nil || a.Area != "85.talks" || a.Include != nil || a.Exclude[0] != "FIDO.*" ||
		a.Subject != "New files" || a.From != "Filefix Robot" || !a.ShowFrom || a.ShowOrigin {
		t.Errorf("file announce: %+v", c.FileAnnounce)
	}
	notes := strings.Join(res.Notes, "\n")
	for _, want := range []string{"AnnAddrFrom is not converted", "only the first is converted"} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes lack %q:\n%s", want, notes)
		}
	}
	if my.PurgeDays != 30 {
		t.Errorf("MY.FILES purge days %d, want 30 (-p 30)", my.PurgeDays)
	}
	if notes := strings.Join(res.Notes, "\n"); strings.Contains(notes, "tic4") {
		t.Errorf("notes:\n%s", notes)
	}
}

func TestImportFilefix(t *testing.T) {
	dir := t.TempDir()
	main := write(t, dir, "husky.cfg", `
address 2:5083/85
inbound /in/unprot
protinbound /in
tempinbound /in/temp
outbound /out/outbound
msgbasedir /data/mail/echomail
netmailarea NETMAIL /data/netmail -b squish
badarea BAD /data/bad -b squish
robot default
killrequests no
robot areafix
fromname Areafix robot
robot filefix
fromname Filefix robot
helpfile /etc/ftn/filefix.hlp
link Uplink
aka 2:5083/444
password up4
filefixpwd ff4
link Point
aka 2:5083/85.1
password sess1
pktpwd pkt1
link Point Two
aka 2:5083/85.2
password pt2
filefixpwd pt2
`)
	res, err := Import(main, Options{})
	if err != nil {
		t.Fatal(err)
	}
	c := res.Config
	if _, err := c.Toss(); err != nil {
		t.Fatalf("converted configuration is invalid: %v", err)
	}
	if c.Filefix == nil || c.Filefix.FromName != "Filefix robot" || c.Filefix.HelpFile != "/etc/ftn/filefix.hlp" || !c.Filefix.KeepRequests {
		t.Errorf("filefix: %+v", c.Filefix)
	}
	if c.Areafix == nil || c.Areafix.FromName != "Areafix robot" || c.Areafix.HelpFile != "" || !c.Areafix.KeepRequests {
		t.Errorf("areafix: %+v", c.Areafix)
	}
	up, pt, pt2 := c.Links[0], c.Links[1], c.Links[2]
	if up.FilefixPassword != "ff4" {
		t.Errorf("uplink filefix password %q", up.FilefixPassword)
	}
	// fidoconfig gives robots the link password, not pktpwd.
	if pt.Password != "pkt1" || pt.AreafixPassword != "sess1" || pt.FilefixPassword != "sess1" {
		t.Errorf("point passwords: packet %q, areafix %q, filefix %q", pt.Password, pt.AreafixPassword, pt.FilefixPassword)
	}
	if pt2.FilefixPassword != "" {
		t.Errorf("a filefix password equal to the default was kept: %q", pt2.FilefixPassword)
	}
}

func TestImportNodelists(t *testing.T) {
	dir := t.TempDir()
	main := write(t, dir, "husky.cfg", `
address 2:5083/85
inbound /in/unprot
protinbound /in
tempinbound /in/temp
outbound /out/outbound
msgbasedir /data/mail/echomail
netmailarea NETMAIL /data/netmail -b squish
badarea BAD /data/bad -b squish
nodelistdir /data/nodelist
nodelist nodelist
fullupdate /data/fechoes/nodelisz
diffupdate /data/fechoes/nodediff/nodediff
nodelist r50pnt
fullupdate /data/fechoes/r50pnt
defaultzone 2
nodelist p24
nodelistformat points24
fullupdate /data/fechoes/p24
nodelist nothing
link Uplink
aka 2:5083/444
password up4
route crash hub 2:5020/*
route normal 2:5083/444 *
`)
	res, err := Import(main, Options{})
	if err != nil {
		t.Fatal(err)
	}
	c := res.Config
	if _, err := c.Toss(); err != nil {
		t.Fatalf("converted configuration is invalid: %v", err)
	}
	if c.Paths.NodelistDir != "/data/nodelist" || len(c.Nodelists) != 3 {
		t.Fatalf("nodelist dir %q, lists %+v", c.Paths.NodelistDir, c.Nodelists)
	}
	nl, pnt := c.Nodelists[0], c.Nodelists[1]
	if nl.Name != "nodelist" || nl.FullUpdate != "/data/fechoes/nodelisz" || nl.DiffUpdate != "/data/fechoes/nodediff/nodediff" || nl.Zone != 0 {
		t.Errorf("nodelist: %+v", nl)
	}
	if pnt.Name != "r50pnt" || pnt.FullUpdate != "/data/fechoes/r50pnt" || pnt.Zone != 2 {
		t.Errorf("r50pnt: %+v", pnt)
	}
	if len(c.Routes) != 2 || c.Routes[0].Via != "hub" {
		t.Errorf("routes %+v", c.Routes)
	}
	notes := strings.Join(res.Notes, "\n")
	for _, want := range []string{"p24 is in the Points24 format", "nodelist nothing has no fullupdate"} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes lack %q:\n%s", want, notes)
		}
	}
}
