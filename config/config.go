// Package config reads motoss's YAML configuration and turns it into the
// tosser's settings.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/uncleeugene/motoss/bso"
	"github.com/uncleeugene/motoss/ftn"
	"github.com/uncleeugene/motoss/msgbase"
	"github.com/uncleeugene/motoss/msgtext"
	"github.com/uncleeugene/motoss/toss"
)

// Config is the configuration file.
type Config struct {
	System       System        `yaml:"system"`
	Paths        Paths         `yaml:"paths"`
	Areas        SpecialAreas  `yaml:"special_areas"`
	CarbonCopy   *CarbonCopy   `yaml:"carbon_copy,omitempty"`
	Packing      Packing       `yaml:"packing,omitempty"`
	LinkDefaults LinkSettings  `yaml:"link_defaults,omitempty"`
	AreaDefaults AreaSettings  `yaml:"area_defaults,omitempty"`
	Links        []LinkConfig  `yaml:"links"`
	EchoAreas    []AreaConfig  `yaml:"areas"`
	Routes       []RouteConfig `yaml:"routes,omitempty"`
	Areafix      *Areafix      `yaml:"areafix,omitempty"`
	// Filefix configures the robot for file areas, as Areafix does for
	// echo areas.
	Filefix *Areafix `yaml:"filefix,omitempty"`
	// FileAreas are the file echoes.
	FileAreas []FileAreaConfig `yaml:"file_areas,omitempty"`
	// FileAnnounce posts the new files of file areas to an area.
	FileAnnounce *FileAnnounce `yaml:"file_announce,omitempty"`
	// Nodelists are kept up to date in paths.nodelist_dir.
	Nodelists []NodelistConfig `yaml:"nodelists,omitempty"`
	// SearchIndex keeps the message base's full-text index, for editors
	// to search (message base spec, Section 5.6).
	SearchIndex bool `yaml:"search_index,omitempty"`
}

// Areafix configures the areafix or the filefix robot.
type Areafix struct {
	Names        []string `yaml:"names,omitempty"`
	FromName     string   `yaml:"from_name,omitempty"`
	HelpFile     string   `yaml:"help_file,omitempty"`
	KeepRequests bool     `yaml:"keep_requests,omitempty"`
}

type System struct {
	Name      string   `yaml:"name,omitempty"`
	Sysop     string   `yaml:"sysop,omitempty"`
	Location  string   `yaml:"location,omitempty"`
	Addresses []string `yaml:"addresses"`
}

type Paths struct {
	SecureInbound   string `yaml:"secure_inbound"`
	InsecureInbound string `yaml:"insecure_inbound"`
	TempInbound     string `yaml:"temp_inbound"`
	Outbound        string `yaml:"outbound"`
	TempOutbound    string `yaml:"temp_outbound"`
	MessageBase     string `yaml:"message_base"`
	LogFile         string `yaml:"log_file,omitempty"`
	StatsFile       string `yaml:"stats_file,omitempty"`
	// FileBase holds the file areas, a directory each; PassFileDir the
	// files of passthrough file areas until they are sent (default:
	// FileBase/passthrough).
	FileBase    string `yaml:"file_base,omitempty"`
	PassFileDir string `yaml:"pass_file_dir,omitempty"`
	// NodelistDir keeps the current nodelists and their index.
	NodelistDir string `yaml:"nodelist_dir,omitempty"`
}

type SpecialAreas struct {
	Netmail string `yaml:"netmail"`
	Bad     string `yaml:"bad"`
	Dupe    string `yaml:"dupe"`
}

type CarbonCopy struct {
	To   []string `yaml:"to"`
	Area string   `yaml:"area"`
}

type Packing struct {
	BundleSizeKB int `yaml:"bundle_size_kb,omitempty"`
	PacketSizeKB int `yaml:"packet_size_kb,omitempty"`
}

