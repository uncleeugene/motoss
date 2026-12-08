package toss

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/uncleeugene/motoss/bso"
	"github.com/uncleeugene/motoss/bundle"
	"github.com/uncleeugene/motoss/ftn"
	"github.com/uncleeugene/motoss/msgbase"
	"github.com/uncleeugene/motoss/msgtext"
	"github.com/uncleeugene/motoss/nodelist"
	"github.com/uncleeugene/motoss/pkt"
)

// Stats counts what a run did. The JSON form is what the statistics file
// records (see cmd/motoss).
type Stats struct {
	Packets  int   `json:"packets,omitempty"` // packets tossed
	Bundles  int   `json:"bundles,omitempty"` // bundles unpacked
	BytesIn  int64 `json:"bytes_in,omitempty"`
	Echomail int   `json:"echomail,omitempty"`
	Netmail  int   `json:"netmail,omitempty"`
	Stored   int   `json:"stored,omitempty"` // messages stored in the base
	// Passthrough counts echomail forwarded without being stored.
	Passthrough int `json:"passthrough,omitempty"`
	Dupes       int `json:"dupes,omitempty"`
	Bad         int `json:"bad,omitempty"`          // messages put in the bad area (or dropped without one)
	Forwarded   int `json:"forwarded,omitempty"`    // echomail copies sent to links
	Routed      int `json:"routed,omitempty"`       // netmail sent on to other systems
	Exported    int `json:"exported,omitempty"`     // local messages exported
	Delivered   int `json:"delivered,omitempty"`    // local netmail to this system, kept here
	Purged      int `json:"purged,omitempty"`       // old messages removed
	FilesPurged int `json:"files_purged,omitempty"` // old files removed from file areas
	Areafix     int `json:"areafix,omitempty"`      // areafix requests processed
	Filefix     int `json:"filefix,omitempty"`      // filefix requests processed
	// File echoes: files received (dupes not counted), their size,
	// duplicates dropped and copies sent to links.
	Tics           int   `json:"tics,omitempty"`
	FileBytes      int64 `json:"file_bytes,omitempty"`
	FileDupes      int   `json:"file_dupes,omitempty"`
	FilesForwarded int   `json:"files_forwarded,omitempty"`
	Hatched        int   `json:"hatched,omitempty"`   // files sent from this system
	Announced      int   `json:"announced,omitempty"` // new files announced
	// NodelistsUpdated counts the nodelists that changed.
	NodelistsUpdated int `json:"nodelists_updated,omitempty"`
	// FileAreas counts per file area, by tag as configured.
	FileAreas map[string]*FileAreaStats `json:"file_areas,omitempty"`
	// Areas counts per echo area, by tag as configured.
	Areas map[string]*AreaStats `json:"areas,omitempty"`
	// Links counts per system the mail came from or went to, by address.
	Links map[string]*LinkStats `json:"links,omitempty"`
	// Rejected lists packets set aside (renamed .bad or .sec), with why.
	Rejected []string `json:"-"`
	// AutoCreated lists the areas created from incoming echomail; the
	// configuration should be updated to keep them.
	AutoCreated []string `json:"-"`
	// Waiting lists links whose outbound was busy; their mail stays in
	// the temporary outbound for the next run.
	Waiting  []string `json:"-"`
	Warnings []string `json:"-"`
}

// AreaStats counts what happened in one echo area.
type AreaStats struct {
	Received  int `json:"received,omitempty"`  // echomail from links, dupes not counted
	Dupes     int `json:"dupes,omitempty"`     // duplicates from links
	Local     int `json:"local,omitempty"`     // messages written here and sent
	Forwarded int `json:"forwarded,omitempty"` // copies sent to links
}

// LinkStats counts the traffic with one system.
type LinkStats struct {
	PacketsIn   int   `json:"packets_in,omitempty"`
	BytesIn     int64 `json:"bytes_in,omitempty"`
	MessagesIn  int   `json:"messages_in,omitempty"`
	MessagesOut int   `json:"messages_out,omitempty"` // echomail copies and netmail sent to it
	PacketsOut  int   `json:"packets_out,omitempty"`  // packets packed into its outbound
	FilesIn     int   `json:"files_in,omitempty"`     // files received through file echoes
	FilesOut    int   `json:"files_out,omitempty"`    // files sent to it
}

