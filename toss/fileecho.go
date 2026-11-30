package toss

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/uncleeugene/motoss/bso"
	"github.com/uncleeugene/motoss/ftn"
	"github.com/uncleeugene/motoss/tic"
)

// FileAreaStats counts what happened in one file area.
type FileAreaStats struct {
	Received  int   `json:"received,omitempty"`  // files from links, dupes not counted
	Bytes     int64 `json:"bytes,omitempty"`     // their size
	Forwarded int   `json:"forwarded,omitempty"` // copies sent to links
}

func (st *Stats) fileArea(tag string) *FileAreaStats {
	if st.FileAreas == nil {
		st.FileAreas = map[string]*FileAreaStats{}
	}
	a := st.FileAreas[tag]
	if a == nil {
		a = &FileAreaStats{}
		st.FileAreas[tag] = a
	}
	return a
}

// TossTics processes the TIC files in both inbounds, oldest first: it
// checks each, stores its file in the file area (unless the area is
// passthrough) and sends it on to the area's other links. A TIC whose file
// has not arrived yet waits for a later run (up to StaleTic).
//
// TICs are checked as htick does: the sender (From) must be a link
// subscribed to the area, the TIC password must match the link's, and the
// file must have the size and CRC the TIC gives. A TIC whose Path shows it
// has been here before is a duplicate and is dropped with its file.
// Rejected TICs are renamed .bad or .sec; their files stay in the inbound.
func (t *Tosser) TossTics(st *Stats) error {
	for _, in := range []struct {
		dir    string
		secure bool
	}{{t.cfg.SecureInbound, true}, {t.cfg.InsecureInbound, false}} {
		if in.dir == "" {
			continue
		}
		files, err := oldestFirst(in.dir)
		if err != nil {
			return err
		}
		for _, f := range files {
			if strings.EqualFold(filepath.Ext(f), ".tic") {
				if err := t.tossTic(f, in.secure, st); err != nil {
					return fmt.Errorf("tic: %s: %w", filepath.Base(f), err)
				}
			}
		}
	}
	return nil
}

