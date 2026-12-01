package config

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/uncleeugene/motoss/ftn"
)

// NodeSource is one program's own configuration file, for MakeNode.
type NodeSource struct {
	Data []byte
	// Path is where it is: relative paths in it are made absolute from its
	// folder, so that they still point to the same places from the node
	// configuration.
	Path string
}

// NodeSources are the files a node has today; any may be missing.
type NodeSources struct {
	Mailer, Tosser, Reader *NodeSource
}

// Paths in each program's own file, made absolute when moved.
var (
	mailerPathKeys = []string{"log_file", "temp_inbound", "freq_dir", "nodelist_dir", "nodelist_file", "session_log", "session_history"}
	tosserPathKeys = []string{"temp_inbound", "temp_outbound", "log_file", "stats_file", "file_base", "pass_file_dir"}
	readerPathKeys = []string{"data_dir", "template", "search_index"}
)

// MakeNode writes a node configuration (docs/node-config-spec.md) from a
// node's own files. The shared facts move to node, paths and links; each
// program's other settings stay in its section. Where the files disagree,
// the shared value is the tosser's (or the mailer's for the outbound),
// the other program keeps its own in its section, and a note says so.
func MakeNode(src NodeSources) (out []byte, notes []string, err error) {
	parse := func(s *NodeSource, what string) (*yaml.Node, string, error) {
		if s == nil {
			return nil, "", nil
		}
		var doc yaml.Node
		if err := yaml.Unmarshal(s.Data, &doc); err != nil {
			return nil, "", fmt.Errorf("%s: %w", what, err)
		}
		if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
			return nil, "", fmt.Errorf("%s: not a configuration", what)
		}
		if valueOf(doc.Content[0], "node") != nil {
			return nil, "", fmt.Errorf("%s: already a node configuration", what)
		}
		abs, _ := filepath.Abs(s.Path)
		return doc.Content[0], filepath.Dir(abs), nil
	}
	m, mdir, err := parse(src.Mailer, "mailer configuration")
	if err != nil {
		return nil, nil, err
	}
	t, tdir, err := parse(src.Tosser, "tosser configuration")
	if err != nil {
		return nil, nil, err
	}
	r, rdir, err := parse(src.Reader, "reader configuration")
	if err != nil {
		return nil, nil, err
	}
	if m == nil && t == nil && r == nil {
		return nil, nil, errors.New("give at least one configuration")
	}
	note := func(format string, a ...any) { notes = append(notes, fmt.Sprintf(format, a...)) }
	tsys, tpaths := valueOf(t, "system"), valueOf(t, "paths")

	node := &yaml.Node{Kind: yaml.MappingNode}
	paths := &yaml.Node{Kind: yaml.MappingNode}

	// node: the tosser's system, else the mailer's.
	share := func(key string, tv *yaml.Node, mkey string) {
		mv := valueOf(m, mkey)
		switch {
		case tv != nil && tv.Value != "":
			setKey(node, key, tv)
			if mv != nil && mv.Value != tv.Value {
				note("%s differs: %q (tosser) and %q (mailer); the mailer keeps its own", key, tv.Value, mv.Value)
				return
			}
		case mv != nil:
			setKey(node, key, mv)
		}
		removeKey(m, mkey)
	}
	share("name", valueOf(tsys, "name"), "system_name")
	share("sysop", valueOf(tsys, "sysop"), "sysop")
	share("location", valueOf(tsys, "location"), "location")
	if as := valueOf(tsys, "addresses"); as != nil {
		setKey(node, "addresses", as)
		if ma := valueOf(m, "address"); ma != nil && len(as.Content) > 0 {
			if sameAddr(ma.Value, as.Content[0].Value) {
				removeKey(m, "address")
			} else {
				note("the main address differs: %s (tosser) and %s (mailer); the mailer keeps its own", as.Content[0].Value, ma.Value)
			}
		}
	} else if ma := valueOf(m, "address"); ma != nil {
		setKey(node, "addresses", &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle, Content: []*yaml.Node{ma}})
		removeKey(m, "address")
	}
	if t != nil {
		removeKey(t, "system")
	}
	if r != nil {
		if n := valueOf(r, "name"); n != nil && n.Value == strValue(node, "sysop") {
			removeKey(r, "name")
		}
		if a := valueOf(r, "address"); a != nil {
			if as := valueOf(node, "addresses"); as != nil && len(as.Content) > 0 && sameAddr(a.Value, as.Content[0].Value) {
				removeKey(r, "address")
			}
		}
	}

	// paths
	sharePath := func(key string, tv *yaml.Node, mkey string, mv *yaml.Node, mwhat string, mdir string, keepIn *yaml.Node) {
		tp, mp := pathOf(tv, tdir), pathOf(mv, mdir)
		switch {
		case tp != "":
			setKey(paths, key, scalar(tp))
			removeKey(tpaths, key)
			if mp != "" && mp != tp {
				note("%s differs: %s (tosser) and %s (%s); the %s keeps its own", key, tp, mp, mwhat, mwhat)
				setKey(keepIn, mkey, scalar(mp))
				return
			}
		case mp != "":
			setKey(paths, key, scalar(mp))
		default:
			return
		}
		removeKey(keepIn, mkey)
	}
	sharePath("secure_inbound", valueOf(tpaths, "secure_inbound"), "secure_inbound", valueOf(m, "secure_inbound"), "mailer", mdir, m)
	sharePath("insecure_inbound", valueOf(tpaths, "insecure_inbound"), "insecure_inbound", valueOf(m, "insecure_inbound"), "mailer", mdir, m)
	// Shared only if the tosser has it: otherwise the tosser would gain a
	// setting it did not have.
	if valueOf(tpaths, "nodelist_dir") != nil || t == nil {
		sharePath("nodelist_dir", valueOf(tpaths, "nodelist_dir"), "nodelist_dir", valueOf(m, "nodelist_dir"), "mailer", mdir, m)
	}
	sharePath("message_base", valueOf(tpaths, "message_base"), "message_base", valueOf(r, "message_base"), "reader", rdir, r)

	// The outbound is the mailer's root; the tosser's is its "outbound".
	mroot, tout := pathOf(valueOf(m, "outbound"), mdir), pathOf(valueOf(tpaths, "outbound"), tdir)
	switch {
	case mroot != "":
		setKey(paths, "outbound", scalar(mroot))
		removeKey(m, "outbound")
		if tout != "" && tout != filepath.Join(mroot, "outbound") {
			note("the tosser's outbound %s is not the default zone of the mailer's outbound %s; the tosser keeps its own", tout, mroot)
			setKey(tpaths, "outbound", scalar(tout))
		} else {
			removeKey(tpaths, "outbound")
		}
	case tout != "" && filepath.Base(tout) == "outbound":
		setKey(paths, "outbound", scalar(filepath.Dir(tout)))
		removeKey(tpaths, "outbound")
	}

	// moread's index, poke flag: derived from the shared paths when they
	// match.
	if r != nil {
		if v := valueOf(r, "nodelist_index"); v != nil {
			if nd := strValue(paths, "nodelist_dir"); nd != "" && pathOf(v, rdir) == filepath.Join(nd, "nodelist.sqlite") {
				removeKey(r, "nodelist_index")
			} else {
				setKey(r, "nodelist_index", scalar(pathOf(v, rdir)))
			}
		}
		if fl := valueOf(r, "flags"); fl != nil {
			if pk := valueOf(fl, "poke"); pk != nil {
				p := pathOf(pk, rdir)
				setKey(paths, "flags", scalar(filepath.Dir(p)))
				if filepath.Base(p) == "moread.poke" {
					removeKey(fl, "poke")
				} else {
					setKey(fl, "poke", scalar(p))
				}
			}
			if nm := valueOf(fl, "new_mail"); nm != nil {
				setKey(fl, "new_mail", scalar(pathOf(nm, rdir)))
			}
			if len(fl.Content) == 0 {
				removeKey(r, "flags")
			}
		}
		// The mailer's API: derived from the mailer section when it matches.
		if rm := valueOf(r, "mailer"); rm != nil {
			if port := strValue(m, "api_port"); port != "" && strValue(rm, "url") == "http://127.0.0.1:"+port {
				removeKey(rm, "url")
			}
			if tok := strValue(m, "api_token"); tok != "" && strValue(rm, "token") == tok {
				removeKey(rm, "token")
			}
			if len(rm.Content) == 0 {
				removeKey(r, "mailer")
			}
		}
		for _, k := range readerPathKeys {
			if v := valueOf(r, k); v != nil && v.Value != "off" {
				setKey(r, k, scalar(pathOf(v, rdir)))
			}
		}
	}
	if mt, tt := pathOf(valueOf(m, "temp_inbound"), mdir), pathOf(valueOf(tpaths, "temp_inbound"), tdir); mt != "" && mt == tt {
		note("the mailer and the tosser both use %s as temp_inbound: the mailer keeps files being received there, the tosser unpacks bundles there; separate folders are safer", mt)
	}
	for _, k := range mailerPathKeys {
		if v := valueOf(m, k); v != nil && v.Value != "" && v.Value != "off" {
			setKey(m, k, scalar(pathOf(v, mdir)))
		}
	}
	for _, k := range tosserPathKeys {
		if v := valueOf(tpaths, k); v != nil {
			setKey(tpaths, k, scalar(pathOf(v, tdir)))
		}
	}
	if tpaths != nil && len(tpaths.Content) == 0 {
		removeKey(t, "paths")
	}
	if m != nil && (valueOf(m, "triggers") != nil || valueOf(m, "tasks") != nil || valueOf(m, "semaphores") != nil) {
		note("the mailer's commands (triggers, tasks, semaphores) are unchanged: relative paths in them still count from momail's working folder")
	}

	// links: one per address; the mailer's settings in a mailer block, the
	// tosser's in a tosser block.
	links := &yaml.Node{Kind: yaml.SequenceNode}
	type pair struct{ m, t *yaml.Node }
	var order []string
	byAddr := map[string]*pair{}
	add := func(l *yaml.Node, isMailer bool) {
		a := strValue(l, "address")
		key := normAddr(a)
		p := byAddr[key]
		if p == nil {
			p = &pair{}
			byAddr[key] = p
			order = append(order, key)
		}
		if isMailer {
			p.m = l
		} else {
			p.t = l
		}
	}
	for _, l := range seqOf(valueOf(t, "links")) {
		add(l, false)
	}
	for _, l := range seqOf(valueOf(m, "links")) {
		add(l, true)
	}
	for _, key := range order {
		p := byAddr[key]
		link := &yaml.Node{Kind: yaml.MappingNode}
		first := p.t
		if first == nil {
			first = p.m
		}
		setKey(link, "address", valueOf(first, "address"))
		if n := valueOf(p.t, "name"); n != nil {
			setKey(link, "name", n)
		}
		mp, tp := strValue(p.m, "password"), strValue(p.t, "password")
		mblock, tblock := blockOf(p.m, "address", "password"), blockOf(p.t, "address", "name", "password")
		switch {
		case p.m != nil && p.t != nil && mp != tp && mp != "" && tp != "":
			setKey(link, "password", scalar(mp))
			setKey(tblock, "password", scalar(tp))
		case mp != "":
			setKey(link, "password", scalar(mp))
		case tp != "":
			setKey(link, "password", scalar(tp))
		}
		if p.m != nil {
			mblock.Style = flowIfSmall(mblock)
			setKey(link, "mailer", mblock)
		}
		if p.t != nil {
			tblock.Style = flowIfSmall(tblock)
			setKey(link, "tosser", tblock)
		}
		links.Content = append(links.Content, link)
	}
	removeKey(m, "links")
	removeKey(t, "links")

	doc := &yaml.Node{Kind: yaml.MappingNode}
	setKey(doc, "node", node)
	setKey(doc, "paths", paths)
	setKey(doc, "links", links)
	for _, s := range []struct {
		name string
		n    *yaml.Node
	}{{"mailer", m}, {"tosser", t}, {"reader", r}} {
		if s.n != nil && len(s.n.Content) > 0 {
			setKey(doc, s.name, s.n)
		}
	}
	// The files' comments describe their own layouts, and would land in
	// odd places here: the node configuration starts clean.
	stripComments(doc)
	var buf bytes.Buffer
	buf.WriteString("# Node configuration: read by momail, motoss and moread\n# (docs/node-config-spec.md). It holds every password: keep it chmod 600.\n\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, nil, err
	}
	return buf.Bytes(), notes, nil
}

