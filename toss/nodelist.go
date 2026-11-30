package toss

import (
	"fmt"
	"path/filepath"
	"unicode/utf8"

	"github.com/uncleeugene/motoss/bso"
	"github.com/uncleeugene/motoss/ftn"
	"github.com/uncleeugene/motoss/nodelist"
)

// Nodelist is a nodelist or pointlist kept up to date in NodelistDir.
type Nodelist struct {
	// Name is the name of its files: NODELIST for NODELIST.331.
	Name string
	// FullUpdate and DiffUpdate are where full lists and NODEDIFFs arrive:
	// directories (of file echoes) or path prefixes.
	FullUpdate, DiffUpdate string
	// Zone is the zone of a regional list without a Zone line.
	Zone uint16
	// Charset of names and places that are not UTF-8 (default CP866).
	Charset string
}

// IndexPath is where the nodelist index is kept.
func (c *Config) IndexPath() string {
	if c.NodelistDir == "" {
		return ""
	}
	return filepath.Join(c.NodelistDir, "nodelist.sqlite")
}

// index opens the nodelist index on first use; Close closes it.
func (t *Tosser) index() (*nodelist.Index, error) {
	if t.nl != nil {
		return t.nl, nil
	}
	if t.cfg.NodelistDir == "" {
		return nil, fmt.Errorf("no nodelist configured (paths.nodelist_dir)")
	}
	x, err := nodelist.OpenIndex(t.cfg.IndexPath())
	if err != nil {
		return nil, err
	}
	t.nl = x
	return x, nil
}

// Close releases what the tosser opened itself (the nodelist index).
func (t *Tosser) Close() error {
	if t.nl != nil {
		err := t.nl.Close()
		t.nl = nil
		return err
	}
	return nil
}

// UpdateNodelists brings the configured nodelists up to date from the full
// lists and NODEDIFFs that arrived, and rebuilds the index when one
// changed (or the index is not of the current lists).
func (t *Tosser) UpdateNodelists(st *Stats) error {
	if len(t.cfg.Nodelists) == 0 {
		return nil
	}
	var lists []nodelist.List
	changed := false
	for _, n := range t.cfg.Nodelists {
		cur, ch, warnings, err := nodelist.Update(t.cfg.NodelistDir, nodelist.Source{Name: n.Name, FullUpdate: n.FullUpdate, DiffUpdate: n.DiffUpdate})
		if err != nil {
			return fmt.Errorf("nodelist %s: %w", n.Name, err)
		}
		for _, w := range warnings {
			st.Warnings = append(st.Warnings, fmt.Sprintf("nodelist %s: %s", n.Name, w))
		}
		if cur.Path == "" {
			st.Warnings = append(st.Warnings, fmt.Sprintf("nodelist %s: none received yet", n.Name))
			continue
		}
		if ch {
			st.NodelistsUpdated++
			changed = true
			t.Log.Printf("nodelist %s: now %s (day %d)", n.Name, filepath.Base(cur.Path), cur.Header.Day)
		}
		data, err := cur.Read()
		if err != nil {
			return err
		}
		lists = append(lists, nodelist.List{
			ListInfo: nodelist.ListInfo{Name: n.Name, File: filepath.Base(cur.Path), Header: cur.Header},
			Data:     data, Options: nodelist.ParseOptions{Zone: n.Zone, Decode: decoder(n.Charset)},
		})
	}
	x, err := t.index()
	if err != nil {
		return err
	}
	indexed, err := x.Lists()
	if err != nil {
		return err
	}
	if !changed && sameLists(indexed, lists) {
		return nil
	}
	bad, err := x.Replace(lists, t.Now())
	if err != nil {
		return err
	}
	for _, l := range lists {
		if bad[l.Name] > 0 {
			st.Warnings = append(st.Warnings, fmt.Sprintf("nodelist %s: %d lines not understood", l.Name, bad[l.Name]))
		}
	}
	t.Log.Printf("nodelist index rebuilt from %d lists", len(lists))
	return nil
}

