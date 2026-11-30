// Package toss is the tosser: it brings packets from the inbound into the
// message base, forwards echomail to the links subscribed to it, routes
// netmail, and exports messages written locally.
package toss

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/uncleeugene/motoss/bso"
	"github.com/uncleeugene/motoss/ftn"
	"github.com/uncleeugene/motoss/msgbase"
	"github.com/uncleeugene/motoss/msgtext"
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

	// FileAreas are the file echoes. FileBase is where their files are
	// kept by default (a directory per area, its tag in lower case);
	// PassFileDir holds the files of passthrough file areas until they
	// are sent.
	FileAreas   []FileArea
	FileBase    string
	PassFileDir string
	// StaleTic is how long a TIC waits in the inbound for its file before
	// it is set aside (default 48 hours).
	StaleTic time.Duration
	// FileAnnounce turns on announcements of new files; nil is off.
	FileAnnounce *FileAnnounce

	// BundleSize is the size at which a new bundle is started (default
	// 500 KiB). PacketSize limits one outgoing packet (default 256 KiB).
	BundleSize int64
	PacketSize int64
	// ProductName goes into tearlines and Via lines ("motoss 0.1").
	ProductName string
	// SystemName goes into the origin line of posted messages; Sysop is
	// their default author.
	SystemName, Sysop string

	Areafix AreafixConfig
	// Filefix is the robot for file area subscriptions (default names
	// FileFix, FileMgr, AllFix; signed "Filefix robot").
	Filefix AreafixConfig
}

// AreafixConfig configures the areafix or the filefix robot.
type AreafixConfig struct {
	// Names the robot answers to (default AreaFix, AreaMgr).
	Names []string
	// FromName signs the replies (default "Areafix robot").
	FromName string
	// HelpFile is sent for %HELP; empty uses a built-in text.
	HelpFile string
	// KeepRequests also stores requests in the netmail area (hpt's
	// "killrequests no").
	KeepRequests bool
}

// Link is a system this one exchanges mail with.
type Link struct {
	Addr ftn.Addr
	// OurAKA is the address used towards this link (default: the main
	// address).
	OurAKA   ftn.Addr
	Password string
	// AreafixPassword is the subject areafix requests must carry (default:
	// Password; none if both are empty). FilefixPassword is the same for
	// filefix.
	AreafixPassword string
	FilefixPassword string
	// Groups are the area groups the link may subscribe to; empty means
	// all.
	Groups []string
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

	// TicPassword is the password of TIC files to and from this link
	// (default: Password; none if both are empty).
	TicPassword string
	// FileFlavor is the flavor of files sent to this link.
	FileFlavor bso.Flavor
	// FileAutoCreate creates unknown file areas when files for them arrive
	// from this link, subscribing the link; FileAutoCreateArea is the
	// template.
	FileAutoCreate     bool
	FileAutoCreateArea FileArea
}

// FileArea is a file echo.
type FileArea struct {
	Tag         string
	Description string
	Group       string
	// Path is the directory of the area's files (default: FileBase/tag in
	// lower case).
	Path string
	// Passthrough areas forward files to their links without keeping them.
	Passthrough bool
	// AKA is the address used in the area (default: the main address).
	AKA   ftn.Addr
	Links []ftn.Addr
	// PurgeDays removes stored files this many days after they arrived;
	// 0 keeps them.
	PurgeDays int
}

func (a *FileArea) subscribed(addr ftn.Addr) bool {
	for _, l := range a.Links {
		if l.Is4D(addr) {
			return true
		}
	}
	return false
}

