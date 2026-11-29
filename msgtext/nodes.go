package msgtext

import (
	"bytes"
	"fmt"
	"sort"
	"strconv"
)

// Node2D is a net/node pair as used in SEEN-BY and PATH lines, which carry
// no zones or points.
type Node2D struct{ Net, Node uint16 }

func (n Node2D) String() string { return fmt.Sprintf("%d/%d", n.Net, n.Node) }

// DefaultLineWidth is the longest SEEN-BY or PATH line written, matching
// what common tossers produce.
const DefaultLineWidth = 78

// ParseNodes parses the 2D node list of a SEEN-BY or PATH line (without
// its prefix): "5020/101 113 290 5083/85". A bare node uses the net of the
// address before it. Tokens that cannot be read (including a bare node
// with no net before it) are skipped and counted in bad. A point suffix
// (".p") is accepted and dropped: these lines do not carry points.
func ParseNodes(b []byte) (nodes []Node2D, bad int) {
	net := -1
	for _, tok := range bytes.Fields(b) {
		if i := bytes.IndexByte(tok, '.'); i >= 0 {
			tok = tok[:i]
		}
		if n, rest, found := bytes.Cut(tok, []byte{'/'}); found {
			nv, err1 := strconv.ParseUint(string(n), 10, 16)
			fv, err2 := strconv.ParseUint(string(rest), 10, 16)
			if err1 != nil || err2 != nil {
				bad++
				continue
			}
			net = int(nv)
			nodes = append(nodes, Node2D{uint16(nv), uint16(fv)})
			continue
		}
		fv, err := strconv.ParseUint(string(tok), 10, 16)
		if err != nil || net < 0 {
			bad++
			continue
		}
		nodes = append(nodes, Node2D{uint16(net), uint16(fv)})
	}
	return nodes, bad
}

// FormatNodes formats nodes as lines starting with prefix, in the given
// order, no longer than width bytes where possible. The net is written
// once per run of the same net and repeated at the start of every line.
func FormatNodes(prefix string, nodes []Node2D, width int) [][]byte {
	var lines [][]byte
	var cur []byte
	net := -1
	for _, n := range nodes {
		tok := strconv.Itoa(int(n.Node))
		if int(n.Net) != net || cur == nil {
			tok = n.String()
		}
		if cur != nil && len(cur)+1+len(tok) > width {
			lines = append(lines, cur)
			cur = nil
			tok = n.String()
		}
		if cur == nil {
			cur = append([]byte(prefix), tok...)
		} else {
			cur = append(append(cur, ' '), tok...)
		}
		net = int(n.Net)
	}
	if cur != nil {
		lines = append(lines, cur)
	}
	return lines
}

// SortNodes sorts by net, then node, and removes duplicates, as SEEN-BY
// lists are kept.
func SortNodes(nodes []Node2D) []Node2D {
	out := append([]Node2D(nil), nodes...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Net != out[j].Net {
			return out[i].Net < out[j].Net
		}
		return out[i].Node < out[j].Node
	})
	w := 0
	for i, n := range out {
		if i == 0 || n != out[w-1] {
			out[w] = n
			w++
		}
	}
	return out[:w]
}

// SeenBy returns the nodes of all SEEN-BY lines, in the order written.
func (t *Text) SeenBy() []Node2D {
	var out []Node2D
	for _, l := range t.Lines {
		if l.Kind == SeenBy {
			n, _ := ParseNodes(l.content()[len(seenByPrefix):])
			out = append(out, n...)
		}
	}
	return out
}

var pathPrefix = []byte("\x01PATH:")

func isPath(l Line) bool { return l.Kind == Kludge && bytes.HasPrefix(l.content(), pathPrefix) }

// Path returns the nodes of all PATH lines, in order.
func (t *Text) Path() []Node2D {
	var out []Node2D
	for _, l := range t.Lines {
		if isPath(l) {
			n, _ := ParseNodes(l.content()[len(pathPrefix):])
			out = append(out, n...)
		}
	}
	return out
}

// SetSeenBy replaces the SEEN-BY lines with nodes, sorted and without
// duplicates, wrapped at width. The new lines take the place of the old
// ones; a text without SEEN-BY gets them after the origin line (or before
// the first PATH line, or at the end).
func (t *Text) SetSeenBy(nodes []Node2D, width int) {
	newLines := FormatNodes(string(seenByPrefix), SortNodes(nodes), width)
	at := -1
	var kept []Line
	for _, l := range t.Lines {
		if l.Kind == SeenBy {
			if at < 0 {
				at = len(kept)
			}
			continue
		}
		kept = append(kept, l)
	}
	if at < 0 {
		at = t.controlInsertPoint(kept)
	}
	ins := make([]Line, len(newLines))
	for i, b := range newLines {
		ins[i] = Line{Kind: SeenBy, Raw: b}
	}
	t.Lines = append(kept[:at], append(ins, kept[at:]...)...)
	t.FinalCR = true
}

// controlInsertPoint is where new SEEN-BY lines go in a text that has
// none: after the last origin line, else before the first PATH line, else
// at the end.
func (t *Text) controlInsertPoint(lines []Line) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if lines[i].Kind == Origin {
			return i + 1
		}
	}
	for i, l := range lines {
		if isPath(l) {
			return i
		}
	}
	return len(lines)
}

// AddPath appends n to the PATH unless it is already the last node. It
// extends the last PATH line if that stays within width, else adds a new
// PATH line after it; a text without PATH gets one at the end.
func (t *Text) AddPath(n Node2D, width int) {
	last := -1
	for i, l := range t.Lines {
		if isPath(l) {
			last = i
		}
	}
	if p := t.Path(); len(p) > 0 && p[len(p)-1] == n {
		return
	}
	if last >= 0 {
		l := t.Lines[last]
		existing, _ := ParseNodes(l.content()[len(pathPrefix):])
		var tok string
		if len(existing) > 0 && existing[len(existing)-1].Net == n.Net {
			tok = strconv.Itoa(int(n.Node))
		} else {
			tok = n.String()
		}
		if len(l.content())+1+len(tok) <= width {
			raw := append(append(append([]byte(nil), l.Raw...), ' '), tok...)
			t.Lines[last] = Line{Kind: Kludge, Raw: raw}
			return
		}
		t.insert(last+1, Line{Kind: Kludge, Raw: append(append([]byte(nil), pathPrefix...), " "+n.String()...)})
		return
	}
	t.insert(len(t.Lines), Line{Kind: Kludge, Raw: append(append([]byte(nil), pathPrefix...), " "+n.String()...)})
	t.FinalCR = true
}

func (t *Text) insert(at int, l Line) {
	t.Lines = append(t.Lines, Line{})
	copy(t.Lines[at+1:], t.Lines[at:])
	t.Lines[at] = l
}
