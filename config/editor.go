package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/uncleeugene/motoss/ftn"
	"github.com/uncleeugene/motoss/toss"
)

// Edit is a change the tosser makes to the configuration: a link
// subscribed to or unsubscribed from an area (areafix), or a new area
// (created from incoming echomail) or file area (from an incoming TIC).
type Edit struct {
	Tag         string
	Link        string // address; for Subscribe and Unsubscribe
	Subscribe   bool
	Unsubscribe bool
	// File tells that Tag is a file area.
	File        bool
	NewArea     *AreaConfig
	NewFileArea *FileAreaConfig
}

// Apply makes edits to the configuration file at path, keeping its
// comments and everything it does not change. The result must still be a
// valid configuration, or nothing is written. The file is replaced in one
// step and keeps its permissions.
func Apply(path string, edits []Edit) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("config: %s: %w", path, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return fmt.Errorf("config: %s: not a configuration", path)
	}
	root := doc.Content[0]
	// In a node configuration, motoss's part is the tosser section.
	node := valueOf(root, "node") != nil
	if node {
		t := valueOf(root, "tosser")
		if t == nil {
			t = &yaml.Node{Kind: yaml.MappingNode}
			root.Content = append(root.Content, scalar("tosser"), t)
		}
		root = t
	}
	// A section is added to the file only when an edit needs it.
	section := func(key string) *yaml.Node {
		n := valueOf(root, key)
		if n == nil {
			n = &yaml.Node{Kind: yaml.SequenceNode}
			root.Content = append(root.Content, scalar(key), n)
		}
		return n
	}
	for _, e := range edits {
		if e.NewFileArea != nil {
			fileAreas := section("file_areas")
			if findArea(fileAreas, e.NewFileArea.Tag) != nil {
				continue
			}
			var n yaml.Node
			if err := n.Encode(e.NewFileArea); err != nil {
				return err
			}
			fileAreas.Content = append(fileAreas.Content, &n)
			continue
		}
		areas := section("areas")
		if e.File {
			areas = section("file_areas")
		}
		if e.NewArea != nil {
			if findArea(areas, e.NewArea.Tag) != nil {
				continue
			}
			var n yaml.Node
			if err := n.Encode(e.NewArea); err != nil {
				return err
			}
			areas.Content = append(areas.Content, &n)
			continue
		}
		area := findArea(areas, e.Tag)
		if area == nil {
			kind := "area"
			if e.File {
				kind = "file area"
			}
			return fmt.Errorf("config: %s %s is not in %s", kind, e.Tag, path)
		}
		links := valueOf(area, "links")
		if links == nil {
			links = &yaml.Node{Kind: yaml.SequenceNode}
			area.Content = append(area.Content, scalar("links"), links)
		}
		idx := -1
		for i, l := range links.Content {
			if sameAddress(l.Value, e.Link) {
				idx = i
			}
		}
		switch {
		case e.Subscribe && idx < 0:
			links.Content = append(links.Content, scalar(e.Link))
		case e.Unsubscribe && idx >= 0:
			links.Content = append(links.Content[:idx], links.Content[idx+1:]...)
		}
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return err
	}
	enc.Close()
	check := buf.Bytes()
	if node {
		if check, err = FromNode(check, path); err != nil {
			return fmt.Errorf("config: %s: %w", path, err)
		}
	}
	if _, err := Parse(check); err != nil {
		return fmt.Errorf("config: the change would make %s invalid: %w", path, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".motoss-*.yaml")
	if err != nil {
		return err
	}
	_, err = tmp.Write(buf.Bytes())
	if err == nil {
		err = tmp.Chmod(info.Mode().Perm())
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

func scalar(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Value: v} }

func valueOf(m *yaml.Node, key string) *yaml.Node {
	if m == nil {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func findArea(areas *yaml.Node, tag string) *yaml.Node {
	for _, a := range areas.Content {
		if a.Kind == yaml.MappingNode {
			if t := valueOf(a, "tag"); t != nil && strings.EqualFold(t.Value, tag) {
				return a
			}
		}
	}
	return nil
}

func sameAddress(a, b string) bool {
	x, err1 := ftn.ParseAddr(a)
	y, err2 := ftn.ParseAddr(b)
	if err1 != nil || err2 != nil {
		return strings.EqualFold(a, b)
	}
	return x.Is4D(y)
}

// EditsFor turns the tosser's changes into edits of this configuration. A
// new area gets only the settings that differ from area_defaults.
func (c *Config) EditsFor(changes []toss.Change) []Edit {
	var out []Edit
	for _, ch := range changes {
		e := Edit{Tag: ch.Tag, Link: ch.Link.String(), Subscribe: ch.Subscribe, Unsubscribe: ch.Unsubscribe, File: ch.File}
		if a := ch.NewArea; a != nil {
			ac := AreaConfig{Tag: a.Tag, Description: a.Description}
			for _, l := range a.Links {
				ac.Links = append(ac.Links, l.String())
			}
			d := c.AreaDefaults
			if !strings.EqualFold(a.Group, d.Group) {
				ac.Group = a.Group
			}
			if !strings.EqualFold(a.Charset, d.Charset) {
				ac.Charset = a.Charset
			}
			if !strings.EqualFold(string(a.DupeCheck), d.DupeCheck) {
				ac.DupeCheck = string(a.DupeCheck)
			}
			if a.DupeHistory != d.DupeHistory {
				ac.DupeHistory = a.DupeHistory
			}
			e = Edit{Tag: a.Tag, NewArea: &ac}
		}
		if a := ch.NewFileArea; a != nil {
			fc := FileAreaConfig{Tag: a.Tag, Description: a.Description, Path: a.Path, Passthrough: a.Passthrough,
				FileAreaSettings: FileAreaSettings{Group: a.Group, PurgeDays: a.PurgeDays}}
			if a.AKA.Zone != 0 {
				fc.AKA = a.AKA.String()
			}
			for _, l := range a.Links {
				fc.Links = append(fc.Links, l.String())
			}
			e = Edit{Tag: a.Tag, NewFileArea: &fc}
		}
		out = append(out, e)
	}
	return out
}
