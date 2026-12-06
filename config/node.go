package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"gopkg.in/yaml.v3"
)

// The node configuration (docs/node-config-spec.md): one file that momail,
// motoss, moread and avocado read. motoss reads node, paths, the links' tosser
// blocks and the tosser section, and turns them into its own layout, which
// is then loaded as its own file is.

// nodeSections are the top-level keys a node configuration may have.
var nodeSections = map[string]bool{"node": true, "paths": true, "links": true, "mailer": true, "tosser": true, "reader": true, "bbs": true}

// IsNode reports whether data is a node configuration: a top-level "node".
func IsNode(data []byte) bool {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) == 0 {
		return false
	}
	return valueOf(doc.Content[0], "node") != nil
}

// FromNode turns a node configuration, read from path, into motoss's own
// configuration.
func FromNode(data []byte, path string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("not a node configuration")
	}
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		if k := root.Content[i].Value; !nodeSections[k] {
			return nil, fmt.Errorf("line %d: unknown section %q (node, paths, links, mailer, tosser, reader, bbs)", root.Content[i].Line, k)
		}
	}
	node := valueOf(root, "node")
	if node == nil || node.Kind != yaml.MappingNode {
		return nil, errors.New("node: not a mapping")
	}
	paths := valueOf(root, "paths")
	tosser := valueOf(root, "tosser")
	if tosser != nil && tosser.Kind != yaml.MappingNode {
		return nil, errors.New("tosser: not a mapping")
	}
	dir := filepath.Dir(path)

	out := &yaml.Node{Kind: yaml.MappingNode}

	// system, from node; tosser.system may add to it or override.
	sys := &yaml.Node{Kind: yaml.MappingNode}
	for _, k := range []string{"name", "sysop", "location", "addresses"} {
		if v := valueOf(node, k); v != nil {
			setKey(sys, k, v)
		}
	}
	mergeInto(sys, valueOf(tosser, "system"))
	setKey(out, "system", sys)

	// paths: the shared ones (the outbound is the root), then tosser.paths.
	p := &yaml.Node{Kind: yaml.MappingNode}
	if paths != nil {
		for _, k := range []string{"secure_inbound", "insecure_inbound", "message_base", "nodelist_dir"} {
			if v := valueOf(paths, k); v != nil {
				setKey(p, k, scalar(absFrom(dir, v.Value)))
			}
		}
		if v := valueOf(paths, "outbound"); v != nil {
			setKey(p, "outbound", scalar(filepath.Join(absFrom(dir, v.Value), "outbound")))
		}
	}
	mergeInto(p, valueOf(tosser, "paths"))
	setKey(out, "paths", p)

	// links: those with a tosser block.
	links := &yaml.Node{Kind: yaml.SequenceNode}
	if ls := valueOf(root, "links"); ls != nil {
		for _, l := range ls.Content {
			t := valueOf(l, "tosser")
			if t == nil {
				continue
			}
			addr := valueOf(l, "address")
			if addr == nil {
				return nil, fmt.Errorf("line %d: a link without an address", l.Line)
			}
			link := &yaml.Node{Kind: yaml.MappingNode}
			setKey(link, "address", addr)
			if v := valueOf(l, "name"); v != nil {
				setKey(link, "name", v)
			}
			if v := valueOf(l, "password"); v != nil {
				if len(v.Value) > 8 && valueOf(t, "password") == nil {
					return nil, fmt.Errorf("link %s: the password is longer than the 8 characters of a packet password; give the packet password as tosser.password", addr.Value)
				}
				setKey(link, "password", v)
			}
			mergeInto(link, t)
			links.Content = append(links.Content, link)
		}
	}
	setKey(out, "links", links)

	// The rest of the tosser section, as it is.
	if tosser != nil {
		for i := 0; i+1 < len(tosser.Content); i += 2 {
			switch k := tosser.Content[i].Value; k {
			case "system", "paths", "links":
				if k == "links" {
					return nil, fmt.Errorf("line %d: tosser.links: links go in the top-level links, with a tosser block", tosser.Content[i].Line)
				}
			default:
				setKey(out, k, tosser.Content[i+1])
			}
		}
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(out); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// setKey sets a key of a mapping, replacing its value if it is there.
func setKey(m *yaml.Node, key string, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = v
			return
		}
	}
	m.Content = append(m.Content, scalar(key), v)
}

// mergeInto copies the keys of src (a mapping, or nil) into dst, src
// winning.
func mergeInto(dst, src *yaml.Node) {
	if src == nil || src.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(src.Content); i += 2 {
		setKey(dst, src.Content[i].Value, src.Content[i+1])
	}
}

func absFrom(dir, p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(dir, p)
}

// Find says which configuration file to use when none is given with -c:
// MOTOSS_CONFIG, FTN_CONFIG, motoss.yaml in the current directory, then the
// node configuration in the user's and the system's configuration folder.
func Find() (string, error) {
	for _, env := range []string{"MOTOSS_CONFIG", "FTN_CONFIG"} {
		if p := os.Getenv(env); p != "" {
			return p, nil
		}
	}
	candidates := []string{"motoss.yaml"}
	candidates = append(candidates, NodePlaces()...)
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("no configuration: give one with -c, or create motoss.yaml here or %s", NodePlaces()[0])
}

// NodePlaces are where the node configuration is looked for: the user's
// configuration folder, then the system's.
func NodePlaces() []string {
	var out []string
	if runtime.GOOS == "windows" {
		if d := os.Getenv("APPDATA"); d != "" {
			out = append(out, filepath.Join(d, "ftn", "node.yaml"))
		}
		return out
	}
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		out = append(out, filepath.Join(d, "ftn", "node.yaml"))
	} else if home, err := os.UserHomeDir(); err == nil {
		out = append(out, filepath.Join(home, ".config", "ftn", "node.yaml"))
	}
	return append(out, "/etc/ftn/node.yaml")
}
