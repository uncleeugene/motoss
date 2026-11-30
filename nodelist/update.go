package nodelist

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Source is a nodelist to keep current: its name ("NODELIST") and where
// its full updates and NODEDIFFs arrive (directories or path prefixes, see
// Find); either may be empty.
type Source struct {
	Name       string
	FullUpdate string
	DiffUpdate string
}

// Current is the newest copy of a nodelist in dir (NAME.nnn), or a zero
// Candidate if there is none.
func Current(dir, name string) (Candidate, error) {
	found, _, err := Find(dir, name)
	if err != nil {
		return Candidate{}, err
	}
	var best Candidate
	for _, c := range found {
		if c.Member == "" && (best.Path == "" || c.NewerThan(best)) {
			best = c
		}
	}
	return best, nil
}

// Update brings the copy of a nodelist in dir up to date: it takes a full
// list newer than the current one from src.FullUpdate, then applies the
// NODEDIFFs from src.DiffUpdate that fit, one after the other. Each new
// list must pass its CRC check; it is written as dir/NAME.nnn (nnn: its
// day number) and older copies are removed. It returns the current copy
// and whether it changed. Problems that leave the list as it was are
// warnings.
func Update(dir string, src Source) (cur Candidate, changed bool, warnings []string, err error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return cur, false, nil, err
	}
	if cur, err = Current(dir, src.Name); err != nil {
		return cur, false, nil, err
	}
	var curData []byte
	if cur.Path != "" {
		if curData, err = cur.Read(); err != nil {
			return cur, false, nil, err
		}
	}

	if src.FullUpdate != "" {
		found, w, err := Find(src.FullUpdate, src.Name)
		if err != nil {
			return cur, false, nil, err
		}
		warnings = append(warnings, w...)
		sort.SliceStable(found, func(i, j int) bool { return found[i].NewerThan(found[j]) })
		for _, c := range found {
			if cur.Path != "" && !c.NewerThan(cur) {
				break
			}
			data, err := c.Read()
			if err == nil {
				err = CheckCRC(data)
			}
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("%s: %v; not used", c, err))
				continue
			}
			if cur, err = write(dir, src.Name, data); err != nil {
				return cur, changed, warnings, err
			}
			curData, changed = data, true
			break
		}
	}

	if src.DiffUpdate != "" && cur.Path != "" {
		diffs, w, err := Find(src.DiffUpdate, "")
		if err != nil {
			return cur, changed, warnings, err
		}
		warnings = append(warnings, w...)
		failed := map[string]bool{}
		for applied := true; applied; {
			applied = false
			for _, d := range diffs {
				if d.First != cur.First || failed[d.String()] {
					continue
				}
				data, err := d.Read()
				if err == nil {
					data, err = ApplyDiff(curData, data)
				}
				if err != nil {
					warnings = append(warnings, fmt.Sprintf("%s: %v; not applied", d, err))
					failed[d.String()] = true
					continue
				}
				if cur, err = write(dir, src.Name, data); err != nil {
					return cur, changed, warnings, err
				}
				curData, changed, applied = data, true, true
				break
			}
		}
	}

	if changed {
		removeOlder(dir, src.Name, cur.Path)
	}
	return cur, changed, warnings, nil
}

// write stores a nodelist as dir/NAME.nnn.
func write(dir, name string, data []byte) (Candidate, error) {
	first := FirstLine(data)
	h := ParseHeader(first)
	path := filepath.Join(dir, fmt.Sprintf("%s.%03d", name, h.Day))
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return Candidate{}, err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return Candidate{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return Candidate{}, err
	}
	return Candidate{Path: path, First: first, Header: h, ModTime: info.ModTime()}, nil
}

var dayFile = regexp.MustCompile(`^\.\d{3}$`)

func removeOlder(dir, name, keep string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		fn := e.Name()
		ext := filepath.Ext(fn)
		p := filepath.Join(dir, fn)
		if dayFile.MatchString(ext) && strings.EqualFold(strings.TrimSuffix(fn, ext), name) && p != keep {
			os.Remove(p)
		}
	}
}