func (l *Link) ticPassword() string {
	if l.TicPassword != "" {
		return l.TicPassword
	}
	return l.Password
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
	// PurgeDays and MaxMessages limit how long and how many messages the
	// area keeps (hpt -p and -$m); 0 keeps everything.
	PurgeDays   int
	MaxMessages int
	// AKA is the address used in the area (default: the main address).
	AKA ftn.Addr
	// Passthrough areas are forwarded to their links and checked for
	// duplicates but not stored (hpt: "passthrough" instead of a path).
	Passthrough bool
	// Zone gating: echomail that enters this system's zone from another one
	// loses the SEEN-BY of the other zone before it goes to links here,
	// except the entries in SeenByKeep (hpt -sbkeep). SeenByKeepAll turns
	// that off (hpt -sbkeepall).
	SeenByKeepAll bool
	SeenByKeep    []msgtext.Node2D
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

func (c *Config) fileArea(tag string) *FileArea {
	for i := range c.FileAreas {
		if strings.EqualFold(c.FileAreas[i].Tag, tag) {
			return &c.FileAreas[i]
		}
	}
	return nil
}

// fileAreaDir is where an area's files are kept.
func (c *Config) fileAreaDir(a *FileArea) string {
	if a.Path != "" {
		return a.Path
	}
	return filepath.Join(c.FileBase, strings.ToLower(a.Tag))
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

// route finds where netmail for dest goes, as hpt does: the first route
// whose pattern matches decides. If none does and dest is a link, it goes
// straight to that link (hpt would leave it unsent).
func (c *Config) route(dest ftn.Addr) (*Link, bso.Flavor, error) {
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
	if l := c.link(dest); l != nil {
		return l, l.NetFlavor, nil
	}
	return nil, "", fmt.Errorf("no route to %s", dest)
}

// Netmail attribute bits that ask for direct delivery (FTS-0001).
const (
	attrCrash = 0x0002
	attrHold  = 0x0200
)

// routeLocal is route for netmail written here: a message marked crash or
// hold goes straight to its destination with that flavor, as in hpt;
// everything else is routed.
func (c *Config) routeLocal(dest ftn.Addr, attr uint16) (*Link, bso.Flavor, error) {
	var f bso.Flavor
	switch {
	case attr&attrCrash != 0:
		f = bso.Crash
	case attr&attrHold != 0:
		f = bso.Hold
	default:
		return c.route(dest)
	}
	if l := c.link(dest); l != nil {
		return l, f, nil
	}
	// Not a link: a system reached directly (momail finds it in the
	// nodelist), without a password.
	return &Link{Addr: dest, EchoFlavor: f, NetFlavor: f}, f, nil
}

func globMatch(pattern, s string) bool {
	// hpt patterns: * matches any run of characters, ? any one.
	q := regexp.QuoteMeta(pattern)
	re := "^" + strings.ReplaceAll(strings.ReplaceAll(q, `\*`, ".*"), `\?`, ".") + "$"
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
	if len(c.Areafix.Names) == 0 {
		c.Areafix.Names = []string{"AreaFix", "AreaMgr"}
	}
	if c.Areafix.FromName == "" {
		c.Areafix.FromName = "Areafix robot"
	}
	if len(c.Filefix.Names) == 0 {
		c.Filefix.Names = []string{"FileFix", "FileMgr", "AllFix"}
	}
	if c.Filefix.FromName == "" {
		c.Filefix.FromName = "Filefix robot"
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
	if c.PassFileDir == "" && c.FileBase != "" {
		c.PassFileDir = filepath.Join(c.FileBase, "passthrough")
	}
	if c.StaleTic == 0 {
		c.StaleTic = 48 * time.Hour
	}
	if fa := c.FileAnnounce; fa != nil {
		if fa.Subject == "" {
			fa.Subject = "New files"
		}
		if fa.To == "" {
			fa.To = "All"
		}
	}
	for i := range c.Links {
		if c.Links[i].FileFlavor == "" {
			c.Links[i].FileFlavor = bso.Normal
		}
		if c.Links[i].EchoFlavor == "" {
			c.Links[i].EchoFlavor = bso.Normal
		}
		if c.Links[i].NetFlavor == "" {
			c.Links[i].NetFlavor = bso.Normal
		}
	}
}