func (st *Stats) area(tag string) *AreaStats {
	if st.Areas == nil {
		st.Areas = map[string]*AreaStats{}
	}
	a := st.Areas[tag]
	if a == nil {
		a = &AreaStats{}
		st.Areas[tag] = a
	}
	return a
}

func (st *Stats) link(addr ftn.Addr) *LinkStats {
	if st.Links == nil {
		st.Links = map[string]*LinkStats{}
	}
	k := addr.String()
	l := st.Links[k]
	if l == nil {
		l = &LinkStats{}
		st.Links[k] = l
	}
	return l
}

// Empty reports whether nothing was counted.
func (st *Stats) Empty() bool {
	return st.Packets == 0 && st.Bundles == 0 && st.Echomail == 0 && st.Netmail == 0 && st.Bad == 0 &&
		st.Forwarded == 0 && st.Routed == 0 && st.Exported == 0 && st.Purged == 0 && st.Areafix == 0 && st.Filefix == 0 &&
		st.FilesPurged == 0 && st.Tics == 0 && st.FileDupes == 0 && st.FilesForwarded == 0 && st.Hatched == 0 && st.Announced == 0 && st.NodelistsUpdated == 0 &&
		len(st.Areas) == 0 && len(st.Links) == 0 && len(st.FileAreas) == 0
}

// Tosser processes mail between the inbound, the message base and the
// outbound.
type Tosser struct {
	cfg  Config
	base msgbase.Base
	ob   bso.Outbound
	// Now returns the current time (replaceable in tests).
	Now func() time.Time
	// Log receives a line per notable event (default: discarded).
	Log *log.Logger
	// OnChange, if set, is told about configuration changes the tosser
	// makes (areafix subscriptions, areas created from echomail) so they
	// can be saved. An error aborts the packet being tossed.
	OnChange func([]Change) error

	areaIDs map[string]int64 // upper-case tag -> base area id
	nl      *nodelist.Index  // opened on first use
}

// New prepares a tosser and makes sure the base has every configured area.
func New(cfg Config, base msgbase.Base) (*Tosser, error) {
	if len(cfg.Addresses) == 0 {
		return nil, errors.New("toss: no system address configured")
	}
	cfg.withDefaults()
	t := &Tosser{
		cfg:  cfg,
		base: base,
		ob:   bso.Outbound{Root: cfg.Outbound, DefaultZone: cfg.DefaultZone},
		Now:  time.Now,
		Log:  log.New(io.Discard, "", 0),
	}
	if e, ok := base.(interface{ EnsureDupes() error }); ok {
		if err := e.EnsureDupes(); err != nil {
			return nil, err
		}
	}
	if err := t.syncAreas(); err != nil {
		return nil, err
	}
	return t, nil
}

// syncAreas creates the configured areas missing from the base. Areas in
// the base but not in the configuration are left alone (with their mail).
func (t *Tosser) syncAreas() error {
	existing, err := t.base.Areas()
	if err != nil {
		return err
	}
	t.areaIDs = map[string]int64{}
	for _, a := range existing {
		t.areaIDs[strings.ToUpper(a.Tag)] = a.ID
	}
	want := []msgbase.Area{}
	for _, special := range []struct {
		tag  string
		kind msgbase.AreaKind
	}{{t.cfg.NetmailArea, msgbase.Netmail}, {t.cfg.BadArea, msgbase.Bad}, {t.cfg.DupeArea, msgbase.Dupe}} {
		if special.tag != "" {
			want = append(want, msgbase.Area{Tag: special.tag, Kind: special.kind})
		}
	}
	for _, a := range t.cfg.Areas {
		if !a.Passthrough { // passthrough areas are not in the message base
			want = append(want, t.baseArea(&a))
		}
	}
	return t.base.Update(func(b msgbase.Base) error {
		for i := range want {
			if _, ok := t.areaIDs[strings.ToUpper(want[i].Tag)]; ok {
				continue
			}
			if err := b.CreateArea(&want[i]); err != nil {
				return fmt.Errorf("creating area %s: %w", want[i].Tag, err)
			}
			t.areaIDs[strings.ToUpper(want[i].Tag)] = want[i].ID
		}
		return nil
	})
}

