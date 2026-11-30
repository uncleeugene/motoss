package toss

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/uncleeugene/motoss/tic"
)

// Hatch is a file to send into a file area from this system (htick
// hatch).
type Hatch struct {
	// File is the path of the file. It is copied, not moved.
	File string
	Area string
	// Replaces is a file name pattern (* and ?) for the files the new one
	// replaces, here and at the links.
	Replaces string
	// Desc is the description in UTF-8, a line each. It is converted to
	// Charset where it can be. Empty takes FILE_ID.DIZ from a ZIP file.
	Desc    []string
	Charset string
}

// Hatch puts a file into a file area, as if it had arrived here: stored
// with its description in files.bbs (unless the area is passthrough),
// replacing older files, and sent to all the area's links with a TIC
// whose Origin is this system. Pack moves it into the outbound.
func (t *Tosser) Hatch(h Hatch, st *Stats) error {
	area := t.cfg.fileArea(h.Area)
	if area == nil {
		return fmt.Errorf("hatch: no file area %s", h.Area)
	}
	info, err := os.Stat(h.File)
	if err != nil {
		return fmt.Errorf("hatch: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("hatch: %s is not a file", h.File)
	}
	name := filepath.Base(h.File)
	if strings.ContainsAny(name, " \t") || strings.EqualFold(name, filesBBS) || strings.EqualFold(filepath.Ext(name), ".tic") {
		return fmt.Errorf("hatch: %q cannot be sent as a file echo file; rename it", name)
	}
	if strings.ContainsAny(h.Replaces, `/\:`) {
		return fmt.Errorf("hatch: replaces %q is not a file name pattern", h.Replaces)
	}
	crc, err := crcFile(h.File)
	if err != nil {
		return err
	}

	desc := encodeLines(h.Desc, h.Charset)
	if len(desc) == 0 {
		if desc, err = fileIDDiz(h.File); err != nil {
			t.Log.Printf("hatch: %s: FILE_ID.DIZ not read: %v", name, err)
		}
	}
	our := t.fileAKA(area)
	tk := &tic.Tic{Area: strings.ToUpper(area.Tag), AreaDesc: area.Description, File: name, Replaces: h.Replaces,
		Size: info.Size(), CRC: crc, HasCRC: true, Origin: our.String()}
	if len(desc) > 0 {
		tk.Desc = desc[:1]
	}
	if len(desc) > 1 {
		tk.LDesc = desc
	}

	stored := ""
	if !area.Passthrough {
		dir := t.cfg.fileAreaDir(area)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := t.replaceFiles(dir, h.Replaces, name, st); err != nil {
			return err
		}
		stored = filepath.Join(dir, name)
		// The file may be in the area already (put there by hand). It is
		// copied rather than linked: its time is set to now, for purging,
		// and the original should keep its own.
		if si, err := os.Stat(stored); err != nil || !os.SameFile(info, si) {
			if err := copyFile(h.File, stored); err != nil {
				return err
			}
		}
		if err := os.Chtimes(stored, t.Now(), t.Now()); err != nil {
			return err
		}
		if err := setDescription(dir, name, nonNil(tk.Description())); err != nil {
			return err
		}
	}
	sent := st.FilesForwarded
	if err := t.forwardFile(area, tk, nil, h.File, stored, st); err != nil {
		return err
	}
	if err := t.recordAnnounce(area, name, info.Size(), tk.Description(), "", our.String()); err != nil {
		return err
	}
	st.Hatched++
	t.Log.Printf("hatch: %s (%d bytes) into %s, sent to %d links", name, info.Size(), area.Tag, st.FilesForwarded-sent)
	return nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// encodeLines converts description lines from UTF-8 to a character set;
// lines it cannot convert stay UTF-8.
func encodeLines(lines []string, charset string) []string {
	enc, _ := encoderFor(charset)
	var out []string
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if enc != nil {
			if b, err := enc.NewEncoder().String(l); err == nil {
				l = b
			}
		}
		out = append(out, l)
	}
	return out
}

// fileIDDiz returns the lines of FILE_ID.DIZ in a ZIP file, as they are
// (DIZ files are in the network's character set already); nil if the file
// is not a ZIP or has none.
func fileIDDiz(path string) ([]string, error) {
	zr, err := zip.OpenReader(path)
	if errors.Is(err, zip.ErrFormat) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if !strings.EqualFold(filepath.Base(f.Name), "file_id.diz") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(rc, 64<<10))
		rc.Close()
		if err != nil {
			return nil, err
		}
		data = bytes.TrimRight(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")), "\n\x1a \t")
		var out []string
		for _, l := range strings.Split(string(data), "\n") {
			out = append(out, strings.TrimRight(l, " \t\r"))
		}
		return out, nil
	}
	return nil, nil
}
