package bundle

import (
	"archive/zip"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/uncleeugene/motoss/ftn"
)

// BaseName returns the name base used for bundles from one system to
// another: eight hex digits derived from both addresses, stable over time
// and different for every pair (points included).
func BaseName(from, to ftn.Addr) string {
	return fmt.Sprintf("%08x", crc32.ChecksumIEEE([]byte(from.String()+" "+to.String())))
}

// Choice is the bundle to put new packets in.
type Choice struct {
	Path string
	// Append is true when Path exists and still has room.
	Append bool
}

// Choose picks the bundle for base in dir on t's weekday: the first counter
// (.fr0, .fr1, ...) that is free or holds a bundle smaller than maxSize.
// Empty files are bundles that were sent and truncated; they keep their
// name taken for the day, as ArcMail requires, so they are skipped. Names
// are compared case-insensitively.
func Choose(dir, base string, t time.Time, maxSize int64) (Choice, error) {
	existing := map[string]int64{}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Choice{}, err
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
			existing[strings.ToLower(e.Name())] = info.Size()
		}
	}
	day := days[t.Weekday()]
	for _, c := range Counters {
		name := base + "." + day + string(c)
		size, exists := existing[strings.ToLower(name)]
		switch {
		case !exists:
			return Choice{Path: filepath.Join(dir, name)}, nil
		case size == 0:
			continue
		case size < maxSize:
			// Use the existing file's own spelling.
			for _, e := range entries {
				if strings.EqualFold(e.Name(), name) {
					return Choice{Path: filepath.Join(dir, e.Name()), Append: true}, nil
				}
			}
		}
	}
	return Choice{}, fmt.Errorf("bundle: all %d bundle names for %s on %s are used", len(Counters), base, day)
}

// Add puts packets into the ZIP bundle at path, creating it or adding to
// it. Packets keep their file names; a name already in the bundle gets a
// numbered variant. The bundle is replaced atomically, so a failure leaves
// the old bundle as it was.
func Add(path string, packets []string) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".bundle-*.tmp")
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	zw := zip.NewWriter(tmp)
	names := map[string]bool{}

	// Copy what the bundle already holds without recompressing it.
	if zr, err := zip.OpenReader(path); err == nil {
		for _, f := range zr.File {
			names[strings.ToLower(f.Name)] = true
			w, err := zw.CreateRaw(&f.FileHeader)
			if err == nil {
				var r io.Reader
				if r, err = f.OpenRaw(); err == nil {
					_, err = io.Copy(w, r)
				}
			}
			if err != nil {
				zr.Close()
				return fmt.Errorf("bundle: copying %s from %s: %w", f.Name, filepath.Base(path), err)
			}
		}
		zr.Close()
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("bundle: %s: %w", filepath.Base(path), err)
	}

	for _, p := range packets {
		if err := addFile(zw, p, names); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	ok = true
	return nil
}

func addFile(zw *zip.Writer, path string, names map[string]bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	name := filepath.Base(path)
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	for i := 1; names[strings.ToLower(name)]; i++ {
		name = fmt.Sprintf("%s_%d%s", stem, i, filepath.Ext(path))
	}
	names[strings.ToLower(name)] = true
	hdr := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: info.ModTime()}
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, f)
	return err
}
