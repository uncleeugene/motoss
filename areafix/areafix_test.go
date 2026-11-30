package areafix

import (
	"strconv"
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
	want := "Areafix reply: node change request|Areafix reply: list request|Areafix reply: linked request|Areafix reply: unlinked request|Areafix reply: help request"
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

func TestRescan(t *testing.T) {
	var calls []string
	r := req(
		"%RESCAN ru.home",      // all
		"%rescan RU.HOME 5",    // newest 5
		"%RESCAN ru.home R=7",  // newest 7
		"%RESCAN ru.home /R=3", // newest 3
		"%RESCAN ru.home 2 D",  // last 2 days
		"%RESCAN ru.home 10d",  // last 10 days
		"%RESCAN ru.husky",     // not linked
		"%RESCAN su.nosuch",    // not found
		"+ru.husky /R=4",       // subscribe and rescan
		"%RESCAN ru.*",         // pattern: linked ones only
		"%RESCAN",              // incomplete
	)
	r.Rescan = func(tag string, count, days int) (int, bool) {
		calls = append(calls, strings.ToUpper(tag)+" "+strconv.Itoa(count)+" "+strconv.Itoa(days))
		return 42, true
	}
	res := Process(r)
	want := "RU.HOME 0 0|RU.HOME 5 0|RU.HOME 7 0|RU.HOME 3 0|RU.HOME 0 2|RU.HOME 0 10|RU.HUSKY 4 0|RU.HOME 0 0|RU.HUSKY 0 0"
	if got := strings.Join(calls, "|"); got != want {
		t.Errorf("rescans:\n got %s\nwant %s", got, want)
	}
	text := res.Replies[0].Text
	for _, w := range []string{"rescanned 42 mails", "RU.HUSKY " + strings.Repeat(".", 41) + "  is not linked for rescan", "SU.NOSUCH", "not found", "added", "error line"} {
		if !strings.Contains(text, w) {
			t.Errorf("reply lacks %q:\n%s", w, text)
		}
	}
	// Without rescan support the request is answered, not ignored.
	if res := Process(req("%RESCAN ru.home")); !strings.Contains(res.Replies[0].Text, "rescan is not supported") {
		t.Errorf("no rescan support:\n%s", res.Replies[0].Text)
	}
}

func TestFilefixRobot(t *testing.T) {
	r := req("+su.general", "%HELP", "%LIST")
	r.Robot = "Filefix"
	res := Process(r)
	var subjects []string
	for _, rep := range res.Replies {
		subjects = append(subjects, rep.Subject)
	}
	if got := strings.Join(subjects, "|"); got != "Filefix reply: node change request|Filefix reply: help request|Filefix reply: list request" {
		t.Errorf("subjects %q", got)
	}
	if !strings.Contains(res.Replies[1].Text, "%RESEND") {
		t.Errorf("filefix help does not mention %%RESEND:\n%s", res.Replies[1].Text)
	}
	if v := SecurityViolation("Filefix", "password error"); v.Subject != "Filefix reply: security violation" {
		t.Errorf("violation subject %q", v.Subject)
	}
}

func TestResend(t *testing.T) {
	var asked []string
	r := req("%RESEND nodediff.z48 ru.home", "%resend a.zip RU.HUSKY", "%RESEND a.zip 85.talks", "%RESEND a.zip no.such", "%RESEND only-one")
	r.Resend = func(file, tag string) string { asked = append(asked, file+"@"+tag); return "sent" }
	res := Process(r)
	if strings.Join(asked, " ") != "nodediff.z48@ru.home" {
		t.Errorf("resend asked for %q", asked)
	}
	text := res.Replies[0].Text
	for _, want := range []string{"nodediff.z48 RU.HOME", "sent", "a.zip RU.HUSKY", "is not linked for resend", "no access", "NO.SUCH", "not found", "error line"} {
		if !strings.Contains(text, want) {
			t.Errorf("reply lacks %q:\n%s", want, text)
		}
	}
	r.Resend = nil
	if text := Process(req("%RESEND x ru.home")).Replies[0].Text; !strings.Contains(text, "resend is not supported") {
		t.Errorf("without Resend:\n%s", text)
	}
}