func (t *Tosser) tossTic(path string, secure bool, st *Stats) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	tk, err := tic.Parse(data)
	if err != nil {
		t.reject(path, ".bad", err.Error(), st)
		return nil
	}
	from, err := ftn.ParseAddr(tk.From)
	if err != nil {
		t.reject(path, ".bad", fmt.Sprintf("From %q is not an address", tk.From), st)
		return nil
	}
	link := t.cfg.link(from)
	if link == nil {
		t.reject(path, ".sec", fmt.Sprintf("TIC from %s, which is not a link", from), st)
		return nil
	}
	if tk.To != "" {
		if to, err := ftn.ParseAddr(tic.ToAddr(tk.To)); err == nil && !t.cfg.isOurs(to) {
			t.reject(path, ".bad", fmt.Sprintf("TIC for %s, not for this system", to), st)
			return nil
		}
	}
	switch pw := link.ticPassword(); {
	case pw != "" && !strings.EqualFold(strings.TrimSpace(tk.Pw), pw):
		t.reject(path, ".sec", fmt.Sprintf("wrong TIC password from %s", from), st)
		return nil
	case pw == "" && !secure:
		t.reject(path, ".sec", fmt.Sprintf("TIC from %s in the insecure inbound, and the link has no password", from), st)
		return nil
	}

	file, err := findFile(filepath.Dir(path), tk.File)
	if err != nil {
		return err
	}
	if file == "" {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if t.Now().Sub(info.ModTime()) > t.cfg.StaleTic {
			t.reject(path, ".bad", fmt.Sprintf("its file %s never arrived", tk.File), st)
		} else {
			t.Log.Printf("tic: %s waits for its file %s", filepath.Base(path), tk.File)
		}
		return nil
	}
	info, err := os.Stat(file)
	if err != nil {
		return err
	}
	if tk.Size >= 0 && info.Size() != tk.Size {
		t.reject(path, ".bad", fmt.Sprintf("%s has %d bytes, the TIC says %d", filepath.Base(file), info.Size(), tk.Size), st)
		return nil
	}
	if tk.HasCRC {
		crc, err := crcFile(file)
		if err != nil {
			return err
		}
		if crc != tk.CRC {
			t.reject(path, ".bad", fmt.Sprintf("%s has CRC %08X, the TIC says %08X", filepath.Base(file), crc, tk.CRC), st)
			return nil
		}
	}

	area := t.cfg.fileArea(tk.Area)
	if area == nil {
		if !link.FileAutoCreate {
			t.reject(path, ".bad", "unknown file area "+strings.ToUpper(tk.Area), st)
			return nil
		}
		if area, err = t.autoCreateFileArea(tk, link, st); err != nil {
			return err
		}
	}
	if !area.subscribed(link.Addr) {
		t.reject(path, ".bad", fmt.Sprintf("%s is not subscribed to file area %s", link.Addr, strings.ToUpper(area.Tag)), st)
		return nil
	}
	for _, p := range tk.Path {
		if a, err := ftn.ParseAddr(tic.PathAddr(p)); err == nil && t.cfg.isOurs(a) {
			t.Log.Printf("tic: %s in %s from %s has been here before; dropped", tk.File, area.Tag, from)
			st.FileDupes++
			if err := os.Remove(file); err != nil {
				return err
			}
			return os.Remove(path)
		}
	}

	stored := ""
	if !area.Passthrough {
		dir := t.cfg.fileAreaDir(area)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := t.replaceFiles(dir, tk.Replaces, tk.File, st); err != nil {
			return err
		}
		stored = filepath.Join(dir, tk.File)
		if err := linkOrCopy(file, stored); err != nil {
			return err
		}
		// Files keep the time the sender gave them (binkd sets it); purging
		// goes by the time they arrived here.
		if err := os.Chtimes(stored, t.Now(), t.Now()); err != nil {
			return err
		}
		if err := setDescription(dir, tk.File, tk.Description()); err != nil {
			return err
		}
	}
	if err := t.forwardFile(area, tk, link, file, stored, st); err != nil {
		return err
	}

	if err := t.recordAnnounce(area, tk.File, info.Size(), tk.Description(), from.String(), tk.Origin); err != nil {
		return err
	}
	t.Log.Printf("tic: %s (%d bytes) in %s from %s", tk.File, info.Size(), area.Tag, from)
	st.Tics++
	st.FileBytes += info.Size()
	fa := st.fileArea(area.Tag)
	fa.Received++
	fa.Bytes += info.Size()
	st.link(from).FilesIn++
	// The file and the TIC go last: if anything above failed, the next run
	// tries again.
	if err := os.Remove(file); err != nil {
		return err
	}
	return os.Remove(path)
}

// forwardFile sends the file to the area's links that do not have it
// (from is the link it came from; nil for a file hatched here): for
// each, a TIC in its outbound directory, and the flow file lines for both
// queued in the temporary outbound (Pack adds them when the link is not
// busy). A stored file is sent from the area and stays there; for a
// passthrough area each link gets a link of the file in PassFileDir that
// the mailer removes after sending.
func (t *Tosser) forwardFile(area *FileArea, tk *tic.Tic, from *Link, file, stored string, st *Stats) error {
	seen := map[string]bool{}
	var seenBy []string
	addSeen := func(s string) {
		a, err := ftn.ParseAddr(s)
		if err != nil {
			return
		}
		if k := key4D(a); !seen[k] {
			seen[k] = true
			seenBy = append(seenBy, s)
		}
	}
	for _, s := range tk.SeenBy {
		addSeen(s)
	}
	var targets []*Link
	for _, la := range area.Links {
		if (from != nil && la.Is4D(from.Addr)) || seen[key4D(la)] {
			continue
		}
		l := t.cfg.link(la)
		if l == nil {
			st.Warnings = append(st.Warnings, fmt.Sprintf("file area %s: subscriber %s is not a link", area.Tag, la))
			continue
		}
		targets = append(targets, l)
	}
	if len(targets) == 0 {
		return nil
	}

	our := t.fileAKA(area)
	path := append(append([]string(nil), tk.Path...), t.pathLine(our))
	addSeen(our.String())
	if from != nil {
		addSeen(from.Addr.String())
	}
	for _, l := range targets {
		addSeen(l.Addr.String())
	}

	for _, l := range targets {
		src, prefix := stored, "" // sent from the area, which keeps it
		if area.Passthrough {
			src, prefix = filepath.Join(t.cfg.PassFileDir, addrDirName(l.Addr), tk.File), "^"
			if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
				return err
			}
			if err := linkOrCopy(file, src); err != nil {
				return err
			}
		}
		out := *tk
		out.Path, out.SeenBy = path, seenBy
		if err := t.sendFile(area, &out, l, prefix+src, st); err != nil {
			return err
		}
	}
	return nil
}

