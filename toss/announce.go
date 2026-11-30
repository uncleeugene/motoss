package toss

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// FileAnnounce configures announcements of new files (htick's Ann*
// settings): the files received and hatched are recorded in Spool, and
// Announce posts them to Area.
type FileAnnounce struct {
	// Area is the echo or local area announcements are posted to.
	Area string
	// Include and Exclude are file area tag patterns (* and ?): a file is
	// announced if its area matches Include (empty: all) and not Exclude.
	Include, Exclude []string
	// Subject (default "New files"), From (default: the sysop), To
	// (default All) and Origin (default: the system name) of the posts.
	Subject, From, To, Origin string
	// ShowFrom adds the link each file came from, ShowOrigin the system
	// that hatched it.
	ShowFrom, ShowOrigin bool
	// Spool is the file where new files wait to be announced.
	Spool string
}

// announced is a file waiting to be announced: a line of JSON in the
// spool.
type announced struct {
	Time   time.Time `json:"time"`
	Area   string    `json:"area"`
	File   string    `json:"file"`
	Size   int64     `json:"size"`
	Desc   []string  `json:"desc,omitempty"` // UTF-8
	From   string    `json:"from,omitempty"` // the link; empty when hatched here
	Origin string    `json:"origin,omitempty"`
}

func (fa *FileAnnounce) covers(tag string) bool {
	match := func(patterns []string) bool {
		for _, p := range patterns {
			if globMatch(strings.ToUpper(p), strings.ToUpper(tag)) {
				return true
			}
		}
		return false
	}
	return (len(fa.Include) == 0 || match(fa.Include)) && !match(fa.Exclude)
}

// recordAnnounce adds a new file to the announcement spool, if
// announcements are on and cover its area. Descriptions are converted to
// UTF-8 from the character set of the announcement area.
func (t *Tosser) recordAnnounce(area *FileArea, name string, size int64, desc []string, from, origin string) error {
	fa := t.cfg.FileAnnounce
	if fa == nil || !fa.covers(area.Tag) {
		return nil
	}
	charset := "CP866"
	if a := t.cfg.area(fa.Area); a != nil && a.Charset != "" {
		charset = a.Charset
	}
	enc, _ := encoderFor(charset)
	var d []string
	for _, l := range desc {
		if !utf8.ValidString(l) && enc != nil {
			if s, err := enc.NewDecoder().String(l); err == nil {
				l = s
			}
		}
		d = append(d, strings.ToValidUTF8(l, "?"))
	}
	line, err := json.Marshal(announced{Time: t.Now(), Area: area.Tag, File: name, Size: size, Desc: d, From: from, Origin: origin})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(fa.Spool), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(fa.Spool, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// maxAnnounce is the largest announcement text posted in one message;
// longer ones are split.
const maxAnnounce = 12 << 10

// Announce posts the files waiting in the spool to the announcement area,
// grouped by file area, and empties the spool. The next export sends the
// posts.
func (t *Tosser) Announce(st *Stats) error {
	fa := t.cfg.FileAnnounce
	if fa == nil {
		return nil
	}
	data, err := os.ReadFile(fa.Spool)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var files []announced
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		var a announced
		if err := json.Unmarshal(sc.Bytes(), &a); err != nil {
			st.Warnings = append(st.Warnings, fmt.Sprintf("announce: a line of %s is damaged; skipped", fa.Spool))
			continue
		}
		files = append(files, a)
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if len(files) > 0 {
		parts := t.announcement(files)
		for i, text := range parts {
			subject := fa.Subject
			if len(parts) > 1 {
				subject = fmt.Sprintf("%s (%d/%d)", fa.Subject, i+1, len(parts))
			}
			if _, err := t.Post(Post{Area: fa.Area, From: fa.From, To: fa.To, Subject: subject, Origin: fa.Origin, Text: text}); err != nil {
				return fmt.Errorf("announce: %w", err)
			}
		}
		st.Announced += len(files)
		t.Log.Printf("announce: %d files in %s", len(files), fa.Area)
	}
	return os.Remove(fa.Spool)
}

// announcement writes the text of the posts: the files by area, a part
// per maxAnnounce bytes, breaking only between files.
func (t *Tosser) announcement(files []announced) []string {
	fa := t.cfg.FileAnnounce
	sort.SliceStable(files, func(i, j int) bool { return strings.ToUpper(files[i].Area) < strings.ToUpper(files[j].Area) })
	header := fmt.Sprintf("New files at %s\n", t.cfg.main())
	if t.cfg.SystemName != "" {
		header = fmt.Sprintf("New files at %s, %s\n", t.cfg.SystemName, t.cfg.main())
	}
	heading := func(tag string) string {
		title := strings.ToUpper(tag)
		if a := t.cfg.fileArea(tag); a != nil && a.Description != "" {
			title += ": " + a.Description
		}
		return "\n " + title + "\n " + strings.Repeat("-", 71) + "\n"
	}
	entry := func(f announced) string {
		desc := append([]string(nil), f.Desc...)
		if len(desc) == 0 {
			desc = []string{""}
		}
		if fa.ShowFrom {
			if f.From != "" {
				desc = append(desc, "From "+f.From)
			} else {
				desc = append(desc, "Hatched here")
			}
		}
		if fa.ShowOrigin && f.Origin != "" {
			desc = append(desc, "Origin "+f.Origin)
		}
		var e strings.Builder
		name := f.File
		if len(name) > 16 { // a long name gets a line of its own
			e.WriteString(" " + name + "\n")
			name = ""
		}
		fmt.Fprintf(&e, " %-16s %10d  %s\n", name, f.Size, desc[0])
		for _, d := range desc[1:] {
			fmt.Fprintf(&e, " %-16s %10s  %s\n", "", "", d)
		}
		return e.String()
	}

	var parts []string
	var b strings.Builder
	area := ""
	var total int64
	for _, f := range files {
		head := ""
		if !strings.EqualFold(f.Area, area) {
			head = heading(f.Area)
		}
		ent := entry(f)
		if b.Len() > 0 && b.Len()+len(head)+len(ent) > maxAnnounce {
			parts = append(parts, header+b.String())
			b.Reset()
			head = heading(f.Area) // the next part starts with the area again
		}
		b.WriteString(head + ent)
		area = f.Area
		total += f.Size
	}
	noun := "files"
	if len(files) == 1 {
		noun = "file"
	}
	fmt.Fprintf(&b, "\n %d %s, %d bytes.\n", len(files), noun, total)
	return append(parts, header+b.String())
}
