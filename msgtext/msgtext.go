// Package msgtext reads and edits the text of an FTN message: kludge
// lines, body, tearline, origin, SEEN-BY and PATH.
//
// Parse never changes a byte: Text.Bytes rebuilds the exact input. Lines
// are split at CR only; an LF that follows a CR (as some tossers write)
// stays at the start of the next line's bytes and is ignored when lines
// are classified. Editing methods (SetSeenBy, AddPath, AddVia) change only
// the lines they are about.
//
// The echomail AREA line is not part of the text here: remove it first
// (pkt.Message.SplitArea).
package msgtext

import (
	"bytes"
	"strconv"
	"strings"

	"github.com/uncleeugene/motoss/ftn"
)

// Kind classifies a line.
type Kind uint8

const (
	Body     Kind = iota
	Kludge        // starts with ^A (0x01), including PATH and Via
	Tearline      // "---" alone or followed by a space
	Origin        // " * Origin: "
	SeenBy        // "SEEN-BY: " in the control block at the end
)

func (k Kind) String() string {
	return [...]string{"body", "kludge", "tearline", "origin", "seen-by"}[k]
}

// Line is one line of the text. Raw holds its bytes without the CR that
// ends it, including a leading LF if there was one.
type Line struct {
	Kind Kind
	Raw  []byte
}

// content is Raw without a leading LF (the second half of a CR LF).
func (l Line) content() []byte {
	if len(l.Raw) > 0 && l.Raw[0] == '\n' {
		return l.Raw[1:]
	}
	return l.Raw
}

// Text is a parsed message text.
type Text struct {
	Lines []Line
	// FinalCR is whether the text ended with a CR. Texts normally do.
	FinalCR bool
}

var (
	originPrefix = []byte(" * Origin: ")
	seenByPrefix = []byte("SEEN-BY: ")
)

// Parse splits and classifies the lines of a message text.
func Parse(b []byte) *Text {
	t := &Text{}
	if len(b) == 0 {
		return t
	}
	t.FinalCR = b[len(b)-1] == '\r'
	if t.FinalCR {
		b = b[:len(b)-1]
	}
	for _, raw := range bytes.Split(b, []byte{'\r'}) {
		t.Lines = append(t.Lines, Line{Kind: classify(Line{Raw: raw}.content()), Raw: raw})
	}
	// SEEN-BY lines count only in the control block at the end (after the
	// origin): a run of SEEN-BY, kludge and empty lines that reaches the
	// end of the text. Anywhere else "SEEN-BY:" is quoted body text.
	inTail := true
	for i := len(t.Lines) - 1; i >= 0; i-- {
		c := t.Lines[i].content()
		switch {
		case inTail && bytes.HasPrefix(c, seenByPrefix):
			t.Lines[i].Kind = SeenBy
		case inTail && (t.Lines[i].Kind == Kludge || len(c) == 0):
		default:
			inTail = false
		}
	}
	return t
}

func classify(c []byte) Kind {
	switch {
	case len(c) > 0 && c[0] == 1:
		return Kludge
	case bytes.HasPrefix(c, originPrefix):
		return Origin
	case bytes.Equal(c, []byte("---")) || bytes.HasPrefix(c, []byte("--- ")):
		return Tearline
	}
	return Body
}

// Bytes rebuilds the text.
func (t *Text) Bytes() []byte {
	var buf bytes.Buffer
	for i, l := range t.Lines {
		if i > 0 {
			buf.WriteByte('\r')
		}
		buf.Write(l.Raw)
	}
	if t.FinalCR && len(t.Lines) > 0 {
		buf.WriteByte('\r')
	}
	return buf.Bytes()
}

// KludgeLine is a parsed kludge.
type KludgeLine struct {
	// Name is the kludge name as written ("MSGID", "Via", "FLAGS").
	Name string
	// Value is what follows the name and its separator (": " or " "),
	// with the single separating space removed. Not otherwise trimmed.
	Value []byte
	// Line is the index in Text.Lines.
	Line int
}