func (t *Tosser) baseArea(a *Area) msgbase.Area {
	out := msgbase.Area{Tag: a.Tag, Kind: a.Kind, Description: a.Description, Group: a.Group, DefaultCharset: a.Charset}
	if a.AKA.Zone != 0 {
		out.AKA = a.AKA.String()
	}
	return out
}

// Run does a full pass: expire old duplicate records, purge old messages,
// toss the inbound, process file echoes, update the nodelists, announce
// new files, export local messages, and pack the outbound.
func (t *Tosser) Run() (*Stats, error) {
	st := &Stats{}
	if err := t.ExpireDupes(); err != nil {
		return st, err
	}
	if err := t.Purge(st); err != nil {
		return st, err
	}
	if err := t.TossInbound(st); err != nil {
		return st, err
	}
	if err := t.TossTics(st); err != nil {
		return st, err
	}
	if err := t.UpdateNodelists(st); err != nil {
		return st, err
	}
	if err := t.Announce(st); err != nil {
		return st, err
	}
	if err := t.Export(st); err != nil {
		return st, err
	}
	return st, t.Pack(st)
}

// Purge removes old messages from the areas that have limits, and old
// files from the file areas.
func (t *Tosser) Purge(st *Stats) error {
	if err := t.PurgeFiles(st); err != nil {
		return err
	}
	for _, a := range t.cfg.Areas {
		if a.Passthrough || (a.PurgeDays == 0 && a.MaxMessages == 0) {
			continue
		}
		id, ok := t.areaIDs[strings.ToUpper(a.Tag)]
		if !ok {
			continue
		}
		rule := msgbase.PurgeRule{MaxCount: a.MaxMessages}
		if a.PurgeDays > 0 {
			rule.Before = t.Now().AddDate(0, 0, -a.PurgeDays)
		}
		n, err := t.base.Purge(id, rule)
		if err != nil {
			return err
		}
		st.Purged += n
	}
	return nil
}

// ExpireDupes forgets duplicate records older than each area's history.
func (t *Tosser) ExpireDupes() error {
	ds, ok := t.base.(msgbase.DupeStore)
	if !ok {
		return nil
	}
	for _, a := range t.cfg.Areas {
		if _, err := ds.ExpireDupes(a.Tag, t.Now().AddDate(0, 0, -a.DupeHistory)); err != nil {
			return err
		}
	}
	return nil
}

// ---- inbound ---------------------------------------------------------------

