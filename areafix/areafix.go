// Package areafix processes areafix and filefix requests the way hpt and
// htick do: netmail to a robot name whose subject is the link's password,
// with one command per line. It decides what changes and what to reply;
// applying the changes and sending the replies is the caller's work.
package areafix

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Area is an area as one link sees it.
type Area struct {
	Tag         string
	Description string
	Group       string
	Linked      bool
}

// Request is an areafix or filefix request from a link.
type Request struct {
	// Robot names the robot in replies: "Areafix" (the default) or
	// "Filefix".
	Robot string
	// Lines are the message body lines, kludges removed.
	Lines []string
	// Groups the link may access; empty means all.
	Groups []string
	// Areas are the echo areas of the system with their link state.
	Areas []Area
	// System and Link addresses, for the reply texts.
	System, Link string
	// Help is the help text (hpt's helpfile); empty uses a built-in one.
	Help string
	// Rescan sends the area's messages to the link again: the newest count
	// of them, or those of the last days days (both 0: all). It returns how
	// many it sent, or ok=false if the area cannot be rescanned. Nil means
	// rescan is not supported.
	Rescan func(tag string, count, days int) (sent int, ok bool)
	// Resend sends a file of a file area to the link again (htick
	// %RESEND) and returns the status for the reply. Nil means resend is
	// not supported.
	Resend func(file, tag string) (status string)
}

func (r Request) robot() string {
	if r.Robot == "" {
		return "Areafix"
	}
	return r.Robot
}

// Change is a subscription change to apply.
type Change struct {
	Tag       string
	Subscribe bool
}

// Reply is one reply message.
type Reply struct {
	Subject string
	Text    string // lines separated by "\r"
}

// Result is what a request does.
type Result struct {
	Changes []Change
	Replies []Reply
}

// SecurityViolation is the reply of a robot ("Areafix", "Filefix") to a
// request with a wrong password (or from a system that is not a link), as
// hpt sends it.
func SecurityViolation(robot, reason string) Reply {
	return Reply{Subject: robot + " reply: security violation", Text: " \r " + reason + "\r"}
}

// line formats a result line as hpt does: " TAG ....  status".
func line(tag, status string) string {
	dots := 49 - len(tag)
	if dots < 1 {
		dots = 1
	}
	return " " + tag + " " + strings.Repeat(".", dots) + "  " + status
}

func accessible(a Area, groups []string) bool {
	if len(groups) == 0 || a.Group == "" {
		return true
	}
	for _, g := range groups {
		if strings.EqualFold(g, a.Group) {
			return true
		}
	}
	return false
}

func pattern(p string) *regexp.Regexp {
	q := regexp.QuoteMeta(p)
	q = strings.ReplaceAll(strings.ReplaceAll(q, `\*`, ".*"), `\?`, ".")
	return regexp.MustCompile("(?i)^" + q + "$")
}

// Process runs the commands of a request.
func Process(req Request) Result {
	var res Result
	areas := append([]Area(nil), req.Areas...)
	sort.Slice(areas, func(i, j int) bool { return strings.ToUpper(areas[i].Tag) < strings.ToUpper(areas[j].Tag) })
	var changes []string // the node change report

	for _, raw := range req.Lines {
		cmd := strings.TrimSpace(raw)
		switch {
		case cmd == "":
			continue
		case strings.HasPrefix(cmd, "---"):
			goto done // tearline: end of commands
		case strings.HasPrefix(cmd, "* Origin:"):
			continue
		case len(cmd) >= 7 && strings.EqualFold(cmd[:7], "%rescan"):
			f := strings.Fields(cmd[7:])
			if len(f) == 0 {
				changes = append(changes, line(cmd, "error line"))
				continue
			}
			count, days := rescanAmount(f[1:])
			changes = append(changes, rescan(areas, req, f[0], count, days)...)
		case len(cmd) >= 7 && strings.EqualFold(cmd[:7], "%resend"):
			changes = append(changes, resend(areas, req, strings.Fields(cmd[7:]))...)
		case strings.HasPrefix(cmd, "%"):
			if r, ok := percent(cmd, areas, req); ok {
				res.Replies = append(res.Replies, r)
			} else {
				changes = append(changes, line(cmd, "error line"))
			}
		case strings.HasPrefix(cmd, "~"):
			changes = append(changes, line(strings.TrimSpace(cmd[1:]), "delete not allowed"))
		case strings.HasPrefix(cmd, "-"):
			changes = append(changes, edit(&res, areas, req.Groups, strings.TrimSpace(cmd[1:]), false)...)
		default:
			tag := strings.TrimPrefix(cmd, "+")
			if f := strings.Fields(tag); len(f) > 1 {
				// "AREA /R", "AREA /R=n" or "AREA R=n": subscribe and rescan.
				tag = f[0]
				changes = append(changes, edit(&res, areas, req.Groups, tag, true)...)
				count, days := rescanAmount(f[1:])
				changes = append(changes, rescan(areas, req, tag, count, days)...)
				continue
			}
			changes = append(changes, edit(&res, areas, req.Groups, strings.TrimSpace(tag), true)...)
		}
	}
done:
	if len(changes) > 0 {
		text := "Following is the summary from " + req.System + " about your request:\r\r" + strings.Join(changes, "\r") + "\r"
		res.Replies = append([]Reply{{Subject: req.robot() + " reply: node change request", Text: text}}, res.Replies...)
	}
	return res
}