func stripComments(n *yaml.Node) {
	if n == nil {
		return
	}
	n.HeadComment, n.LineComment, n.FootComment = "", "", ""
	for _, c := range n.Content {
		stripComments(c)
	}
}

// pathOf is a path setting made absolute from dir.
func pathOf(v *yaml.Node, dir string) string {
	if v == nil || v.Value == "" {
		return ""
	}
	return filepath.Clean(absFrom(dir, v.Value))
}

func strValue(m *yaml.Node, key string) string {
	if v := valueOf(m, key); v != nil {
		return v.Value
	}
	return ""
}

func removeKey(m *yaml.Node, key string) {
	if m == nil {
		return
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return
		}
	}
}

func seqOf(n *yaml.Node) []*yaml.Node {
	if n == nil || n.Kind != yaml.SequenceNode {
		return nil
	}
	return n.Content
}

// blockOf is a copy of a link's settings without the given keys.
func blockOf(l *yaml.Node, without ...string) *yaml.Node {
	b := &yaml.Node{Kind: yaml.MappingNode}
	if l == nil {
		return b
	}
	skip := map[string]bool{}
	for _, k := range without {
		skip[k] = true
	}
	for i := 0; i+1 < len(l.Content); i += 2 {
		if !skip[l.Content[i].Value] {
			b.Content = append(b.Content, l.Content[i], l.Content[i+1])
		}
	}
	return b
}

// flowIfSmall writes short blocks on one line ({host: ...}).
func flowIfSmall(b *yaml.Node) yaml.Style {
	if len(b.Content) <= 4 {
		for _, c := range b.Content {
			if c.Kind != yaml.ScalarNode {
				return 0
			}
		}
		return yaml.FlowStyle
	}
	return 0
}

// normAddr writes an address one way ("2:5083/85.0" is "2:5083/85").
func normAddr(a string) string {
	if x, err := ftn.ParseAddr(strings.TrimSpace(a)); err == nil {
		return x.String()
	}
	return strings.TrimSpace(a)
}

func sameAddr(a, b string) bool { return normAddr(a) == normAddr(b) }