// Kludges returns all kludge lines in order.
func (t *Text) Kludges() []KludgeLine {
	var out []KludgeLine
	for i, l := range t.Lines {
		if l.Kind != Kludge {
			continue
		}
		c := l.content()[1:]
		end := bytes.IndexAny(c, ": ")
		if end < 0 {
			out = append(out, KludgeLine{Name: string(c), Line: i})
			continue
		}
		name, rest := c[:end], c[end:]
		if rest[0] == ':' {
			rest = rest[1:]
		}
		if len(rest) > 0 && rest[0] == ' ' {
			rest = rest[1:]
		}
		out = append(out, KludgeLine{Name: string(name), Value: rest, Line: i})
	}
	return out
}

// Kludge returns the value of the first kludge with the given name
// (compared case-insensitively), trimmed of surrounding spaces.
func (t *Text) Kludge(name string) (string, bool) {
	for _, k := range t.Kludges() {
		if strings.EqualFold(k.Name, name) {
			return string(bytes.TrimSpace(k.Value)), true
		}
	}
	return "", false
}

// MsgID returns the MSGID kludge value ("2:5083/85 6a2b3c4d").
func (t *Text) MsgID() (string, bool) { return t.Kludge("MSGID") }

// Reply returns the REPLY kludge value.
func (t *Text) Reply() (string, bool) { return t.Kludge("REPLY") }

// Charset returns the character set named by the CHRS (or CHARSET) kludge
// in upper case, and its level ("CP866", 2).
func (t *Text) Charset() (name string, level int, ok bool) {
	v, ok := t.Kludge("CHRS")
	if !ok {
		if v, ok = t.Kludge("CHARSET"); !ok {
			return "", 0, false
		}
	}
	f := strings.Fields(v)
	if len(f) == 0 {
		return "", 0, false
	}
	if len(f) > 1 {
		level, _ = strconv.Atoi(f[1])
	}
	return strings.ToUpper(f[0]), level, true
}

// TZUTC returns the offset from UTC in minutes given by the TZUTC kludge
// ("0300", "-0500").
func (t *Text) TZUTC() (minutes int, ok bool) {
	v, ok := t.Kludge("TZUTC")
	if !ok {
		return 0, false
	}
	sign := 1
	switch {
	case strings.HasPrefix(v, "-"):
		sign, v = -1, v[1:]
	case strings.HasPrefix(v, "+"):
		v = v[1:]
	}
	if len(v) != 4 {
		return 0, false
	}
	h, err1 := strconv.Atoi(v[:2])
	m, err2 := strconv.Atoi(v[2:])
	if err1 != nil || err2 != nil || h > 14 || m > 59 {
		return 0, false
	}
	return sign * (h*60 + m), true
}

// OriginAddr returns the address at the end of the origin line: the last
// parenthesised part, as in " * Origin: Jazz Station (2:5083/85)".
func (t *Text) OriginAddr() (ftn.Addr, bool) {
	for i := len(t.Lines) - 1; i >= 0; i-- {
		if t.Lines[i].Kind != Origin {
			continue
		}
		c := bytes.TrimRight(t.Lines[i].content(), " ")
		if len(c) == 0 || c[len(c)-1] != ')' {
			return ftn.Addr{}, false
		}
		open := bytes.LastIndexByte(c, '(')
		if open < 0 {
			return ftn.Addr{}, false
		}
		a, err := ftn.ParseAddr(strings.TrimSpace(string(c[open+1 : len(c)-1])))
		return a, err == nil
	}
	return ftn.Addr{}, false
}

// Body returns the lines that are neither kludges nor SEEN-BY lines: what a
// reader shows. The tearline and origin are included.
func (t *Text) Body() []Line {
	var out []Line
	for _, l := range t.Lines {
		if l.Kind != Kludge && l.Kind != SeenBy {
			out = append(out, l)
		}
	}
	return out
}
