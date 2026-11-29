package bundle

import (
	"archive/zip"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Limits protect against damaged or hostile archives ("zip bombs").
type Limits struct {
	// MaxPacket is the largest packet extracted (default 64 MiB).
	MaxPacket int64
	// MaxTotal is the most extracted from one bundle (default 256 MiB).
	MaxTotal int64
}

func (l Limits) withDefaults() Limits {
	if l.MaxPacket <= 0 {
		l.MaxPacket = 64 << 20
	}
	if l.MaxTotal <= 0 {
		l.MaxTotal = 256 << 20
	}
	return l
}

// Result reports what Unpack did.
type Result struct {
	// Packets are the paths of the extracted packets, in archive order.
	Packets []string
	// Skipped lists archive entries that were not extracted, with why.
	Skipped []string
}

// Unpacker extracts the packets of one archive format into a directory.
type Unpacker interface {
	Unpack(archive, destDir string, lim Limits) (*Result, error)
}

// Unpack extracts the packets (*.pkt) of a bundle into destDir. Each gets
// a name that is not in use there yet. On error nothing is left in
// destDir. externals maps archive formats other than ZIP to unpackers;
// it may be nil.
func Unpack(path, destDir string, lim Limits, externals map[string]Unpacker) (*Result, error) {
	format, err := DetectFile(path)
	if err != nil {
		return nil, err
	}
	if format == FormatZIP {
		return zipUnpacker{}.Unpack(path, destDir, lim)
	}
	if u, ok := externals[format]; ok {
		return u.Unpack(path, destDir, lim)
	}
	return nil, &UnsupportedError{Format: format}
}

type zipUnpacker struct{}

func (zipUnpacker) Unpack(path, destDir string, lim Limits) (*Result, error) {
	lim = lim.withDefaults()
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("bundle: %s: %w", filepath.Base(path), err)
	}
	defer zr.Close()

	res := &Result{}
	var tmp []string // extracted, not yet renamed
	cleanup := func() {
		for _, f := range tmp {
			os.Remove(f)
		}
	}
	var total int64
	for _, f := range zr.File {
		name := f.Name
		switch {
		case !f.Mode().IsRegular():
			res.Skipped = append(res.Skipped, name+": not a regular file")
			continue
		case strings.ContainsAny(name, `/\`) || name == ".." || strings.Contains(name, ":"):
			// Packets are always at the top of a bundle; anything with a
			// path could write outside destDir.
			res.Skipped = append(res.Skipped, name+": has a path")
			continue
		case !strings.EqualFold(filepath.Ext(name), ".pkt"):
			res.Skipped = append(res.Skipped, name+": not a packet")
			continue
		}
		dst, err := extract(f, destDir, lim.MaxPacket, lim.MaxTotal-total)
		if err != nil {
			cleanup()
			return nil, fmt.Errorf("bundle: %s: %s: %w", filepath.Base(path), name, err)
		}
		tmp = append(tmp, dst)
		st, _ := os.Stat(dst)
		total += st.Size()
	}
	for _, t := range tmp {
		final, err := uniquePacketName(destDir)
		if err == nil {
			err = os.Rename(t, final)
		}
		if err != nil {
			cleanup()
			for _, p := range res.Packets {
				os.Remove(p)
			}
			return nil, err
		}
		res.Packets = append(res.Packets, final)
	}
	return res, nil
}

var errTooLarge = errors.New("larger than the limit")

func extract(f *zip.File, destDir string, maxFile, remaining int64) (string, error) {
	limit := min(maxFile, remaining)
	if int64(f.UncompressedSize64) > limit {
		return "", errTooLarge
	}
	rc, err := f.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()
	out, err := os.CreateTemp(destDir, ".unpack-*.tmp")
	if err != nil {
		return "", err
	}
	// The size in the archive may lie; never write more than the limit.
	n, err := io.Copy(out, io.LimitReader(rc, limit+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > limit {
		err = errTooLarge
	}
	if err != nil {
		os.Remove(out.Name())
		return "", err
	}
	return out.Name(), nil
}

// uniquePacketName returns a "<8 hex>.pkt" path in dir that does not exist.
func uniquePacketName(dir string) (string, error) {
	for i := 0; i < 100; i++ {
		var b [4]byte
		rand.Read(b[:])
		p := filepath.Join(dir, hex.EncodeToString(b[:])+".pkt")
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			return p, nil
		}
	}
	return "", errors.New("bundle: no free packet name")
}

// External unpacks with an external program, like hpt's "unpack" lines.
// In Args, "$a" is replaced by the archive path and "$p" by a fresh
// directory to extract into. The packets found there afterwards are moved
// to the destination; nothing else is kept.
type External struct {
	Command string
	Args    []string
}

func (e External) Unpack(archive, destDir string, lim Limits) (*Result, error) {
	lim = lim.withDefaults()
	work, err := os.MkdirTemp(destDir, ".unpack-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	args := make([]string, len(e.Args))
	for i, a := range e.Args {
		args[i] = strings.NewReplacer("$a", archive, "$p", work).Replace(a)
	}
	cmd := exec.Command(e.Command, args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("bundle: %s failed: %v: %s", e.Command, err, strings.TrimSpace(string(out)))
	}

	res := &Result{}
	var total int64
	var picked []string
	err = filepath.WalkDir(work, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		switch {
		case err != nil:
			return err
		case !info.Mode().IsRegular():
			res.Skipped = append(res.Skipped, d.Name()+": not a regular file")
		case !strings.EqualFold(filepath.Ext(p), ".pkt"):
			res.Skipped = append(res.Skipped, d.Name()+": not a packet")
		case info.Size() > lim.MaxPacket || total+info.Size() > lim.MaxTotal:
			return fmt.Errorf("%s: %w", d.Name(), errTooLarge)
		default:
			total += info.Size()
			picked = append(picked, p)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("bundle: %s: %w", filepath.Base(archive), err)
	}
	for _, p := range picked {
		final, err := uniquePacketName(destDir)
		if err == nil {
			err = os.Rename(p, final)
		}
		if err != nil {
			for _, q := range res.Packets {
				os.Remove(q)
			}
			return nil, err
		}
		res.Packets = append(res.Packets, final)
	}
	return res, nil
}