// sendFile addresses a TIC to a link and queues it with the file (a flow
// file line: the path with its prefix).
func (t *Tosser) sendFile(area *FileArea, tk *tic.Tic, l *Link, fileLine string, st *Stats) error {
	tk.From = t.fileAKA(area).String()
	if area.AKA.Zone == 0 {
		tk.From = t.cfg.ourAKA(l).String()
	}
	tk.To = l.Addr.String()
	tk.Pw = l.ticPassword()
	tk.Created = "by " + t.cfg.ProductName
	ticPath, err := t.writeOutTic(l, tk.Bytes())
	if err != nil {
		return err
	}
	if err := t.queueFlow(l, []string{fileLine, "^" + ticPath}); err != nil {
		return err
	}
	st.FilesForwarded++
	st.fileArea(area.Tag).Forwarded++
	st.link(l.Addr).FilesOut++
	return nil
}

func (t *Tosser) fileAKA(area *FileArea) ftn.Addr {
	if area.AKA.Zone != 0 {
		return area.AKA
	}
	return t.cfg.main()
}

// pathLine is this system's TIC Path entry: the address, the time in Unix
// seconds and as text.
func (t *Tosser) pathLine(our ftn.Addr) string {
	now := t.Now().UTC()
	return fmt.Sprintf("%s %d %s", our, now.Unix(), now.Format("Mon Jan 02 15:04:05 2006 UTC"))
}

// resendFile sends a file of a file area to a link again (filefix
// %RESEND), with a TIC made from what is known here: its description in
// files.bbs, size and CRC. It returns the status for the reply.
func (t *Tosser) resendFile(name, tag string, l *Link, st *Stats) (string, error) {
	area := t.cfg.fileArea(tag)
	switch {
	case area == nil:
		return "not found", nil
	case area.Passthrough:
		return "passthrough area, no files kept", nil
	case strings.ContainsAny(name, `/\:`) || name == "." || name == ".." || strings.EqualFold(name, filesBBS):
		return "no such file", nil
	}
	dir := t.cfg.fileAreaDir(area)
	path, err := findFile(dir, name)
	if errors.Is(err, os.ErrNotExist) || (err == nil && path == "") {
		return "no such file", nil
	}
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	crc, err := crcFile(path)
	if err != nil {
		return "", err
	}
	name = filepath.Base(path)
	our := t.fileAKA(area)
	tk := &tic.Tic{Area: strings.ToUpper(area.Tag), AreaDesc: area.Description, File: name,
		Size: info.Size(), CRC: crc, HasCRC: true, Origin: our.String(),
		Path: []string{t.pathLine(our)}, SeenBy: []string{our.String(), l.Addr.String()}}
	desc, err := description(dir, name)
	if err != nil {
		return "", err
	}
	if len(desc) > 0 {
		tk.Desc = desc[:1]
	}
	if len(desc) > 1 {
		tk.LDesc = desc
	}
	if err := t.sendFile(area, tk, l, path, st); err != nil {
		return "", err
	}
	t.Log.Printf("filefix: %s of %s sent again to %s", name, area.Tag, l.Addr)
	return "sent", nil
}

// writeOutTic writes a TIC for a link into its outbound directory under a
// new name. The mailer sends it once it is in a flow file.
func (t *Tosser) writeOutTic(l *Link, data []byte) (string, error) {
	dir, _ := t.ob.Dir(l.Addr)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	for {
		var r [4]byte
		rand.Read(r[:])
		path := filepath.Join(dir, hex.EncodeToString(r[:])+".tic")
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(data)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(path)
			return "", err
		}
		return path, nil
	}
}

