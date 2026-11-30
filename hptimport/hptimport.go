// Package hptimport converts an hpt (Husky fidoconfig) configuration into
// motoss's YAML configuration.
package hptimport

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"

	"github.com/uncleeugene/motoss/bso"
	"github.com/uncleeugene/motoss/config"
	"github.com/uncleeugene/motoss/ftn"
)

// Options for Import.
type Options struct {
	// Charset is the default character set of areas (hpt has no setting
	// for it), e.g. "CP866". Empty leaves it to readers.
	Charset string
	// ConfigCharset decodes non-UTF-8 text in the hpt files (default
	// CP866).
	ConfigCharset *charmap.Charmap
}

// Result is a converted configuration and what could not be converted.
type Result struct {
	Config *config.Config
	// Notes explain settings that were not converted or were changed. They
	// never contain values from the hpt files (which can be passwords).
	Notes []string
	// Files lists the hpt files read.
	Files []string
	// Bases lists the message base of each area hpt stores, for moving
	// the mail into motoss (see the squishimport package).
	Bases []Base
}

// Base is where hpt keeps an area's messages.
type Base struct {
	Tag string
	// Path is the base as fidoconfig gives it: a file name without
	// extension for Squish and JAM, a directory for *.msg.
	Path string
	// Format is "squish", "jam" or "msg" (hpt's default).
	Format string
}

func (im *importer) specialBase(t []string) {
	if len(t) >= 3 && !strings.EqualFold(t[2], "passthrough") {
		im.res.Bases = append(im.res.Bases, baseOf(t))
	}
}

// baseOf reads the base of an area line: "<kw> <tag> <path> [options]".
func baseOf(t []string) Base {
	b := Base{Tag: t[1], Path: t[2], Format: "msg"}
	for i := 3; i+1 < len(t); i++ {
		if strings.EqualFold(t[i], "-b") {
			b.Format = strings.ToLower(t[i+1])
		}
	}
	return b
}

type importer struct {
	opts      Options
	res       *Result
	cfg       *config.Config
	ignored   map[string]int
	baseDir   string
	defaults  *config.LinkSettings
	cur       *linkState
	links     []*linkState
	areas     []config.AreaConfig
	files     []config.FileAreaConfig
	fileBase  string
	inBlock   bool
	msgbase   string
	logdir    string
	visiting  map[string]bool
	robot     string // the robot block being read ("default", "areafix", ...)
	afix      config.Areafix
	afixSet   bool
	ffix      config.Areafix
	ffixSet   bool
	ann       *config.FileAnnounce
	hubRoutes bool // a route goes via hub
	annMore   bool // a second announcement group, not converted
}

type linkState struct {
	cfg      config.LinkConfig
	settings config.LinkSettings // after the defaults in force when it was defined
	pktpwd   string
}

// Import reads the hpt configuration at path (following includes) and
// converts it.
func Import(path string, opts Options) (*Result, error) {
	if opts.ConfigCharset == nil {
		opts.ConfigCharset = charmap.CodePage866
	}
	im := &importer{
		opts:     opts,
		res:      &Result{},
		cfg:      &config.Config{},
		ignored:  map[string]int{},
		baseDir:  filepath.Dir(path),
		visiting: map[string]bool{},
	}
	if err := im.file(path); err != nil {
		return nil, err
	}
	im.finish()
	return im.res, nil
}

func (im *importer) note(format string, a ...any) {
	im.res.Notes = append(im.res.Notes, fmt.Sprintf(format, a...))
}

// file reads one file. An include whose path does not exist (the
// configuration was copied from another machine) is looked for next to the
// main file.
func (im *importer) file(path string) error {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		alt := filepath.Join(im.baseDir, filepath.Base(path))
		if _, err := os.Stat(alt); err == nil {
			im.note("include %s not found; used %s", path, alt)
			path = alt
		}
	}
	if im.visiting[path] {
		return fmt.Errorf("hptimport: %s includes itself", path)
	}
	im.visiting[path] = true
	defer delete(im.visiting, path)
	data, err := os.ReadFile(path)
	if err != nil {
		if len(im.res.Files) > 0 && os.IsNotExist(err) {
			im.note("include %s not found; skipped", path)
			return nil
		}
		return fmt.Errorf("hptimport: %w", err)
	}
	im.res.Files = append(im.res.Files, path)
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if !utf8.ValidString(line) {
			if s, err := im.opts.ConfigCharset.NewDecoder().String(line); err == nil {
				line = s
			}
		}
		if err := im.line(tokens(line)); err != nil {
			return fmt.Errorf("hptimport: %s:%d: %w", path, n, err)
		}
	}
	return sc.Err()
}