// LinkSettings are the settings a link can have; link_defaults gives them
// to every link that does not set them itself. Pointers tell "not set"
// from "set to false".
type LinkSettings struct {
	OurAKA                string        `yaml:"our_aka,omitempty"`
	EchoFlavor            string        `yaml:"echo_flavor,omitempty"`
	NetmailFlavor         string        `yaml:"netmail_flavor,omitempty"`
	AllowEmptyPktPassword *bool         `yaml:"allow_empty_pkt_password,omitempty"`
	AutoCreate            *bool         `yaml:"autocreate,omitempty"`
	AutoCreateArea        *AreaSettings `yaml:"autocreate_area,omitempty"`
	Groups                []string      `yaml:"groups,omitempty"`
	// File echoes.
	FileFlavor         string            `yaml:"file_flavor,omitempty"`
	FileAutoCreate     *bool             `yaml:"file_autocreate,omitempty"`
	FileAutoCreateArea *FileAreaSettings `yaml:"file_autocreate_area,omitempty"`
}

type LinkConfig struct {
	Address string `yaml:"address"`
	Name    string `yaml:"name,omitempty"`
	// Password protects sessions and packets.
	Password string `yaml:"password,omitempty"`
	// AreafixPassword is for areafix requests (when that is implemented).
	AreafixPassword string `yaml:"areafix_password,omitempty"`
	// FilefixPassword is for filefix requests (default: Password).
	FilefixPassword string `yaml:"filefix_password,omitempty"`
	// TicPassword is for TIC files (default: Password).
	TicPassword  string `yaml:"tic_password,omitempty"`
	LinkSettings `yaml:",inline"`
}

// AreaSettings are the settings an area can have; area_defaults gives them
// to every area that does not set them itself.
type AreaSettings struct {
	Group       string `yaml:"group,omitempty"`
	Charset     string `yaml:"charset,omitempty"`
	DupeCheck   string `yaml:"dupe_check,omitempty"`
	DupeHistory int    `yaml:"dupe_history_days,omitempty"`
	PurgeDays   int    `yaml:"purge_days,omitempty"`
	MaxMessages int    `yaml:"max_messages,omitempty"`
	AKA         string `yaml:"aka,omitempty"`
	// Zone gating (see the example configuration).
	SeenByKeepAll *bool    `yaml:"seen_by_keep_all,omitempty"`
	SeenByKeep    []string `yaml:"seen_by_keep,omitempty"`
}

type AreaConfig struct {
	Tag          string   `yaml:"tag"`
	Type         string   `yaml:"type,omitempty"` // echo (default) or local
	Description  string   `yaml:"description,omitempty"`
	Passthrough  bool     `yaml:"passthrough,omitempty"`
	Links        []string `yaml:"links,omitempty"`
	AreaSettings `yaml:",inline"`
}

// FileAnnounce configures announcements of new files (htick: Ann*).
type FileAnnounce struct {
	Area       string   `yaml:"area"`
	Include    []string `yaml:"include,omitempty"`
	Exclude    []string `yaml:"exclude,omitempty"`
	Subject    string   `yaml:"subject,omitempty"`
	From       string   `yaml:"from,omitempty"`
	To         string   `yaml:"to,omitempty"`
	Origin     string   `yaml:"origin,omitempty"`
	ShowFrom   bool     `yaml:"show_from,omitempty"`
	ShowOrigin bool     `yaml:"show_origin,omitempty"`
	// Spool holds the files waiting to be announced (default: next to the
	// message base).
	Spool string `yaml:"spool,omitempty"`
}

// FileAreaSettings are the settings a file area can have.
type FileAreaSettings struct {
	Group     string `yaml:"group,omitempty"`
	AKA       string `yaml:"aka,omitempty"`
	PurgeDays int    `yaml:"purge_days,omitempty"`
}

// FileAreaConfig is a file echo.
type FileAreaConfig struct {
	Tag         string `yaml:"tag"`
	Description string `yaml:"description,omitempty"`
	// Path is the directory of the area's files (default: file_base/tag
	// in lower case).
	Path             string   `yaml:"path,omitempty"`
	Passthrough      bool     `yaml:"passthrough,omitempty"`
	Links            []string `yaml:"links,omitempty"`
	FileAreaSettings `yaml:",inline"`
}