// queueFlow leaves flow file lines for a link in the temporary outbound,
// for Pack to add.
func (t *Tosser) queueFlow(l *Link, lines []string) error {
	if err := os.MkdirAll(t.cfg.TempOutbound, 0o755); err != nil {
		return err
	}
	path := filepath.Join(t.cfg.TempOutbound, strings.TrimSuffix(tempName(l.Addr, "f", l.FileFlavor), ".pkt")+".flow")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// packFlow adds the lines of a queued flow job to the link's flow file,
// unless its file has gone meanwhile (replaced by a newer one).
func (t *Tosser) packFlow(a ftn.Addr, it packItem) error {
	data, err := os.ReadFile(it.path)
	if err != nil {
		return err
	}
	var lines []string
	for _, line := range strings.Split(string(data), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	for _, line := range t.dropGone(a, lines) {
		if err := t.ob.AddToFlow(a, it.flavor, line); err != nil {
			return err
		}
	}
	return os.Remove(it.path)
}

// pruneFlows removes from a link's flow files the files that no longer
// exist, with the TIC sent after each: a file replaced or purged before
// the link fetched it. Otherwise the link would get the TIC alone and
// wait for a file that never comes. The caller holds the busy flag.
func (t *Tosser) pruneFlows(a ftn.Addr) error {
	for _, f := range bso.Flavors {
		if err := t.ob.RewriteFlow(a, f, func(lines []string) []string { return t.dropGone(a, lines) }); err != nil {
			return err
		}
	}
	return nil
}

// dropGone returns flow file lines without those for missing files, and
// without the TIC line ("^....tic") right after such a line; that TIC is
// deleted. Lines the mailer marked as sent ("~") are kept.
func (t *Tosser) dropGone(a ftn.Addr, lines []string) []string {
	var out []string
	dropTic := false
	for _, l := range lines {
		raw := strings.TrimSpace(l)
		if raw == "" || raw[0] == '~' {
			out = append(out, l)
			dropTic = false
			continue
		}
		p := raw
		if strings.ContainsRune("^#-@", rune(p[0])) {
			p = p[1:]
		}
		isTic := strings.EqualFold(filepath.Ext(p), ".tic")
		if dropTic && isTic && raw[0] == '^' {
			os.Remove(p)
			dropTic = false
			continue
		}
		dropTic = false
		if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
			t.Log.Printf("%s: %s is gone; no longer sent", a, filepath.Base(p))
			dropTic = !isTic
			continue
		}
		out = append(out, l)
	}
	return out
}

func (t *Tosser) autoCreateFileArea(tk *tic.Tic, link *Link, st *Stats) (*FileArea, error) {
	a := link.FileAutoCreateArea
	a.Tag = strings.ToUpper(tk.Area)
	// The description goes into the configuration, which is UTF-8; one in
	// another character set is left out.
	if a.Description == "" && utf8.ValidString(tk.AreaDesc) {
		a.Description = tk.AreaDesc
	}
	a.Links = []ftn.Addr{link.Addr}
	if t.OnChange != nil {
		if err := t.OnChange([]Change{{Tag: a.Tag, NewFileArea: &a}}); err != nil {
			return nil, err
		}
	}
	t.cfg.FileAreas = append(t.cfg.FileAreas, a)
	st.AutoCreated = append(st.AutoCreated, a.Tag)
	t.Log.Printf("created file area %s for %s", a.Tag, link.Addr)
	return &t.cfg.FileAreas[len(t.cfg.FileAreas)-1], nil
}

// replaceFiles removes the files of an area that a new file replaces: the
// ones matching the TIC's Replaces pattern (wildcards * and ?, any case),
// and a file with the new one's name in another case.
func (t *Tosser) replaceFiles(dir, pattern, name string, st *Stats) error {
	if strings.ContainsAny(pattern, `/\:`) {
		st.Warnings = append(st.Warnings, fmt.Sprintf("%s: Replaces %q is not a file name pattern; ignored", name, pattern))
		pattern = ""
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		n := e.Name()
		if !e.Type().IsRegular() || strings.EqualFold(n, filesBBS) || n == name {
			continue
		}
		match := strings.EqualFold(n, name)
		if !match && pattern != "" {
			match, _ = filepath.Match(strings.ToLower(pattern), strings.ToLower(n))
		}
		if !match {
			continue
		}
		if err := os.Remove(filepath.Join(dir, n)); err != nil {
			return err
		}
		if err := setDescription(dir, n, nil); err != nil {
			return err
		}
		t.Log.Printf("%s replaces %s in %s", name, n, dir)
	}
	return nil
}

const filesBBS = "files.bbs"

// setDescription replaces the entry of a file in the directory's files.bbs
// with desc; nil desc removes the entry. An entry is a line starting with
// the file name; the lines after it that start with a space, a tab, "+"
// or "|" continue its description.
func setDescription(dir, name string, desc []string) error {
	path := filepath.Join(dir, filesBBS)
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	eol := "\r\n"
	if len(data) > 0 && !bytes.Contains(data, []byte("\r\n")) {
		eol = "\n"
	}
	if len(data) == 0 && desc == nil {
		return nil
	}
	var out []string
	skipping := false
	text := strings.TrimSuffix(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	for _, l := range strings.Split(text, "\n") {
		if l == "" {
			skipping = false
			if len(data) > 0 {
				out = append(out, l)
			}
			continue
		}
		if skipping && strings.ContainsAny(l[:1], " \t+|") {
			continue
		}
		first, _, _ := strings.Cut(strings.TrimLeft(l, " \t"), " ")
		skipping = strings.EqualFold(first, name) && !strings.ContainsAny(l[:1], " \t+|")
		if !skipping {
			out = append(out, l)
		}
	}
	if desc != nil {
		entry := name
		if len(desc) > 0 {
			entry += " " + desc[0]
		}
		out = append(out, entry)
		indent := strings.Repeat(" ", len(name)+1)
		for i := 1; i < len(desc); i++ {
			out = append(out, indent+desc[i])
		}
	}
	var b strings.Builder
	for _, l := range out {
		b.WriteString(l + eol)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// description reads the description of a file from the directory's
// files.bbs (see setDescription); nil if it has none.
func description(dir, name string) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(dir, filesBBS))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	in := false
	for _, l := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		if l == "" {
			in = false
			continue
		}
		if strings.ContainsAny(l[:1], " \t+|") {
			if in {
				out = append(out, strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "+|")))
			}
			continue
		}
		first, rest, _ := strings.Cut(l, " ")
		if in = strings.EqualFold(first, name); in {
			out = []string{strings.TrimSpace(rest)}
		}
	}
	return out, nil
}