// tokens splits a line into words, keeping "quoted strings" together and
// dropping a comment that starts with #.
func tokens(line string) []string {
	var out []string
	var cur strings.Builder
	inQuote, has := false, false
	for _, r := range strings.TrimSpace(line) {
		switch {
		case r == '"':
			inQuote, has = !inQuote, true
		case !inQuote && (r == ' ' || r == '\t'):
			if has {
				out = append(out, cur.String())
				cur.Reset()
				has = false
			}
		case !inQuote && r == '#' && !has:
			if has {
				out = append(out, cur.String())
			}
			return out
		default:
			cur.WriteRune(r)
			has = true
		}
	}
	if has {
		out = append(out, cur.String())
	}
	return out
}

func rest(t []string) string { return strings.Join(t[1:], " ") }

func onOff(v string) bool {
	switch strings.ToLower(v) {
	case "on", "yes", "1", "secure", "true":
		return true
	}
	return false
}

func ptr[T any](v T) *T { return &v }

func (im *importer) line(t []string) error {
	if len(t) == 0 {
		return nil
	}
	kw := strings.ToLower(t[0])
	arg := ""
	if len(t) > 1 {
		arg = t[1]
	}
	// Settings that belong to the current link (or to linkdefaults).
	if im.inBlock || im.cur != nil {
		if handled, err := im.linkLine(kw, t); handled || err != nil {
			return err
		}
	}
	switch kw {
	case "defaultzone":
		// In a nodelist block: the zone of a list without a Zone line.
		if n := im.curNodelist(); n != nil {
			z, err := strconv.ParseUint(arg, 10, 16)
			if err != nil {
				im.note("nodelist %s: defaultzone %q is not a number", n.Name, arg)
			} else {
				n.Zone = uint16(z)
			}
		}
	case "nodelistdir":
		im.cfg.Paths.NodelistDir = arg
	case "nodelist":
		im.cfg.Nodelists = append(im.cfg.Nodelists, config.NodelistConfig{Name: arg})
	case "fullupdate", "diffupdate", "nodelistformat":
		n := im.curNodelist()
		if n == nil {
			im.note("%s outside a nodelist block; ignored", t[0])
			return nil
		}
		switch kw {
		case "fullupdate":
			n.FullUpdate = arg
		case "diffupdate":
			n.DiffUpdate = arg
		default:
			if f := strings.ToLower(arg); f == "points24" {
				im.note("nodelist %s is in the Points24 format, which motoss does not read", n.Name)
			}
		}
	case "version", "echotosslog", "importlog", "dupehistorydir":
		// Not needed: motoss keeps duplicate history in the message base.
	case "name":
		im.cfg.System.Name = rest(t)
	case "location":
		im.cfg.System.Location = rest(t)
	case "sysop":
		im.cfg.System.Sysop = rest(t)
	case "address":
		im.cfg.System.Addresses = append(im.cfg.System.Addresses, arg)
	case "outbound":
		im.cfg.Paths.Outbound = arg
	case "tempoutbound":
		im.cfg.Paths.TempOutbound = arg
	case "inbound":
		im.cfg.Paths.InsecureInbound = arg
	case "protinbound":
		im.cfg.Paths.SecureInbound = arg
	case "tempinbound":
		im.cfg.Paths.TempInbound = arg
	case "msgbasedir":
		im.msgbase = arg
	case "fileareabasedir":
		im.fileBase = arg
	case "passfileareadir":
		im.cfg.Paths.PassFileDir = arg
	case "filearea":
		return im.fileArea(t)
	case "annareatag":
		if im.ann != nil {
			im.annMore = true
			return nil
		}
		im.ann = &config.FileAnnounce{Area: arg}
	case "anninclude", "annexclude", "annsubj", "annfrom", "annto", "annorigin", "annfilerfrom", "annfileorigin", "annaddrfrom", "annaddrto":
		return im.announce(kw, t)
	case "announcespool":
		// motoss keeps its own spool (file_announce.spool).
	case "logfiledir":
		im.logdir = arg
	case "include":
		return im.file(arg)
	case "carbonto":
		if im.cfg.CarbonCopy == nil {
			im.cfg.CarbonCopy = &config.CarbonCopy{}
		}
		im.cfg.CarbonCopy.To = append(im.cfg.CarbonCopy.To, rest(t))
	case "carboncopy":
		if im.cfg.CarbonCopy == nil {
			im.cfg.CarbonCopy = &config.CarbonCopy{}
		}
		im.cfg.CarbonCopy.Area = arg
	case "netmailarea":
		im.specialBase(t)
		if im.cfg.Areas.Netmail != "" {
			im.note("more than one netmail area; %s is the main one, %s is not converted", im.cfg.Areas.Netmail, arg)
		} else {
			im.cfg.Areas.Netmail = arg
		}
	case "badarea":
		im.specialBase(t)
		im.cfg.Areas.Bad = arg
	case "dupearea":
		im.specialBase(t)
		im.cfg.Areas.Dupe = arg
	case "echoarea", "localarea":
		return im.area(kw, t)
	case "linkdefaults":
		switch strings.ToLower(arg) {
		case "begin":
			im.inBlock, im.cur = true, nil
			if im.defaults == nil {
				im.defaults = &config.LinkSettings{}
			}
		case "end":
			im.inBlock = false
		case "destroy":
			im.defaults = nil
		}
	case "robot":
		im.inBlock, im.cur = false, nil
		im.robot = strings.ToLower(arg)
	case "fromname", "helpfile", "killrequests", "robotorigin", "reportsattr", "robotsarea":
		// fidoconfig's "robot default" block applies to both robots.
		var robots []*config.Areafix
		if im.robot == "default" || im.robot == "areafix" {
			robots, im.afixSet = append(robots, &im.afix), true
		}
		if im.robot == "default" || im.robot == "filefix" {
			robots, im.ffixSet = append(robots, &im.ffix), true
		}
		if len(robots) == 0 || (kw != "fromname" && kw != "helpfile" && kw != "killrequests") {
			im.ignored[kw]++
			return nil
		}
		for _, r := range robots {
			switch kw {
			case "fromname":
				r.FromName = rest(t)
			case "helpfile":
				r.HelpFile = arg
			case "killrequests":
				r.KeepRequests = !onOff(arg)
			}
		}
	case "link":
		im.inBlock, im.robot = false, ""
		ls := &linkState{cfg: config.LinkConfig{Name: rest(t)}}
		if im.defaults != nil {
			ls.settings = *im.defaults
			ls.settings.AutoCreateArea = cloneArea(im.defaults.AutoCreateArea)
			if fa := im.defaults.FileAutoCreateArea; fa != nil {
				c := *fa
				ls.settings.FileAutoCreateArea = &c
			}
			ls.settings.Groups = append([]string(nil), im.defaults.Groups...)
		}
		im.cur = ls
		im.links = append(im.links, ls)
	case "route", "routemail":
		return im.route(t)
	case "pack":
		if len(t) < 2 || !strings.EqualFold(arg, "zip") {
			im.note("packer %q is not supported; motoss packs ZIP bundles only", arg)
		}
	case "unpack":
		if len(t) < 2 || !strings.EqualFold(arg, "zipinternal") {
			im.note("an external unpacker is configured; motoss unpacks ZIP natively, other archivers need an external unpacker (not converted)")
		}
	default:
		im.ignored[kw]++
	}
	return nil
}