func sameLists(indexed []nodelist.ListInfo, lists []nodelist.List) bool {
	if len(indexed) != len(lists) {
		return false
	}
	have := map[string]string{}
	for _, l := range indexed {
		have[l.Name] = l.File
	}
	for _, l := range lists {
		if have[l.Name] != l.File {
			return false
		}
	}
	return true
}

// KnownCharset reports whether a character set name is one motoss can
// convert.
func KnownCharset(name string) bool {
	enc, chrs := encoderFor(name)
	return enc != nil || chrs != ""
}

// decoder turns text that is not UTF-8 into UTF-8 from a character set
// (default CP866).
func decoder(charset string) func(string) string {
	if charset == "" {
		charset = "CP866"
	}
	enc, _ := encoderFor(charset)
	return func(s string) string {
		if utf8.ValidString(s) || enc == nil {
			return s
		}
		if d, err := enc.NewDecoder().String(s); err == nil {
			return d
		}
		return s
	}
}

// route finds where netmail for dest goes, as hpt does: the first route
// whose pattern matches decides. If none does and dest is a link, it goes
// straight to that link (hpt would leave it unsent).
func (t *Tosser) route(dest ftn.Addr) (*Link, bso.Flavor, error) {
	full := fmt.Sprintf("%d:%d/%d.%d", dest.Zone, dest.Net, dest.Node, dest.Point)
	for _, r := range t.cfg.Routes {
		for _, p := range r.Patterns {
			if globMatch(p, dest.String()) || globMatch(p, full) {
				return t.routeVia(r, dest)
			}
		}
	}
	if l := t.cfg.link(dest); l != nil {
		return l, l.NetFlavor, nil
	}
	return nil, "", fmt.Errorf("no route to %s", dest)
}

// routeVia is the system a route sends dest's netmail to. A system that is
// not a link gets it directly, without a password (the mailer finds it in
// the nodelist). When the route leads to this system (it is the host or
// hub of dest), the mail goes straight to dest.
func (t *Tosser) routeVia(r Route, dest ftn.Addr) (*Link, bso.Flavor, error) {
	target := dest
	switch r.Target {
	case "":
		l := t.cfg.link(r.Via)
		if l == nil {
			return nil, "", fmt.Errorf("route for %s goes via %s, which is not a link", dest, r.Via)
		}
		return l, r.Flavor, nil
	case ViaNoRoute:
	case ViaBoss:
		target.Point = 0
	case ViaHost:
		target = ftn.Addr{Zone: dest.Zone, Net: dest.Net}
	case ViaHub:
		x, err := t.index()
		if err != nil {
			return nil, "", err
		}
		h, ok, err := x.RouteHub(dest)
		if err != nil {
			return nil, "", err
		}
		if !ok {
			h = ftn.Addr{Zone: dest.Zone, Net: dest.Net}
		}
		target = h
	default:
		return nil, "", fmt.Errorf("route via %q is not known", r.Target)
	}
	if t.cfg.isOurs(target) {
		target = dest
	}
	if l := t.cfg.link(target); l != nil {
		return l, r.Flavor, nil
	}
	return &Link{Addr: target, EchoFlavor: r.Flavor, NetFlavor: r.Flavor}, r.Flavor, nil
}

// Netmail attribute bits that ask for direct delivery (FTS-0001).
const (
	attrCrash = 0x0002
	attrHold  = 0x0200
)

// routeLocal is route for netmail written here: a message marked crash or
// hold goes straight to its destination with that flavor, as in hpt;
// everything else is routed.
func (t *Tosser) routeLocal(dest ftn.Addr, attr uint16) (*Link, bso.Flavor, error) {
	var f bso.Flavor
	switch {
	case attr&attrCrash != 0:
		f = bso.Crash
	case attr&attrHold != 0:
		f = bso.Hold
	default:
		return t.route(dest)
	}
	if l := t.cfg.link(dest); l != nil {
		return l, f, nil
	}
	// Not a link: a system reached directly (momail finds it in the
	// nodelist), without a password.
	return &Link{Addr: dest, EchoFlavor: f, NetFlavor: f}, f, nil
}