// findFile finds a file in dir by name, in any case, preferring the exact
// name. The path it returns has the name as it is on disk (which a file
// system that ignores case would not tell from a stat). It returns "" if
// there is none.
func findFile(dir, name string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	found := ""
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		if e.Name() == name {
			return filepath.Join(dir, name), nil
		}
		if found == "" && strings.EqualFold(e.Name(), name) {
			found = filepath.Join(dir, e.Name())
		}
	}
	return found, nil
}

func crcFile(path string) (uint32, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	h := crc32.NewIEEE()
	if _, err := io.Copy(h, f); err != nil {
		return 0, err
	}
	return h.Sum32(), nil
}

// linkOrCopy puts a copy of src at dst, replacing what is there: a hard
// link where the file system allows, a copy otherwise.
func linkOrCopy(src, dst string) error {
	if err := os.Remove(dst); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if os.Link(src, dst) == nil {
		return nil
	}
	return copyFile(src, dst)
}

// copyFile copies src to dst, replacing it.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// PurgeFiles removes the files of stored file areas older than their
// PurgeDays, with their files.bbs entries.
func (t *Tosser) PurgeFiles(st *Stats) error {
	for i := range t.cfg.FileAreas {
		a := &t.cfg.FileAreas[i]
		if a.Passthrough || a.PurgeDays <= 0 {
			continue
		}
		dir := t.cfg.fileAreaDir(a)
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		before := t.Now().AddDate(0, 0, -a.PurgeDays)
		for _, e := range entries {
			info, err := e.Info()
			if err != nil || !info.Mode().IsRegular() || strings.EqualFold(e.Name(), filesBBS) || !info.ModTime().Before(before) {
				continue
			}
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
			if err := setDescription(dir, e.Name(), nil); err != nil {
				return err
			}
			st.FilesPurged++
			t.Log.Printf("purge: %s removed from %s", e.Name(), a.Tag)
		}
	}
	return nil
}

func key4D(a ftn.Addr) string {
	return fmt.Sprintf("%d:%d/%d.%d", a.Zone, a.Net, a.Node, a.Point)
}

// addrDirName is a directory name for a system: "2.5083.85.1".
func addrDirName(a ftn.Addr) string {
	return fmt.Sprintf("%d.%d.%d.%d", a.Zone, a.Net, a.Node, a.Point)
}