type RouteConfig struct {
	Flavor string `yaml:"flavor"`
	// Via is a link's address, or host, hub, boss or noroute.
	Via string   `yaml:"via"`
	To  []string `yaml:"to"`
}

// NodelistConfig is a nodelist or pointlist to keep up to date.
type NodelistConfig struct {
	Name       string `yaml:"name"`
	FullUpdate string `yaml:"full_update,omitempty"`
	DiffUpdate string `yaml:"diff_update,omitempty"`
	Zone       uint16 `yaml:"zone,omitempty"`
	Charset    string `yaml:"charset,omitempty"`
}

// Load reads and validates a configuration file.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if IsNode(data) {
		if data, err = FromNode(data, path); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	return Parse(data)
}

// Parse reads and validates a configuration. Unknown keys are errors, so
// that typos do not go unnoticed.
func Parse(data []byte) (*Config, error) {
	var c Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	if _, err := c.Toss(); err != nil {
		return nil, err
	}
	return &c, nil
}

// Marshal writes the configuration as YAML.
func (c *Config) Marshal() ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		return nil, err
	}
	return buf.Bytes(), enc.Close()
}

// Toss validates the configuration and returns the tosser's settings. It
// reports all problems at once.
func (c *Config) Toss() (toss.Config, error) {
	var errs []error
	fail := func(format string, a ...any) { errs = append(errs, fmt.Errorf("config: "+format, a...)) }
	parse := func(what, s string) ftn.Addr {
		a, err := ftn.ParseAddr(s)
		if err != nil {
			fail("%s: %v", what, err)
		}
		return a
	}
	flavor := func(what, s string) bso.Flavor {
		f, err := bso.ParseFlavor(s)
		if err != nil {
			fail("%s: %v", what, err)
		}
		return f
	}

	tc := toss.Config{
		SecureInbound: c.Paths.SecureInbound, InsecureInbound: c.Paths.InsecureInbound,
		TempInbound: c.Paths.TempInbound, Outbound: c.Paths.Outbound, TempOutbound: c.Paths.TempOutbound,
		NetmailArea: c.Areas.Netmail, BadArea: c.Areas.Bad, DupeArea: c.Areas.Dupe,
		BundleSize: int64(c.Packing.BundleSizeKB) << 10, PacketSize: int64(c.Packing.PacketSizeKB) << 10,
		SystemName: c.System.Name, Sysop: c.System.Sysop,
		FileBase: c.Paths.FileBase, PassFileDir: c.Paths.PassFileDir,
	}
	if len(c.System.Addresses) == 0 {
		fail("system.addresses: at least one address is needed")
	}
	for _, s := range c.System.Addresses {
		tc.Addresses = append(tc.Addresses, parse("system.addresses", s))
	}
	for name, p := range map[string]string{"secure_inbound": c.Paths.SecureInbound, "insecure_inbound": c.Paths.InsecureInbound,
		"temp_inbound": c.Paths.TempInbound, "outbound": c.Paths.Outbound, "temp_outbound": c.Paths.TempOutbound, "message_base": c.Paths.MessageBase} {
		if p == "" {
			fail("paths.%s is not set", name)
		}
	}
	if c.Areas.Netmail == "" || c.Areas.Bad == "" {
		fail("special_areas: netmail and bad are needed")
	}
	if c.CarbonCopy != nil {
		tc.CarbonTo, tc.CarbonArea = c.CarbonCopy.To, c.CarbonCopy.Area
	}
	if c.Areafix != nil {
		tc.Areafix = toss.AreafixConfig{Names: c.Areafix.Names, FromName: c.Areafix.FromName,
			HelpFile: c.Areafix.HelpFile, KeepRequests: c.Areafix.KeepRequests}
	}
	if c.Filefix != nil {
		tc.Filefix = toss.AreafixConfig{Names: c.Filefix.Names, FromName: c.Filefix.FromName,
			HelpFile: c.Filefix.HelpFile, KeepRequests: c.Filefix.KeepRequests}
	}

	seen := map[string]bool{}
	for i, l := range c.Links {
		what := fmt.Sprintf("links[%d] (%s)", i, l.Address)
		s := mergeLink(l.LinkSettings, c.LinkDefaults)
		tl := toss.Link{
			Addr: parse(what+".address", l.Address), Password: l.Password,
			AreafixPassword: l.AreafixPassword, Groups: s.Groups,
			AllowEmptyPktPwd: s.AllowEmptyPktPassword != nil && *s.AllowEmptyPktPassword,
			AutoCreate:       s.AutoCreate != nil && *s.AutoCreate,
			EchoFlavor:       flavor(what+".echo_flavor", s.EchoFlavor),
			NetFlavor:        flavor(what+".netmail_flavor", s.NetmailFlavor),
			TicPassword:      l.TicPassword,
			FilefixPassword:  l.FilefixPassword,
			FileFlavor:       flavor(what+".file_flavor", s.FileFlavor),
			FileAutoCreate:   s.FileAutoCreate != nil && *s.FileAutoCreate,
		}
		if len(l.Password) > 8 {
			fail("%s: packet passwords have at most 8 characters", what)
		}
		if s.OurAKA != "" {
			tl.OurAKA = parse(what+".our_aka", s.OurAKA)
		}
		if s.AutoCreateArea != nil {
			tl.AutoCreateArea = c.area(what+".autocreate_area", AreaConfig{AreaSettings: *s.AutoCreateArea}, fail)
		}
		if s.FileAutoCreateArea != nil {
			tl.FileAutoCreateArea = c.fileArea(what+".file_autocreate_area", FileAreaConfig{FileAreaSettings: *s.FileAutoCreateArea}, fail)
		}
		if seen[tl.Addr.String()] {
			fail("%s: the address is used by another link", what)
		}
		seen[tl.Addr.String()] = true
		tc.Links = append(tc.Links, tl)
	}

	tags := map[string]bool{}
	for _, t := range []string{c.Areas.Netmail, c.Areas.Bad, c.Areas.Dupe} {
		if t != "" {
			tags[strings.ToUpper(t)] = true
		}
	}
	for i, a := range c.EchoAreas {
		what := fmt.Sprintf("areas[%d] (%s)", i, a.Tag)
		if a.Tag == "" {
			fail("%s: no tag", what)
		}
		if tags[strings.ToUpper(a.Tag)] {
			fail("%s: the tag is used twice", what)
		}
		tags[strings.ToUpper(a.Tag)] = true
		ta := c.area(what, a, fail)
		ta.Passthrough = a.Passthrough
		if a.Passthrough && ta.Kind != msgbase.Echo {
			fail("%s: only echo areas can be passthrough", what)
		}
		for _, l := range a.Links {
			la := parse(what+".links", l)
			if !seen[la.String()] {
				fail("%s: %s is not a link", what, l)
			}
			ta.Links = append(ta.Links, la)
		}
		tc.Areas = append(tc.Areas, ta)
	}
	if tc.CarbonArea != "" && !tags[strings.ToUpper(tc.CarbonArea)] {
		fail("carbon_copy.area %s is not an area", tc.CarbonArea)
	}

	fileTags := map[string]bool{}
	for i, a := range c.FileAreas {
		what := fmt.Sprintf("file_areas[%d] (%s)", i, a.Tag)
		if a.Tag == "" {
			fail("%s: no tag", what)
		}
		if strings.ContainsAny(a.Tag, `/\`) || a.Tag == "." || a.Tag == ".." {
			fail("%s: a tag cannot contain / or \\", what)
		}
		if fileTags[strings.ToUpper(a.Tag)] {
			fail("%s: the tag is used twice", what)
		}
		fileTags[strings.ToUpper(a.Tag)] = true
		switch {
		case a.Passthrough && a.Path != "":
			fail("%s: a passthrough area keeps no files, so it has no path", what)
		case a.Passthrough && c.Paths.FileBase == "" && c.Paths.PassFileDir == "":
			fail("%s: passthrough areas need paths.pass_file_dir or paths.file_base", what)
		case !a.Passthrough && a.Path == "" && c.Paths.FileBase == "":
			fail("%s: no path, and paths.file_base is not set", what)
		}
		ta := c.fileArea(what, a, fail)
		for _, l := range a.Links {
			la := parse(what+".links", l)
			if !seen[la.String()] {
				fail("%s: %s is not a link", what, l)
			}
			ta.Links = append(ta.Links, la)
		}
		tc.FileAreas = append(tc.FileAreas, ta)
	}

	if fa := c.FileAnnounce; fa != nil {
		tfa := &toss.FileAnnounce{Area: fa.Area, Include: fa.Include, Exclude: fa.Exclude, Subject: fa.Subject,
			From: fa.From, To: fa.To, Origin: fa.Origin, ShowFrom: fa.ShowFrom, ShowOrigin: fa.ShowOrigin, Spool: fa.Spool}
		if tfa.Spool == "" && c.Paths.MessageBase != "" {
			tfa.Spool = filepath.Join(filepath.Dir(c.Paths.MessageBase), "file-announce.jsonl")
		}
		var target *toss.Area
		for i := range tc.Areas {
			if strings.EqualFold(tc.Areas[i].Tag, fa.Area) {
				target = &tc.Areas[i]
			}
		}
		switch {
		case fa.Area == "":
			fail("file_announce.area is not set")
		case target == nil:
			fail("file_announce.area %s is not an area", fa.Area)
		case target.Passthrough:
			fail("file_announce.area %s is a passthrough area, which keeps no messages", fa.Area)
		}
		tc.FileAnnounce = tfa
	}

	tc.NodelistDir = c.Paths.NodelistDir
	names := map[string]bool{}
	for i, n := range c.Nodelists {
		what := fmt.Sprintf("nodelists[%d] (%s)", i, n.Name)
		switch {
		case n.Name == "" || strings.ContainsAny(n.Name, `/\.`):
			fail("%s: name must be a file name without extension, like NODELIST", what)
		case names[strings.ToUpper(n.Name)]:
			fail("%s: the name is used twice", what)
		case n.FullUpdate == "" && n.DiffUpdate == "":
			fail("%s: give full_update, diff_update or both", what)
		case c.Paths.NodelistDir == "":
			fail("%s: paths.nodelist_dir is not set", what)
		}
		if n.Charset != "" {
			if enc := toss.KnownCharset(n.Charset); !enc {
				fail("%s: charset %s is not known", what, n.Charset)
			}
		}
		names[strings.ToUpper(n.Name)] = true
		tc.Nodelists = append(tc.Nodelists, toss.Nodelist{Name: n.Name, FullUpdate: n.FullUpdate, DiffUpdate: n.DiffUpdate, Zone: n.Zone, Charset: n.Charset})
	}

	for i, r := range c.Routes {
		what := fmt.Sprintf("routes[%d]", i)
		tr := toss.Route{Flavor: flavor(what+".flavor", r.Flavor), Patterns: r.To}
		switch v := strings.ToLower(r.Via); v {
		case toss.ViaHost, toss.ViaBoss, toss.ViaNoRoute:
			tr.Target = v
		case toss.ViaHub:
			tr.Target = v
			if len(c.Nodelists) == 0 {
				fail("%s: via hub needs a nodelist (nodelists)", what)
			}
		default:
			tr.Via = parse(what+".via", r.Via)
			if !seen[tr.Via.String()] {
				fail("%s: via %s is not a link (or host, hub, boss, noroute)", what, r.Via)
			}
		}
		if len(r.To) == 0 {
			fail("%s: no destinations (to)", what)
		}
		tc.Routes = append(tc.Routes, tr)
	}
	return tc, errors.Join(errs...)
}

func (c *Config) area(what string, a AreaConfig, fail func(string, ...any)) toss.Area {
	s := mergeArea(a.AreaSettings, c.AreaDefaults)
	ta := toss.Area{
		Tag: a.Tag, Description: a.Description, Group: s.Group, Charset: strings.ToUpper(s.Charset),
		DupeHistory: s.DupeHistory, PurgeDays: s.PurgeDays, MaxMessages: s.MaxMessages,
	}
	switch strings.ToLower(a.Type) {
	case "", "echo":
		ta.Kind = msgbase.Echo
	case "local":
		ta.Kind = msgbase.Local
	default:
		fail("%s: type must be echo or local", what)
	}
	switch strings.ToLower(s.DupeCheck) {
	case "":
	case "off":
		ta.DupeCheck = toss.DupeOff
	case "del", "delete":
		ta.DupeCheck = toss.DupeDelete
	case "move":
		ta.DupeCheck = toss.DupeMove
	default:
		fail("%s: dupe_check must be off, del or move", what)
	}
	if s.AKA != "" {
		a, err := ftn.ParseAddr(s.AKA)
		if err != nil {
			fail("%s.aka: %v", what, err)
		}
		ta.AKA = a
	}
	ta.SeenByKeepAll = s.SeenByKeepAll != nil && *s.SeenByKeepAll
	for _, k := range s.SeenByKeep {
		n, bad := msgtext.ParseNodes([]byte(k))
		if bad > 0 || len(n) != 1 {
			fail("%s.seen_by_keep: %q is not a net/node address", what, k)
			continue
		}
		ta.SeenByKeep = append(ta.SeenByKeep, n[0])
	}
	return ta
}

func (c *Config) fileArea(what string, a FileAreaConfig, fail func(string, ...any)) toss.FileArea {
	ta := toss.FileArea{Tag: a.Tag, Description: a.Description, Group: a.Group, Path: a.Path, Passthrough: a.Passthrough, PurgeDays: a.PurgeDays}
	if a.PurgeDays < 0 {
		fail("%s.purge_days cannot be negative", what)
	}
	if a.AKA != "" {
		aka, err := ftn.ParseAddr(a.AKA)
		if err != nil {
			fail("%s.aka: %v", what, err)
		}
		ta.AKA = aka
	}
	return ta
}

func mergeLink(s, d LinkSettings) LinkSettings {
	if s.OurAKA == "" {
		s.OurAKA = d.OurAKA
	}
	if s.EchoFlavor == "" {
		s.EchoFlavor = d.EchoFlavor
	}
	if s.NetmailFlavor == "" {
		s.NetmailFlavor = d.NetmailFlavor
	}
	if s.AllowEmptyPktPassword == nil {
		s.AllowEmptyPktPassword = d.AllowEmptyPktPassword
	}
	if s.AutoCreate == nil {
		s.AutoCreate = d.AutoCreate
	}
	if s.AutoCreateArea == nil {
		s.AutoCreateArea = d.AutoCreateArea
	}
	if s.Groups == nil {
		s.Groups = d.Groups
	}
	if s.FileFlavor == "" {
		s.FileFlavor = d.FileFlavor
	}
	if s.FileAutoCreate == nil {
		s.FileAutoCreate = d.FileAutoCreate
	}
	if s.FileAutoCreateArea == nil {
		s.FileAutoCreateArea = d.FileAutoCreateArea
	}
	return s
}

func mergeArea(s, d AreaSettings) AreaSettings {
	if s.Group == "" {
		s.Group = d.Group
	}
	if s.Charset == "" {
		s.Charset = d.Charset
	}
	if s.DupeCheck == "" {
		s.DupeCheck = d.DupeCheck
	}
	if s.DupeHistory == 0 {
		s.DupeHistory = d.DupeHistory
	}
	if s.PurgeDays == 0 {
		s.PurgeDays = d.PurgeDays
	}
	if s.MaxMessages == 0 {
		s.MaxMessages = d.MaxMessages
	}
	if s.AKA == "" {
		s.AKA = d.AKA
	}
	if s.SeenByKeepAll == nil {
		s.SeenByKeepAll = d.SeenByKeepAll
	}
	if s.SeenByKeep == nil {
		s.SeenByKeep = d.SeenByKeep
	}
	return s
}