// linkLine handles the settings of a link or of linkdefaults.
func (im *importer) linkLine(kw string, t []string) (bool, error) {
	var s *config.LinkSettings
	if im.inBlock {
		s = im.defaults
	} else {
		s = &im.cur.settings
	}
	arg := ""
	if len(t) > 1 {
		arg = t[1]
	}
	switch kw {
	case "aka":
		if im.inBlock {
			im.note("aka inside linkdefaults is ignored")
			return true, nil
		}
		im.cur.cfg.Address = arg
	case "ouraka":
		s.OurAKA = arg
	case "password":
		if !im.inBlock {
			im.cur.cfg.Password = arg
		}
	case "pktpwd":
		if !im.inBlock {
			im.cur.pktpwd = arg
		}
	case "areafixpwd":
		if !im.inBlock {
			im.cur.cfg.AreafixPassword = arg
		}
	case "ticpwd":
		if !im.inBlock {
			im.cur.cfg.TicPassword = arg
		}
	case "filefixpwd":
		if !im.inBlock {
			im.cur.cfg.FilefixPassword = arg
		}
	case "fileechoflavour", "fileechoflavor":
		s.FileFlavor = strings.ToLower(arg)
	case "filefixautocreate":
		s.FileAutoCreate = ptr(onOff(arg))
	case "filefixautocreatedefaults":
		a := im.areaOptions("filefixautocreatedefaults", tokens(rest(t)), nil)
		s.FileAutoCreateArea = &config.FileAreaSettings{Group: a.Group, AKA: a.AKA, PurgeDays: a.PurgeDays}
	case "allowemptypktpwd":
		s.AllowEmptyPktPassword = ptr(onOff(arg))
	case "echomailflavour", "echomailflavor":
		s.EchoFlavor = strings.ToLower(arg)
	case "flavour", "flavor":
		s.NetmailFlavor = strings.ToLower(arg)
	case "areafixautocreate":
		s.AutoCreate = ptr(onOff(arg))
	case "areafixautocreatedefaults":
		a := im.areaOptions("areafixautocreatedefaults", tokens(rest(t)), nil)
		s.AutoCreateArea = &a.AreaSettings
	case "accessgrp", "linkgrp":
		for _, g := range strings.Split(rest(t), ",") {
			if g = strings.TrimSpace(g); g != "" && !contains(s.Groups, g) {
				s.Groups = append(s.Groups, g)
			}
		}
	case "packer":
		if !strings.EqualFold(arg, "zip") {
			im.note("a link uses packer %q; motoss packs ZIP bundles only", arg)
		}
	case "filefixautocreatefile", "areafixautocreatefile", "forwardrequests",
		"forwardpkts", "forwardareapriority", "export", "import", "mandatory", "level", "denyfwdfile":
		im.ignored[kw]++
	default:
		return false, nil
	}
	return true, nil
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

func cloneArea(a *config.AreaSettings) *config.AreaSettings {
	if a == nil {
		return nil
	}
	c := *a
	return &c
}

// area converts "EchoArea <tag> <path|passthrough> [options] [links]".
func (im *importer) area(kw string, t []string) error {
	if len(t) < 3 {
		return fmt.Errorf("%s needs a tag and a path", t[0])
	}
	a := im.areaOptions(t[1], t[3:], &[]string{})
	a.Tag = t[1]
	if kw == "localarea" {
		a.Type = "local"
	}
	a.Passthrough = strings.EqualFold(t[2], "passthrough")
	im.areas = append(im.areas, a)
	if !a.Passthrough {
		im.res.Bases = append(im.res.Bases, baseOf(t))
	}
	return nil
}

// areaOptions reads area options (-g, -dupecheck, ...) and, if links is
// not nil, the link addresses among them.
func (im *importer) areaOptions(where string, t []string, links *[]string) config.AreaConfig {
	var a config.AreaConfig
	next := func(i *int) string {
		if *i+1 < len(t) {
			*i++
			return t[*i]
		}
		return ""
	}
	for i := 0; i < len(t); i++ {
		tok := t[i]
		switch strings.ToLower(tok) {
		case "-b":
			next(&i) // message base type: motoss has its own
		case "-g":
			a.Group = next(&i)
		case "-d":
			a.Description = next(&i)
		case "-a":
			a.AKA = next(&i)
		case "-dupecheck":
			switch v := strings.ToLower(next(&i)); v {
			case "del", "move", "off":
				a.DupeCheck = v
			case "on":
				a.DupeCheck = "move"
			default:
				im.note("%s: unknown -dupecheck value; left to the default", where)
			}
		case "-dupehistory":
			a.DupeHistory, _ = strconv.Atoi(next(&i))
		case "-p":
			a.PurgeDays, _ = strconv.Atoi(next(&i))
		case "-$m":
			a.MaxMessages, _ = strconv.Atoi(next(&i))
		case "-sbkeepall":
			a.SeenByKeepAll = ptr(true)
		case "-nosbkeepall":
			a.SeenByKeepAll = ptr(false)
		default:
			if strings.HasPrefix(strings.ToLower(tok), "-sbkeep(") {
				// -sbkeep(5020/1042 5030/49): the list may span tokens.
				list := tok[len("-sbkeep("):]
				for !strings.HasSuffix(list, ")") && i+1 < len(t) {
					list += " " + next(&i)
				}
				for _, n := range strings.FieldsFunc(strings.TrimSuffix(list, ")"), func(r rune) bool { return r == ' ' || r == ',' }) {
					a.SeenByKeep = append(a.SeenByKeep, n)
				}
				continue
			}
			if strings.HasPrefix(tok, "-") {
				if links != nil && len(*links) > 0 && (tok == "-r" || tok == "-w" || tok == "-mn" || tok == "-def") {
					im.note("%s: link option %s is not supported", where, tok)
				} else {
					im.ignored["area option "+strings.ToLower(tok)]++
				}
				continue
			}
			if links != nil {
				if _, err := ftn.ParseAddr(tok); err == nil {
					*links = append(*links, tok)
					a.Links = append(a.Links, tok)
					continue
				}
			}
			im.note("%s: %q not understood", where, tok)
		}
	}
	return a
}

// announce converts a setting of htick's announcement group (the one
// AnnAreaTag started; settings before it start one without an area).
func (im *importer) announce(kw string, t []string) error {
	if im.annMore {
		return nil
	}
	if im.ann == nil {
		im.ann = &config.FileAnnounce{}
	}
	a, arg := im.ann, ""
	if len(t) > 1 {
		arg = t[1]
	}
	switch kw {
	case "anninclude":
		a.Include = append(a.Include, t[1:]...)
	case "annexclude":
		a.Exclude = append(a.Exclude, t[1:]...)
	case "annsubj":
		a.Subject = rest(t)
	case "annfrom":
		a.From = rest(t)
	case "annto":
		a.To = rest(t)
	case "annorigin":
		a.Origin = rest(t)
	case "annfilerfrom":
		a.ShowFrom = onOff(arg)
	case "annfileorigin":
		a.ShowOrigin = onOff(arg)
	case "annaddrfrom", "annaddrto":
		im.note("%s is not converted: announcements are posted with the area's address", t[0])
	}
	return nil
}

// fileArea converts htick's "FileArea <tag> <path|passthrough> [options]
// [links]".
func (im *importer) fileArea(t []string) error {
	if len(t) < 3 {
		return fmt.Errorf("%s needs a tag and a path", t[0])
	}
	a := im.areaOptions(t[1], t[3:], &[]string{})
	fa := config.FileAreaConfig{Tag: t[1], Description: a.Description, Links: a.Links,
		FileAreaSettings: config.FileAreaSettings{Group: a.Group, AKA: a.AKA}}
	if strings.EqualFold(t[2], "passthrough") {
		fa.Passthrough = true
	} else {
		fa.Path = t[2]
	}
	fa.PurgeDays = a.PurgeDays
	im.files = append(im.files, fa)
	return nil
}

func (im *importer) route(t []string) error {
	if len(t) < 4 {
		return fmt.Errorf("route needs a flavor, a target and at least one pattern")
	}
	via := t[2]
	if _, err := bso.ParseFlavor(t[1]); err != nil {
		im.note("route with flavor %q not understood; route skipped", t[1])
		return nil
	}
	if _, err := ftn.ParseAddr(via); err != nil {
		switch v := strings.ToLower(via); v {
		case "host", "hub", "boss", "noroute":
			via = v
			if v == "hub" {
				im.hubRoutes = true
			}
		default:
			im.note("route via %q is not supported; route skipped", via)
			return nil
		}
	}
	im.cfg.Routes = append(im.cfg.Routes, config.RouteConfig{Flavor: strings.ToLower(t[1]), Via: via, To: t[3:]})
	return nil
}

// curNodelist is the nodelist block being read, if any.
func (im *importer) curNodelist() *config.NodelistConfig {
	if len(im.cfg.Nodelists) == 0 {
		return nil
	}
	return &im.cfg.Nodelists[len(im.cfg.Nodelists)-1]
}

// finish builds links, areas and defaults, and lists what was ignored.
func (im *importer) finish() {
	c := im.cfg
	var lists []config.NodelistConfig
	for _, n := range c.Nodelists {
		if n.FullUpdate == "" && n.DiffUpdate == "" {
			im.note("nodelist %s has no fullupdate or diffupdate: nothing keeps it current; not converted", n.Name)
			continue
		}
		lists = append(lists, n)
	}
	c.Nodelists = lists
	if len(c.Nodelists) > 0 && c.Paths.NodelistDir == "" {
		im.note("nodelists need paths.nodelist_dir (hpt: nodelistdir); set it")
	}
	if im.hubRoutes && len(c.Nodelists) == 0 {
		im.note("routes via hub need a nodelist; add one under nodelists")
	}
	if im.msgbase != "" {
		c.Paths.MessageBase = filepath.Join(filepath.Dir(filepath.Clean(im.msgbase)), "msgbase.sqlite")
		im.note("message base: %s (move the mail of hpt's Squish areas into it with motoss import-squish)", c.Paths.MessageBase)
	}
	if im.logdir != "" {
		c.Paths.LogFile = filepath.Join(im.logdir, "motoss.log")
		c.Paths.StatsFile = filepath.Join(im.logdir, "motoss-stats.jsonl")
	}
	c.Paths.FileBase = im.fileBase
	for _, fa := range im.files {
		// A path that is the default for the tag is left out.
		if im.fileBase != "" && fa.Path != "" && filepath.Clean(fa.Path) == filepath.Join(im.fileBase, strings.ToLower(fa.Tag)) {
			fa.Path = ""
		}
		if sameAddr(fa.AKA, main0(c)) {
			fa.AKA = ""
		}
		c.FileAreas = append(c.FileAreas, fa)
	}
	if c.Paths.TempOutbound == "" && c.Paths.Outbound != "" {
		c.Paths.TempOutbound = filepath.Join(filepath.Dir(c.Paths.Outbound), "temp")
	}
	if im.defaults != nil {
		c.LinkDefaults = *im.defaults
	}
	if im.afixSet {
		a := im.afix
		c.Areafix = &a
	}
	if im.ffixSet {
		f := im.ffix
		c.Filefix = &f
	}
	if a := im.ann; a != nil {
		if len(a.Include) == 1 && a.Include[0] == "*" {
			a.Include = nil // the default
		}
		if a.Area == "" {
			im.note("announcement settings without AnnAreaTag; set file_announce.area")
		}
		c.FileAnnounce = a
	}
	if im.annMore {
		im.note("more than one announcement group (AnnAreaTag); only the first is converted")
	}
	main := ""
	if len(c.System.Addresses) > 0 {
		main = c.System.Addresses[0]
	}
	for _, l := range im.links {
		lc := l.cfg
		if l.pktpwd != "" {
			// pktpwd is only for packets: fidoconfig gives the link's
			// password to areafix, filefix and TICs. motoss's default for
			// them is the packet password, so a different one is kept.
			for _, p := range []*string{&lc.AreafixPassword, &lc.FilefixPassword, &lc.TicPassword} {
				if *p == "" && lc.Password != l.pktpwd {
					*p = lc.Password
				}
			}
			lc.Password = l.pktpwd
		}
		for _, p := range []*string{&lc.AreafixPassword, &lc.FilefixPassword, &lc.TicPassword} {
			if *p == lc.Password {
				*p = "" // the default
			}
		}
		if lc.Address == "" {
			im.note("link %q has no aka; skipped", lc.Name)
			continue
		}
		if im.isOurs(lc.Address) {
			im.note("link %q has this system's own address (hpt uses that for local posting); skipped", lc.Name)
			continue
		}
		lc.LinkSettings = diffLink(l.settings, c.LinkDefaults)
		if sameAddr(lc.OurAKA, main) {
			lc.OurAKA = "" // the main address is the default
		}
		c.Links = append(c.Links, lc)
	}

	// The most common group, dupe check and history become area defaults.
	// Only areas that set a value vote. The group becomes a default only if
	// every area has one: an area without a group is open to all links,
	// and a default would restrict it.
	common := func(get func(config.AreaConfig) string) (string, bool) {
		count := map[string]int{}
		all := true
		for _, a := range im.areas {
			if v := get(a); v != "" && v != "0" {
				count[v]++
			} else {
				all = false
			}
		}
		best, n := "", 0
		for v, k := range count {
			if k > n || (k == n && v < best) {
				best, n = v, k
			}
		}
		return best, all
	}
	if g, all := common(func(a config.AreaConfig) string { return a.Group }); all {
		c.AreaDefaults.Group = g
	}
	c.AreaDefaults.DupeCheck, _ = common(func(a config.AreaConfig) string { return a.DupeCheck })
	dh, _ := common(func(a config.AreaConfig) string { return strconv.Itoa(a.DupeHistory) })
	c.AreaDefaults.DupeHistory, _ = strconv.Atoi(dh)
	c.AreaDefaults.Charset = im.opts.Charset
	for _, a := range im.areas {
		if a.Group == c.AreaDefaults.Group {
			a.Group = ""
		}
		if a.DupeCheck == "" && c.AreaDefaults.DupeCheck != "" {
			a.DupeCheck = "off" // hpt's default; the area default would differ
		} else if a.DupeCheck == c.AreaDefaults.DupeCheck {
			a.DupeCheck = ""
		}
		if a.DupeHistory == c.AreaDefaults.DupeHistory {
			a.DupeHistory = 0
		}
		c.EchoAreas = append(c.EchoAreas, a)
	}

	var ign []string
	for k := range im.ignored {
		ign = append(ign, k)
	}
	sort.Strings(ign)
	if len(ign) > 0 {
		im.note("not converted (features motoss does not have, or does not need): %s", strings.Join(ign, ", "))
	}
	im.res.Config = c
}

func main0(c *config.Config) string {
	if len(c.System.Addresses) > 0 {
		return c.System.Addresses[0]
	}
	return ""
}

func sameAddr(a, b string) bool {
	x, err1 := ftn.ParseAddr(a)
	y, err2 := ftn.ParseAddr(b)
	return err1 == nil && err2 == nil && x.Is4D(y)
}

func (im *importer) isOurs(a string) bool {
	for _, o := range im.cfg.System.Addresses {
		if sameAddr(a, o) {
			return true
		}
	}
	return false
}

// diffLink keeps only the settings that differ from the defaults.
func diffLink(s, d config.LinkSettings) config.LinkSettings {
	eqBool := func(a, b *bool) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }
	if s.OurAKA == d.OurAKA {
		s.OurAKA = ""
	}
	if s.EchoFlavor == d.EchoFlavor {
		s.EchoFlavor = ""
	}
	if s.NetmailFlavor == d.NetmailFlavor {
		s.NetmailFlavor = ""
	}
	if eqBool(s.AllowEmptyPktPassword, d.AllowEmptyPktPassword) {
		s.AllowEmptyPktPassword = nil
	}
	if eqBool(s.AutoCreate, d.AutoCreate) {
		s.AutoCreate = nil
	}
	if s.AutoCreateArea != nil && d.AutoCreateArea != nil && reflect.DeepEqual(*s.AutoCreateArea, *d.AutoCreateArea) {
		s.AutoCreateArea = nil
	}
	if strings.Join(s.Groups, ",") == strings.Join(d.Groups, ",") {
		s.Groups = nil
	}
	if s.FileFlavor == d.FileFlavor {
		s.FileFlavor = ""
	}
	if eqBool(s.FileAutoCreate, d.FileAutoCreate) {
		s.FileAutoCreate = nil
	}
	if s.FileAutoCreateArea != nil && d.FileAutoCreateArea != nil && *s.FileAutoCreateArea == *d.FileAutoCreateArea {
		s.FileAutoCreateArea = nil
	}
	return s
}
