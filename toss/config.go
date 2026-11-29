// Package toss is the tosser: it brings packets from the inbound into the
// message base, forwards echomail to the links subscribed to it, routes
// netmail, and exports messages written locally.
package toss

import (
	"fmt"
	"regexp"
	"strings"

	"uncleeugene.kz/motoss/bso"
	"uncleeugene.kz/motoss/ftn"
	"uncleeugene.kz/motoss/msgbase"
)

// DupeAction is what happens to a duplicate.
type DupeAction string

const (
	DupeOff    DupeAction = "off"
	DupeDelete DupeAction = "del"
	DupeMove   DupeAction = "move"
)

// Config is the tosser's configuration. Tags compare case-insensitively.
type Config struct {
	// Addresses of this system; the first is the main one.
	Addresses   []ftn.Addr
	DefaultZone uint16

	// Inbound directories: InsecureInbound receives files from unknown or
	// unauthenticated systems, SecureInbound from links with a password.
	InsecureInbound, SecureInbound string
	TempInbound                    string
	// Outbound is the outbound of the default zone (hpt's "outbound").
	Outbound     string
	TempOutbound string

	// NetmailArea, BadArea and DupeArea are area tags.
	NetmailArea, BadArea, DupeArea string
	// CarbonTo and CarbonArea: echomail addressed to one of these names is
	// copied into CarbonArea.
	CarbonTo   []string
	CarbonArea string

	Links  []Link
	Areas  []Area
	Routes []Route

	// BundleSize is the size at which a new bundle is started (default
	// 500 KiB). PacketSize limits one outgoing packet (default 256 KiB).
	BundleSize int64
	PacketSize int64
	// ProductName goes into tearlines and Via lines ("motoss 0.1").
	ProductName string
}

// Link is a system this one exchanges mail with.
type Link struct {
	Addr ftn.Addr
	// OurAKA is the address used towards this link (default: the main
	// address).
	OurAKA   ftn.Addr
	Password string
	// AllowEmptyPktPwd accepts packets without password from this link when
	// they arrive in the secure inbound (hpt: allowemptypktpwd secure).
	AllowEmptyPktPwd bool
	EchoFlavor       bso.Flavor
	NetFlavor        bso.Flavor
	// AutoCreate creates unknown echo areas when echomail for them arrives
	// from this link, subscribing the link.
	AutoCreate bool
	// AutoCreateArea is the template for areas created that way.
	AutoCreateArea Area
}

// Area is an echo or local area.
type Area struct {
	Tag         string
	Kind        msgbase.AreaKind
	Description string
	Group       string
	Charset     string
	// Links subscribed to the area.
	Links       []ftn.Addr
	DupeCheck   DupeAction
	DupeHistory int // days, default 14
	// AKA is the address used in the area (default: the main address).
	AKA ftn.Addr
}

// Route sends netmail for addresses matching one of Patterns via a link.
// Patterns use * as a wildcard ("2:5083/1.*", "*").
type Route struct {
	Flavor   bso.Flavor
	Via      ftn.Addr
	Patterns []string
}

func (c *Config) main() ftn.Addr { return c.Addresses[0] }

func (c *Config) link(a ftn.Addr) *Link {
	for i := range c.Links {
		if c.Links[i].Addr.Is4D(a) {
			return &c.Links[i]
		}
	}
	return nil
}

func (c *Config) area(tag string) *Area {
	for i := range c.Areas {
		if strings.EqualFold(c.Areas[i].Tag, tag) {
			return &c.Areas[i]
		}
	}
	return nil
}

func (c *Config) isOurs(a ftn.Addr) bool {
	for _, o := range c.Addresses {
		if o.Is4D(a) {
			return true
		}
	}
	return false
}

func (c *Config) ourAKA(l *Link) ftn.Addr {
	if l != nil && l.OurAKA.Zone != 0 {
		return l.OurAKA
	}
	return c.main()
}

func (a *Area) subscribed(addr ftn.Addr) bool {
	for _, l := range a.Links {
		if l.Is4D(addr) {
			return true
		}
	}
	return false
}

// route finds where netmail for dest goes: straight to a link if dest is
// one, else via the first matching route.
func (c *Config) route(dest ftn.Addr) (*Link, bso.Flavor, error) {
	if l := c.link(dest); l != nil {
		return l, l.NetFlavor, nil
	}
	full := fmt.Sprintf("%d:%d/%d.%d", dest.Zone, dest.Net, dest.Node, dest.Point)
	for _, r := range c.Routes {
		for _, p := range r.Patterns {
			if globMatch(p, dest.String()) || globMatch(p, full) {
				l := c.link(r.Via)
				if l == nil {
					return nil, "", fmt.Errorf("route for %s goes via %s, which is not a link", dest, r.Via)
				}
				return l, r.Flavor, nil
			}
		}
	}
	return nil, "", fmt.Errorf("no route to %s", dest)
}

func globMatch(pattern, s string) bool {
	re := "^" + strings.ReplaceAll(regexp.QuoteMeta(pattern), `\*`, ".*") + "$"
	ok, _ := regexp.MatchString(re, s)
	return ok
}

func (c *Config) withDefaults() {
	if c.BundleSize == 0 {
		c.BundleSize = 500 << 10
	}
	if c.PacketSize == 0 {
		c.PacketSize = 256 << 10
	}
	if c.ProductName == "" {
		c.ProductName = "motoss"
	}
	if c.DefaultZone == 0 && len(c.Addresses) > 0 {
		c.DefaultZone = c.Addresses[0].Zone
	}
	for i := range c.Areas {
		if c.Areas[i].Kind == "" {
			c.Areas[i].Kind = msgbase.Echo
		}
		if c.Areas[i].DupeCheck == "" {
			c.Areas[i].DupeCheck = DupeMove
		}
		if c.Areas[i].DupeHistory == 0 {
			c.Areas[i].DupeHistory = 14
		}
	}
	for i := range c.Links {
		if c.Links[i].EchoFlavor == "" {
			c.Links[i].EchoFlavor = bso.Normal
		}
		if c.Links[i].NetFlavor == "" {
			c.Links[i].NetFlavor = bso.Normal
		}
	}
}
