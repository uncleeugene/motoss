package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/urfave/cli/v2"

	"github.com/uncleeugene/motoss/config"
	"github.com/uncleeugene/motoss/ftn"
	"github.com/uncleeugene/motoss/nodelist"
)

func nodeCommand() *cli.Command {
	return &cli.Command{
		Name:      "node",
		Usage:     "look up an address or a sysop name in the nodelist index",
		ArgsUsage: "address | part of a sysop's name",
		Description: "Reads the index the nodelist step builds:\n" +
			"  motoss node 2:5020/1042\n" +
			"  motoss node erokhin",
		Flags: []cli.Flag{configFlag(),
			&cli.IntFlag{Name: "limit", Value: 50, Usage: "most entries shown for a name"}},
		Action: func(c *cli.Context) error {
			if c.NArg() == 0 {
				return errors.New("give an address or a name")
			}
			return lookupNode(configPath(c), strings.Join(c.Args().Slice(), " "), c.Int("limit"), c.App.Writer)
		},
	}
}

func lookupNode(path, query string, limit int, out io.Writer) error {
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	tc, _ := cfg.Toss()
	if tc.NodelistDir == "" {
		return errors.New("no nodelist configured (paths.nodelist_dir)")
	}
	if _, err := os.Stat(tc.IndexPath()); err != nil {
		return fmt.Errorf("no nodelist index yet: run \"motoss nodelist\" (%w)", err)
	}
	x, err := nodelist.OpenIndex(tc.IndexPath())
	if err != nil {
		return err
	}
	defer x.Close()
	var found []nodelist.Entry
	if a, err := ftn.ParseAddr(query); err == nil {
		e, err := x.Lookup(a)
		if err != nil {
			return err
		}
		if e != nil {
			found = append(found, *e)
		}
	} else {
		if found, err = x.FindSysop(query, limit); err != nil {
			return err
		}
	}
	if len(found) == 0 {
		return fmt.Errorf("%s: not in the nodelist", query)
	}
	for i, e := range found {
		if i > 0 {
			fmt.Fprintln(out)
		}
		printEntry(out, e)
	}
	return nil
}

func printEntry(out io.Writer, e nodelist.Entry) {
	kind := e.Kind
	if e.Status != "" {
		kind += ", " + e.Status
	}
	fmt.Fprintf(out, "%s  %s, %s\n", e.Addr, e.Name, e.Location)
	fmt.Fprintf(out, "  sysop:  %s\n", e.Sysop)
	fmt.Fprintf(out, "  kind:   %s", kind)
	if e.Hub.Zone != 0 {
		fmt.Fprintf(out, " (mail via %s)", e.Hub)
	}
	if e.Region != 0 {
		fmt.Fprintf(out, ", region %d", e.Region)
	}
	fmt.Fprintln(out)
	fmt.Fprintf(out, "  phone:  %s, speed %d\n", e.Phone, e.Speed)
	if e.Flags != "" {
		fmt.Fprintf(out, "  flags:  %s\n", e.Flags)
	}
	fmt.Fprintf(out, "  list:   %s\n", e.List)
}
