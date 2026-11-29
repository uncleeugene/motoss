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
