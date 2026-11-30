package nodelist

import (
	"archive/zip"
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Candidate is a nodelist or a NODEDIFF found among received files: a
// plain file (NODELIST.331) or a member of a ZIP archive (NODELIST.Z31).
type Candidate struct {
	Path   string // the file
	Member string // the member of the archive; "" for a plain file
	First  string // its first line
	Header Header
	// ModTime is the file's time.
	ModTime time.Time
}

// NewerThan reports whether c is a later list than o: by the day in their
// headers, or by the time of their files when neither header gives one.
func (c Candidate) NewerThan(o Candidate) bool {
	if c.Header.Year == 0 && c.Header.Day == 0 && o.Header.Year == 0 && o.Header.Day == 0 {
		return c.ModTime.After(o.ModTime)
	}
	return c.Header.Newer(o.Header)
}

func (c Candidate) String() string {
	if c.Member != "" {
		return filepath.Base(c.Path) + ":" + c.Member
	}
	return filepath.Base(c.Path)
}

// maxList is the largest nodelist read (the world nodelist is a few MB).
const maxList = 64 << 20

// Read returns the content.
func (c Candidate) Read() ([]byte, error) {
	rc, closeAll, err := c.open()
	if err != nil {
		return nil, err
	}
	defer closeAll()
	data, err := io.ReadAll(io.LimitReader(rc, maxList+1))
	if err == nil && len(data) > maxList {
		err = fmt.Errorf("nodelist: %s is larger than %d MB", c, maxList>>20)
	}
	return data, err
}

func (c Candidate) open() (io.Reader, func(), error) {
	if c.Member == "" {
		f, err := os.Open(c.Path)
		if err != nil {
			return nil, nil, err
		}
		return f, func() { f.Close() }, nil
	}
	zr, err := zip.OpenReader(c.Path)
	if err != nil {
		return nil, nil, err
	}
	for _, f := range zr.File {
		if f.Name == c.Member {
			rc, err := f.Open()
			if err != nil {
				zr.Close()
				return nil, nil, err
			}
			return rc, func() { rc.Close(); zr.Close() }, nil
		}
	}
	zr.Close()
	return nil, nil, fmt.Errorf("nodelist: %s has no %s", c.Path, c.Member)
}

var (
	dayExt     = regexp.MustCompile(`^\.\d{3}$`)                  // NODELIST.331
	archiveExt = regexp.MustCompile(`(?i)^\.[a-z]\d{2}$|^\.zip$`) // NODELIST.Z31, .A31, .zip
)

// Find lists the nodelists named name ("NODELIST") in where: a directory
// (a file echo's) or a path prefix ("/files/nodelist/nodelist" for
// nodelist.331, nodelist.z31...). In a directory, an archive of any name
// counts if it holds name.nnn; with a prefix, the files named like the
// prefix count, and an archive with a single nnn member does too. With
// name empty, every file with a day number extension counts (for
// NODEDIFFs, which are told apart by their first line). Archives other
// than ZIP are reported in warnings.
func Find(where, name string) (found []Candidate, warnings []string, err error) {
	dir, prefix := where, ""
	if info, err := os.Stat(where); err != nil || !info.IsDir() {
		dir, prefix = filepath.Dir(where), filepath.Base(where)
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	memberOK := func(member string) bool {
		base := filepath.Base(member)
		ext := filepath.Ext(base)
		return dayExt.MatchString(ext) && (name == "" || strings.EqualFold(strings.TrimSuffix(base, ext), name))
	}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		fn := e.Name()
		ext := filepath.Ext(fn)
		base := strings.TrimSuffix(fn, ext)
		if prefix != "" && !strings.EqualFold(base, prefix) {
			continue
		}
		path := filepath.Join(dir, fn)
		var mod time.Time
		if info, err := e.Info(); err == nil {
			mod = info.ModTime()
		}
		switch {
		case dayExt.MatchString(ext) && (prefix != "" || memberOK(fn)):
			c := Candidate{Path: path, ModTime: mod}
			if c.First, err = firstLineOf(c); err != nil {
				warnings = append(warnings, fmt.Sprintf("%s: %v", fn, err))
				continue
			}
			c.Header = ParseHeader(c.First)
			found = append(found, c)
		case archiveExt.MatchString(ext):
			zr, err := zip.OpenReader(path)
			if errors.Is(err, zip.ErrFormat) {
				if prefix != "" || strings.EqualFold(base, name) {
					warnings = append(warnings, fmt.Sprintf("%s is not a ZIP archive; unpack it with its archiver", fn))
				}
				continue
			}
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("%s: %v", fn, err))
				continue
			}
			var members []string
			numbered := 0
			for _, f := range zr.File {
				if memberOK(f.Name) {
					members = append(members, f.Name)
				}
				if dayExt.MatchString(filepath.Ext(f.Name)) {
					numbered++
				}
			}
			if len(members) == 0 && prefix != "" && numbered == 1 {
				for _, f := range zr.File {
					if dayExt.MatchString(filepath.Ext(f.Name)) {
						members = append(members, f.Name)
					}
				}
			}
			zr.Close()
			for _, m := range members {
				c := Candidate{Path: path, Member: m, ModTime: mod}
				if c.First, err = firstLineOf(c); err != nil {
					warnings = append(warnings, fmt.Sprintf("%s: %v", c, err))
					continue
				}
				c.Header = ParseHeader(c.First)
				found = append(found, c)
			}
		}
	}
	return found, warnings, nil
}

func firstLineOf(c Candidate) (string, error) {
	rc, closeAll, err := c.open()
	if err != nil {
		return "", err
	}
	defer closeAll()
	line, err := bufio.NewReaderSize(rc, 4096).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimRight(line, "\r\n\x1a"), nil
}