// rescanAmount reads hpt's rescan arguments: "/R", "/R=n", "R=n", "n"
// (the newest n messages) or "n D" / "nD" (the last n days).
func rescanAmount(args []string) (count, days int) {
	s := strings.ToUpper(strings.Join(args, ""))
	s = strings.TrimPrefix(s, "/R")
	s = strings.TrimPrefix(s, "R")
	s = strings.TrimPrefix(s, "=")
	daysUnit := strings.HasSuffix(s, "D")
	n, err := strconv.Atoi(strings.TrimSuffix(s, "D"))
	if err != nil || n < 0 {
		return 0, 0
	}
	if daysUnit {
		return 0, n
	}
	return n, 0
}

// resend handles "%RESEND <file> <area>": the area must be one the link
// is subscribed to.
func resend(areas []Area, req Request, args []string) []string {
	if len(args) != 2 {
		return []string{line("%RESEND "+strings.Join(args, " "), "error line")}
	}
	file, tag := args[0], args[1]
	what := file + " " + strings.ToUpper(tag)
	if req.Resend == nil {
		return []string{line(what, "resend is not supported")}
	}
	for _, a := range areas {
		if !strings.EqualFold(a.Tag, tag) {
			continue
		}
		if !accessible(a, req.Groups) {
			return []string{line(what, "no access")}
		}
		if !a.Linked {
			return []string{line(what, "is not linked for resend")}
		}
		return []string{line(what, req.Resend(file, a.Tag))}
	}
	return []string{line(strings.ToUpper(tag), "not found")}
}

// rescan resends the linked areas matching tag.
func rescan(areas []Area, req Request, tag string, count, days int) []string {
	re := pattern(tag)
	wild := strings.ContainsAny(tag, "*?")
	var out []string
	matched := false
	for _, a := range areas {
		if !re.MatchString(a.Tag) || !accessible(a, req.Groups) {
			continue
		}
		matched = true
		name := strings.ToUpper(a.Tag)
		switch {
		case !a.Linked:
			if !wild {
				out = append(out, line(name, "is not linked for rescan"))
			}
		case req.Rescan == nil:
			out = append(out, line(name, "rescan is not supported"))
		default:
			if n, ok := req.Rescan(a.Tag, count, days); ok {
				out = append(out, line(name, fmt.Sprintf("rescanned %d mails", n)))
			} else {
				out = append(out, line(name, "rescan is not supported"))
			}
		}
	}
	if !matched {
		out = append(out, line(strings.ToUpper(tag), "not found"))
	}
	return out
}

