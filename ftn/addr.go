// Package ftn holds types shared by FidoNet-technology (FTN) code.
package ftn

import (
	"fmt"
	"strconv"
	"strings"
)

// Addr is a 4D FTN address with an optional 5D domain.
type Addr struct {
	Zone, Net, Node, Point uint16
	Domain                 string
}

// ParseAddr parses "zone:net/node", "zone:net/node.point" and either form
// followed by "@domain". The zone is required.
func ParseAddr(s string) (Addr, error) {
	var a Addr
	rest := s
	if i := strings.IndexByte(rest, '@'); i >= 0 {
		a.Domain = rest[i+1:]
		rest = rest[:i]
		if a.Domain == "" {
			return Addr{}, fmt.Errorf("ftn: empty domain in address %q", s)
		}
	}
	zone, rest, ok := strings.Cut(rest, ":")
	if !ok {
		return Addr{}, fmt.Errorf("ftn: address %q has no zone", s)
	}
	net, rest, ok := strings.Cut(rest, "/")
	if !ok {
		return Addr{}, fmt.Errorf("ftn: address %q has no node", s)
	}
	node, point, hasPoint := strings.Cut(rest, ".")
	parts := []struct {
		text string
		dst  *uint16
		name string
	}{{zone, &a.Zone, "zone"}, {net, &a.Net, "net"}, {node, &a.Node, "node"}}
	if hasPoint {
		parts = append(parts, struct {
			text string
			dst  *uint16
			name string
		}{point, &a.Point, "point"})
	}
	for _, p := range parts {
		n, err := strconv.ParseUint(p.text, 10, 16)
		if err != nil {
			return Addr{}, fmt.Errorf("ftn: bad %s in address %q", p.name, s)
		}
		*p.dst = uint16(n)
	}
	return a, nil
}

// String formats the address as "zone:net/node", adding ".point" when the
// point is not 0. The domain is not included; see String5D.
func (a Addr) String() string {
	s := strconv.Itoa(int(a.Zone)) + ":" + strconv.Itoa(int(a.Net)) + "/" + strconv.Itoa(int(a.Node))
	if a.Point != 0 {
		s += "." + strconv.Itoa(int(a.Point))
	}
	return s
}

// String5D is String followed by "@domain" when the domain is known.
func (a Addr) String5D() string {
	if a.Domain == "" {
		return a.String()
	}
	return a.String() + "@" + a.Domain
}

// Is4D reports whether two addresses are the same, ignoring the domain.
func (a Addr) Is4D(b Addr) bool {
	return a.Zone == b.Zone && a.Net == b.Net && a.Node == b.Node && a.Point == b.Point
}