// TossInbound processes packets and bundles from both inbounds, oldest
// first. Packets left in the temporary inbound by an interrupted run are
// tossed first.
func (t *Tosser) TossInbound(st *Stats) error {
	for _, in := range []struct {
		dir    string
		secure bool
	}{{t.cfg.SecureInbound, true}, {t.cfg.InsecureInbound, false}} {
		if in.dir == "" {
			continue
		}
		temp := filepath.Join(t.cfg.TempInbound, map[bool]string{true: "secure", false: "insecure"}[in.secure])
		if err := os.MkdirAll(temp, 0o755); err != nil {
			return err
		}
		// Leftovers first, then the inbound itself.
		for _, dir := range []string{temp, in.dir} {
			files, err := oldestFirst(dir)
			if err != nil {
				return err
			}
			for _, f := range files {
				name := filepath.Base(f)
				switch {
				case strings.EqualFold(filepath.Ext(name), ".pkt"):
					if err := t.TossPacket(f, in.secure, st); err != nil {
						return err
					}
				case dir == in.dir && bundle.IsBundleName(name):
					if err := t.tossBundle(f, temp, in.secure, st); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func oldestFirst(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	type file struct {
		path string
		mod  time.Time
	}
	var files []file
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			files = append(files, file{filepath.Join(dir, e.Name()), info.ModTime()})
		}
	}
	sort.Slice(files, func(i, j int) bool {
		if !files[i].mod.Equal(files[j].mod) {
			return files[i].mod.Before(files[j].mod)
		}
		return files[i].path < files[j].path
	})
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = f.path
	}
	return out, nil
}

func (t *Tosser) tossBundle(path, temp string, secure bool, st *Stats) error {
	res, err := bundle.Unpack(path, temp, bundle.Limits{}, nil)
	if err != nil {
		var ue *bundle.UnsupportedError
		if errors.As(err, &ue) {
			// Left in place: an unpacker may be configured later.
			st.Warnings = append(st.Warnings, fmt.Sprintf("%s: %v", filepath.Base(path), err))
			return nil
		}
		t.reject(path, ".bad", err.Error(), st)
		return nil
	}
	for _, s := range res.Skipped {
		st.Warnings = append(st.Warnings, fmt.Sprintf("%s: skipped %s", filepath.Base(path), s))
	}
	// The packets are safe in the temporary inbound; the bundle can go.
	if err := os.Remove(path); err != nil {
		return err
	}
	st.Bundles++
	for _, p := range res.Packets {
		if err := t.TossPacket(p, secure, st); err != nil {
			return err
		}
	}
	return nil
}

// reject sets a file aside by renaming it with suffix (.bad for damaged
// or misaddressed packets, .sec for security violations).
func (t *Tosser) reject(path, suffix, why string, st *Stats) {
	t.Log.Printf("%s set aside as %s: %s", filepath.Base(path), suffix, why)
	if err := os.Rename(path, path+suffix); err != nil {
		why += "; and renaming failed: " + err.Error()
	}
	st.Rejected = append(st.Rejected, fmt.Sprintf("%s: %s", filepath.Base(path), why))
}

// TossPacket tosses one packet in one transaction, then removes it. A
// damaged packet, one not addressed to this system, or one with a wrong
// password is set aside and nothing from it is stored.
func (t *Tosser) TossPacket(path string, secure bool, st *Stats) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	var size int64
	if fi, err := f.Stat(); err == nil {
		size = fi.Size()
	}
	r, err := pkt.NewReader(f)
	if err != nil {
		f.Close()
		t.reject(path, ".bad", err.Error(), st)
		return nil
	}
	var msgs []*pkt.Message
	for {
		m, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if errors.Is(err, pkt.ErrNoTerminator) {
			st.Warnings = append(st.Warnings, filepath.Base(path)+": packet has no terminator")
			break
		}
		if err != nil {
			f.Close()
			t.reject(path, ".bad", err.Error(), st)
			return nil
		}
		msgs = append(msgs, m)
	}
	f.Close()

	h := r.Header
	if !t.cfg.isOurs(h.Dest()) {
		t.reject(path, ".bad", fmt.Sprintf("packet for %s, not for this system", h.Dest()), st)
		return nil
	}
	link := t.cfg.link(h.Orig())
	pw := h.PasswordString()
	pwOK := link != nil && (link.Password == "" || strings.EqualFold(pw, link.Password) ||
		(pw == "" && link.AllowEmptyPktPwd && secure))
	if link != nil && !pwOK {
		t.reject(path, ".sec", fmt.Sprintf("wrong packet password from %s", h.Orig()), st)
		return nil
	}
	// Echomail is only accepted from known links, with the right password,
	// through the secure inbound.
	trusted := link != nil && secure && pwOK && link.Password != ""

	out := newOutbox()
	err = t.base.Update(func(b msgbase.Base) error {
		for _, m := range msgs {
			if err := t.tossMessage(b, m, h.Orig(), link, trusted, out, st); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("toss: %s: %w", filepath.Base(path), err)
	}
	if err := t.writeOutbox(out); err != nil {
		return err
	}
	st.Packets++
	st.BytesIn += size
	ls := st.link(h.Orig())
	ls.PacketsIn++
	ls.BytesIn += size
	ls.MessagesIn += len(msgs)
	return os.Remove(path)
}

func (t *Tosser) tossMessage(b msgbase.Base, m *pkt.Message, from ftn.Addr, link *Link, trusted bool, out *outbox, st *Stats) error {
	conv, err := msgbase.FromPacked(m, from.String(), t.cfg.DefaultZone, t.Now())
	if err != nil {
		return t.toBad(b, &conv.Message, conv.Area, err.Error(), st)
	}
	if conv.Area == "" {
		return t.netmail(b, m, &conv.Message, link, out, st)
	}
	return t.echomail(b, m, &conv, link, trusted, out, st)
}

func (t *Tosser) toBad(b msgbase.Base, m *msgbase.Message, area, why string, st *Stats) error {
	st.Bad++
	id, ok := t.areaIDs[strings.ToUpper(t.cfg.BadArea)]
	if t.cfg.BadArea == "" || !ok {
		t.Log.Printf("dropped (no bad area): %s", why)
		return nil
	}
	m.AreaID, m.OrigArea, m.Reason = id, area, why
	t.Log.Printf("to %s: %s", t.cfg.BadArea, why)
	return b.Add(m)
}

func (t *Tosser) echomail(b msgbase.Base, m *pkt.Message, conv *msgbase.Packed, link *Link, trusted bool, out *outbox, st *Stats) error {
	st.Echomail++
	msg := &conv.Message
	tag := conv.Area
	if !trusted {
		return t.toBad(b, msg, tag, "echomail in an insecure packet", st)
	}
	area := t.cfg.area(tag)
	if area == nil {
		if !link.AutoCreate {
			return t.toBad(b, msg, tag, "unknown area "+strings.ToUpper(tag), st)
		}
		var err error
		if area, err = t.autoCreate(b, tag, link, st); err != nil {
			return err
		}
	}
	if area.Kind != msgbase.Echo {
		return t.toBad(b, msg, tag, area.Tag+" is not an echo area", st)
	}
	if !area.subscribed(link.Addr) {
		return t.toBad(b, msg, tag, fmt.Sprintf("%s is not subscribed to %s", link.Addr, strings.ToUpper(area.Tag)), st)
	}
	if area.DupeCheck != DupeOff {
		if ds, ok := b.(msgbase.DupeStore); ok {
			id := msgbase.DupeID(msg.Text, m.From, m.To, m.DateTime, m.Subject)
			dupe, err := ds.SeenDupe(area.Tag, id, t.Now())
			if err != nil {
				return err
			}
			if dupe {
				st.Dupes++
				st.area(area.Tag).Dupes++
				if area.DupeCheck == DupeMove && t.cfg.DupeArea != "" {
					msg.AreaID, msg.OrigArea, msg.Reason = t.areaIDs[strings.ToUpper(t.cfg.DupeArea)], area.Tag, "duplicate of "+id
					return b.Add(msg)
				}
				return nil
			}
		}
	}
	st.area(area.Tag).Received++
	if area.Passthrough {
		st.Passthrough++
	} else {
		msg.AreaID = t.areaIDs[strings.ToUpper(area.Tag)]
		if err := b.Add(msg); err != nil {
			return err
		}
		st.Stored++
		if err := t.carbonCopy(b, msg); err != nil {
			return err
		}
	}
	src := link.Addr
	t.forwardEcho(area, msg.Text, m, &src, out, st)
	return nil
}

func (t *Tosser) autoCreate(b msgbase.Base, tag string, link *Link, st *Stats) (*Area, error) {
	a := link.AutoCreateArea
	a.Tag = strings.ToUpper(tag)
	if a.Kind == "" {
		a.Kind = msgbase.Echo
	}
	if a.DupeCheck == "" {
		a.DupeCheck = DupeMove
	}
	if a.DupeHistory == 0 {
		a.DupeHistory = 14
	}
	a.Links = []ftn.Addr{link.Addr}
	ba := t.baseArea(&a)
	if id, ok := t.areaIDs[a.Tag]; ok {
		ba.ID = id // in the base already (kept from earlier), not in the config
	} else if err := b.CreateArea(&ba); err != nil {
		return nil, err
	}
	t.areaIDs[a.Tag] = ba.ID
	if t.OnChange != nil {
		if err := t.OnChange([]Change{{Tag: a.Tag, NewArea: &a}}); err != nil {
			return nil, err
		}
	}
	t.cfg.Areas = append(t.cfg.Areas, a)
	st.AutoCreated = append(st.AutoCreated, a.Tag)
	t.Log.Printf("created area %s for %s", a.Tag, link.Addr)
	return &t.cfg.Areas[len(t.cfg.Areas)-1], nil
}

func (t *Tosser) carbonCopy(b msgbase.Base, msg *msgbase.Message) error {
	if t.cfg.CarbonArea == "" {
		return nil
	}
	for _, name := range t.cfg.CarbonTo {
		if strings.EqualFold(string(msg.To), name) {
			c := *msg
			c.ID, c.AreaID, c.CopyOfID = 0, t.areaIDs[strings.ToUpper(t.cfg.CarbonArea)], msg.ID
			c.ReplyToID = 0
			return b.Add(&c)
		}
	}
	return nil
}

// forwardEcho sends a copy of an echomail message to every link of the
// area except the one it came from and the nodes that have it already
// (SEEN-BY). The copies get this system and their recipients added to
// SEEN-BY, and this system added to PATH. source is nil for messages
// written here.
//
// Zone gating, as in hpt: the recipients are split by whether they are in
// the zone the message came from. When it came from another zone than
// the area's address, the copy for the recipients outside that zone loses
// the other zone's SEEN-BY (but for the area's SeenByKeep entries), since
// those 2D addresses mean nothing here and could even match local nodes.
// Unlike hpt, those recipients are also checked against the stripped
// SEEN-BY, so such a collision cannot stop the message.
func (t *Tosser) forwardEcho(area *Area, text []byte, m *pkt.Message, source *ftn.Addr, out *outbox, st *Stats) {
	our := area.AKA
	if our.Zone == 0 {
		our = t.cfg.main()
	}
	srcZone := our.Zone
	if source != nil {
		srcZone = source.Zone
	}
	seen := msgtext.Parse(text).SeenBy()
	gated := seen
	if our.Zone != srcZone && !area.SeenByKeepAll {
		gated = keepOnly(seen, area.SeenByKeep)
	}

	var sameZone, otherZone []*Link
	for _, la := range area.Links {
		if source != nil && la.Is4D(*source) {
			continue
		}
		l := t.cfg.link(la)
		if l == nil {
			st.Warnings = append(st.Warnings, fmt.Sprintf("%s: subscriber %s is not a link", area.Tag, la))
			continue
		}
		if la.Zone == srcZone {
			sameZone = append(sameZone, l)
		} else {
			otherZone = append(otherZone, l)
		}
	}
	t.sendEcho(area, text, m, our, seen, sameZone, false, out, st)
	t.sendEcho(area, text, m, our, gated, otherZone, false, out, st)
}

// keepOnly returns the SEEN-BY entries that are in keep.
func keepOnly(seen, keep []msgtext.Node2D) []msgtext.Node2D {
	var out []msgtext.Node2D
	for _, n := range seen {
		for _, k := range keep {
			if n == k {
				out = append(out, n)
				break
			}
		}
	}
	return out
}

// sendEcho queues a copy with SEEN-BY based on seen for the links that do
// not appear in it (all of them with force, for a rescan). Points never
// appear in SEEN-BY, so they always get it.
func (t *Tosser) sendEcho(area *Area, text []byte, m *pkt.Message, our ftn.Addr, seen []msgtext.Node2D, links []*Link, force bool, out *outbox, st *Stats) {
	inSeen := map[msgtext.Node2D]bool{}
	for _, n := range seen {
		inSeen[n] = true
	}
	var targets []*Link
	for _, l := range links {
		if !force && l.Addr.Point == 0 && inSeen[msgtext.Node2D{Net: l.Addr.Net, Node: l.Addr.Node}] {
			continue
		}
		targets = append(targets, l)
	}
	if len(targets) == 0 {
		return
	}
	our2D := msgtext.Node2D{Net: our.Net, Node: our.Node}
	newSeen := append(append([]msgtext.Node2D(nil), seen...), our2D)
	for _, l := range targets {
		if l.Addr.Point == 0 {
			newSeen = append(newSeen, msgtext.Node2D{Net: l.Addr.Net, Node: l.Addr.Node})
		}
	}
	tx := msgtext.Parse(text)
	tx.SetSeenBy(newSeen, msgtext.DefaultLineWidth)
	tx.AddPath(our2D, msgtext.DefaultLineWidth)
	full := append([]byte("AREA:"+strings.ToUpper(area.Tag)+"\r"), tx.Bytes()...)
	for _, l := range targets {
		aka := t.cfg.ourAKA(l)
		out.add(l, "e", l.EchoFlavor, &pkt.Message{
			OrigNet: aka.Net, OrigNode: aka.Node, DestNet: l.Addr.Net, DestNode: l.Addr.Node,
			DateTime: m.DateTime, To: m.To, From: m.From, Subject: m.Subject, Text: full,
		})
		st.Forwarded++
		st.area(area.Tag).Forwarded++
		st.link(l.Addr).MessagesOut++
	}
}

// viaLine is an FTS-4009 Via line for this system.
func (t *Tosser) viaLine(our ftn.Addr) string {
	return fmt.Sprintf("%s @%s %s", our, t.Now().UTC().Format("20060102.150405.UTC"), t.cfg.ProductName)
}

func (t *Tosser) netmail(b msgbase.Base, m *pkt.Message, msg *msgbase.Message, link *Link, out *outbox, st *Stats) error {
	st.Netmail++
	dest, err := ftn.ParseAddr(msg.DestAddr)
	if err != nil {
		return t.toBad(b, msg, "", "netmail without a destination", st)
	}
	if rb := t.robotFor(msg.To); rb != nil && t.cfg.isOurs(dest) {
		return t.areafix(b, msg, link, rb, out, st)
	}
	if t.cfg.isOurs(dest) {
		id, ok := t.areaIDs[strings.ToUpper(t.cfg.NetmailArea)]
		if !ok {
			return t.toBad(b, msg, "", "no netmail area configured", st)
		}
		msg.AreaID = id
		if err := b.Add(msg); err != nil {
			return err
		}
		st.Stored++
		return nil
	}
	// In transit: pass it on, adding our Via line. Only for links, so the
	// system is not an open relay.
	if link == nil {
		return t.toBad(b, msg, "", fmt.Sprintf("netmail for %s from %s, which is not a link: not relayed", dest, msg.FromLink), st)
	}
	via, flavor, err := t.route(dest)
	if err != nil {
		return t.toBad(b, msg, "", err.Error(), st)
	}
	tx := msgtext.Parse(m.Text)
	tx.AddVia(t.viaLine(t.cfg.ourAKA(via)))
	fwd := *m
	fwd.Text = tx.Bytes()
	out.add(via, "n", flavor, &fwd)
	st.Routed++
	st.link(via.Addr).MessagesOut++
	return nil
}

// ---- export ----------------------------------------------------------------

// Export sends the messages written locally (state "local") and marks them
// exported, in one transaction. Netmail written to one of this system's
// own addresses is not routed (a catch-all route would send it to the
// uplink): it has arrived, and is only marked exported.
func (t *Tosser) Export(st *Stats) error {
	pending, err := t.base.Pending()
	if err != nil || len(pending) == 0 {
		return err
	}
	areas, err := t.base.Areas()
	if err != nil {
		return err
	}
	byID := map[int64]msgbase.Area{}
	for _, a := range areas {
		byID[a.ID] = a
	}
	out := newOutbox()
	var done []int64
	for i := range pending {
		m := &pending[i]
		ba := byID[m.AreaID]
		switch ba.Kind {
		case msgbase.Echo:
			if area := t.cfg.area(ba.Tag); area != nil {
				t.forwardEcho(area, m.Text, msgbase.ToPacked(m, "", 0, 0, 0, 0), nil, out, st)
				st.area(area.Tag).Local++
			}
		case msgbase.Netmail:
			dest, err := ftn.ParseAddr(m.DestAddr)
			if err != nil {
				st.Warnings = append(st.Warnings, fmt.Sprintf("local netmail %d has no valid destination; not sent", m.ID))
				continue
			}
			if t.cfg.isOurs(dest) {
				done = append(done, m.ID)
				st.Delivered++
				continue
			}
			via, flavor, err := t.routeLocal(dest, m.Attr)
			if err != nil {
				st.Warnings = append(st.Warnings, fmt.Sprintf("local netmail %d: %v; not sent", m.ID, err))
				continue
			}
			orig, _ := ftn.ParseAddr(m.OrigAddr)
			if orig.Zone == 0 {
				orig = t.cfg.ourAKA(via)
			}
			pm := msgbase.ToPacked(m, "", orig.Net, orig.Node, dest.Net, dest.Node)
			tx := msgtext.Parse(pm.Text)
			tx.AddVia(t.viaLine(t.cfg.ourAKA(via)))
			pm.Text = tx.Bytes()
			out.add(via, "n", flavor, pm)
			st.link(via.Addr).MessagesOut++
		}
		done = append(done, m.ID)
		st.Exported++
	}
	// Written to the temporary outbound first: if that fails, the
	// messages stay pending and are exported again next time.
	if err := t.writeOutbox(out); err != nil {
		return err
	}
	return t.base.MarkExported(done, t.Now())
}
