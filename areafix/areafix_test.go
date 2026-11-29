package areafix

import (
	"strings"
	"testing"
)

func req(lines ...string) Request {
	return Request{
		Lines:  lines,
		Groups: []string{"FIDO"},
		System: "2:5083/85", Link: "2:5083/85.1",
		Areas: []Area{
			{Tag: "ru.home", Group: "FIDO", Linked: true, Description: "Дом"},
			{Tag: "ru.husky", Group: "FIDO"},
			{Tag: "ru.husky.devel", Group: "FIDO"},
			{Tag: "su.general", Group: "FIDO"},
			{Tag: "85.talks", Group: "LOCAL"},
		},
	}
}

func changes(r Result) string {
	var s []string
	for _, c := range r.Changes {
		s = append(s, map[bool]string{true: "+", false: "-"}[c.Subscribe]+c.Tag)
	}
	return strings.Join(s, " ")
}

func TestSubscribeUnsubscribe(t *testing.T) {
	r := Process(req("+RU.HUSKY", "su.general", "-ru.home", "+ru.home", "-su.chainik", "+85.talks", "ru.nosuch"))
	if got := changes(r); got != "+ru.husky +su.general -ru.home +ru.home" {
		t.Errorf("changes %q", got)
	}
	if len(r.Replies) != 1 || r.Replies[0].Subject != "Areafix reply: node change request" {
		t.Fatalf("replies %+v", r.Replies)
	}
	text := r.Replies[0].Text
	for _, want := range []string{
		" RU.HUSKY " + strings.Repeat(".", 41) + "  added\r",
		" SU.GENERAL ", "  unlinked\r", " SU.CHAINIK ", "  not found\r",
		" 85.TALKS ", "  no access\r", " RU.NOSUCH ",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("reply lacks %q:\n%s", want, text)
		}
	}
}

func TestWildcardsAndTearline(t *testing.T) {
	r := Process(req("+ru.husky*", "+ru.*", "--- GoldED+", "+su.general"))
	if got := changes(r); got != "+ru.husky +ru.husky.devel" {
		t.Errorf("changes %q (ru.home was linked already; nothing after the tearline)", got)
	}
	if !strings.Contains(r.Replies[0].Text, " RU.* ") || !strings.Contains(r.Replies[0].Text, "already linked") {
		t.Errorf("reply:\n%s", r.Replies[0].Text)
	}
	r = Process(req("-*"))
	if got := changes(r); got != "-ru.home" {
		t.Errorf("unlink all: %q", got)
	}
}

func TestListingCommands(t *testing.T) {
	r := Process(req("%LIST", "%query", "%Unlinked", "%HELP", "%rescan ru.home", "%bogus", "~ru.home", "ru.home /R"))
	subjects := []string{}
	for _, rep := range r.Replies {
		subjects = append(subjects, rep.Subject)
	}
	want := "Areafix reply: node change request|Areafix reply: list request|Areafix reply: linked request|Areafix reply: unlinked request|Areafix reply: help request|Areafix reply: rescan request"
	if strings.Join(subjects, "|") != want {
		t.Fatalf("subjects:\n%s", strings.Join(subjects, "\n"))
	}
	list := r.Replies[1].Text
	if !strings.Contains(list, "* RU.HOME") || !strings.Contains(list, "  RU.HUSKY") || strings.Contains(list, "85.TALKS") || !strings.Contains(list, "4 area(s)") {
		t.Errorf("list (no LOCAL areas for a FIDO-only link):\n%s", list)
	}
	for _, l := range strings.Split(list, "\r") {
		if strings.HasSuffix(l, " ") {
			t.Errorf("trailing space in %q", l)
		}
	}
	if q := r.Replies[2].Text; !strings.Contains(q, "RU.HOME") || strings.Contains(q, "RU.HUSKY") {
		t.Errorf("query:\n%s", q)
	}
	nc := r.Replies[0].Text
	for _, want := range []string{"%bogus", "error line", "delete not allowed", "rescan is not supported", "already linked"} {
		if !strings.Contains(nc, want) {
			t.Errorf("node change reply lacks %q:\n%s", want, nc)
		}
	}
}

func TestNoCommandsNoChangeReply(t *testing.T) {
	r := Process(req("", "%list"))
	if len(r.Replies) != 1 || r.Replies[0].Subject != "Areafix reply: list request" {
		t.Errorf("replies %+v", r.Replies)
	}
}