// edit subscribes or unsubscribes the areas matching tag (with wildcards).
func edit(res *Result, areas []Area, groups []string, tag string, subscribe bool) []string {
	if tag == "" {
		return []string{line("", "error line")}
	}
	re := pattern(tag)
	wild := strings.ContainsAny(tag, "*?")
	var out []string
	matched := false
	for i := range areas {
		a := &areas[i]
		if !re.MatchString(a.Tag) {
			continue
		}
		matched = true
		name := strings.ToUpper(a.Tag)
		switch {
		case !accessible(*a, groups):
			if !wild {
				out = append(out, line(name, "no access"))
			}
		case subscribe && a.Linked:
			if !wild {
				out = append(out, line(name, "already linked"))
			}
		case subscribe:
			a.Linked = true
			res.Changes = append(res.Changes, Change{Tag: a.Tag, Subscribe: true})
			out = append(out, line(name, "added"))
		case !a.Linked:
			if !wild {
				out = append(out, line(name, "not linked"))
			}
		default:
			a.Linked = false
			res.Changes = append(res.Changes, Change{Tag: a.Tag, Subscribe: false})
			out = append(out, line(name, "unlinked"))
		}
	}
	switch {
	case !matched:
		out = append(out, line(strings.ToUpper(tag), "not found"))
	case wild && len(out) == 0 && subscribe:
		out = append(out, line(strings.ToUpper(tag), "all matching areas are already linked"))
	case wild && len(out) == 0:
		out = append(out, line(strings.ToUpper(tag), "no areas to unlink"))
	}
	return out
}

func percent(cmd string, areas []Area, req Request) (Reply, bool) {
	word := strings.ToLower(strings.Fields(cmd[1:] + " ")[0])
	robot := req.robot()
	switch word {
	case "list", "all":
		return Reply{robot + " reply: list request", listing("Available areas for "+req.Link, areas, req.Groups, func(Area) bool { return true })}, true
	case "query", "linked":
		return Reply{robot + " reply: linked request", listing(req.Link+" is linked to", areas, req.Groups, func(a Area) bool { return a.Linked })}, true
	case "unlinked":
		return Reply{robot + " reply: unlinked request", listing(req.Link+" is not linked to", areas, req.Groups, func(a Area) bool { return !a.Linked })}, true
	case "help":
		help := req.Help
		if help == "" {
			help = defaultHelp
			if strings.EqualFold(robot, "Filefix") {
				help = filefixHelp
			}
		}
		return Reply{robot + " reply: help request", strings.ReplaceAll(strings.ReplaceAll(help, "\r\n", "\r"), "\n", "\r")}, true
	case "avail":
		return Reply{robot + " reply: available areas", " \r Requests are not forwarded to uplinks: use %LIST for the areas here.\r"}, true
	case "pause", "resume", "info", "packer", "compress", "rsb", "rules", "pktsize", "arcmailsize",
		"areafixpwd", "filefixpwd", "pktpwd", "ticpwd", "from":
		return Reply{robot + " reply: " + word + " request", " \r %" + strings.ToUpper(word) + " is not supported here. Please ask the sysop.\r"}, true
	}
	return Reply{}, false
}

func listing(title string, areas []Area, groups []string, want func(Area) bool) string {
	var b strings.Builder
	b.WriteString(title + ":\r\r")
	n := 0
	for _, a := range areas {
		if !accessible(a, groups) || !want(a) {
			continue
		}
		mark := " "
		if a.Linked {
			mark = "*"
		}
		l := fmt.Sprintf("%s %-30s %s", mark, strings.ToUpper(a.Tag), a.Description)
		b.WriteString(strings.TrimRight(l, " ") + "\r")
		n++
	}
	fmt.Fprintf(&b, "\r %d area(s); * = linked.\r", n)
	return b.String()
}

const defaultHelp = `Areafix commands (one per line, the subject is your areafix password):

 +AREA or AREA   subscribe to AREA (wildcards * and ? allowed)
 -AREA           unsubscribe from AREA (wildcards allowed)
 %LIST           list the areas available to you
 %QUERY          list the areas you are linked to (also %LINKED)
 %UNLINKED       list the areas you are not linked to
 %RESCAN AREA [n|nD]  send the newest n messages (or those of the last
                 n days, or all) of AREA again; also +AREA /R=n
 %HELP           this text

Everything after a tearline (---) is ignored.
`

const filefixHelp = `Filefix commands (one per line, the subject is your filefix password):

 +AREA or AREA   subscribe to file area AREA (wildcards * and ? allowed)
 -AREA           unsubscribe from AREA (wildcards allowed)
 %LIST           list the file areas available to you
 %QUERY          list the file areas you are linked to (also %LINKED)
 %UNLINKED       list the file areas you are not linked to
 %RESEND FILE AREA  send FILE of file area AREA again
 %HELP           this text

Everything after a tearline (---) is ignored.
`
