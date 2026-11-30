package main

import (
	"errors"
	"io"
	"time"

	"github.com/urfave/cli/v2"

	"github.com/uncleeugene/motoss/toss"
)

func hatchCommand() *cli.Command {
	return &cli.Command{
		Name:      "hatch",
		Usage:     "send a file into a file area, to all the area's links",
		ArgsUsage: "file",
		Description: "The file is copied into the area (unless it is passthrough), described in its\n" +
			"files.bbs, and queued with a TIC for every link of the area:\n" +
			"  motoss hatch -a NODEDIFF -r \"nodediff.z*\" -d \"Nodediff for day 48\" nodediff.z48\n" +
			"The description is read as UTF-8 and converted to --charset (default:\n" +
			"area_defaults.charset). Without --desc, a ZIP file's FILE_ID.DIZ is used.",
		Flags: []cli.Flag{
			configFlag(), waitFlag(),
			&cli.StringFlag{Name: "area", Aliases: []string{"a"}, Required: true, Usage: "file area tag"},
			&cli.StringSliceFlag{Name: "desc", Aliases: []string{"d"}, Usage: "description line (repeat for more lines)"},
			&cli.StringFlag{Name: "replaces", Aliases: []string{"r"}, Usage: "pattern of the files this one replaces, e.g. \"nodediff.z*\""},
			&cli.StringFlag{Name: "charset", Usage: "character set of the description (default: area_defaults.charset)"},
		},
		Action: func(c *cli.Context) error {
			if c.NArg() != 1 {
				return errors.New("give one file to hatch")
			}
			h := toss.Hatch{File: c.Args().First(), Area: c.String("area"), Desc: c.StringSlice("desc"),
				Replaces: c.String("replaces"), Charset: c.String("charset")}
			return hatch(configPath(c), h, c.IsSet("charset"), c.Duration("wait"), c.App.Writer)
		},
	}
}

func hatch(path string, h toss.Hatch, charsetSet bool, wait time.Duration, out io.Writer) error {
	r, err := startRun(path, wait, out)
	if err != nil {
		return err
	}
	defer r.close()
	if !charsetSet {
		h.Charset = r.cfg.AreaDefaults.Charset
	}
	t, err := toss.New(r.tc, r.base)
	if err != nil {
		return err
	}
	defer t.Close()
	t.Log = r.log
	st := &toss.Stats{}
	start := time.Now()
	err = t.Hatch(h, st)
	if err == nil {
		err = t.Pack(st)
	}
	for _, w := range st.Waiting {
		r.log.Printf("%s is busy; its files wait for the next run", w)
	}
	for _, w := range st.Warnings {
		r.log.Printf("warning: %s", w)
	}
	if !st.Empty() && r.cfg.Paths.StatsFile != "" {
		if werr := writeStats(r.cfg.Paths.StatsFile, "hatch", start, st); werr != nil {
			r.log.Printf("warning: statistics not written: %v", werr)
		}
	}
	if err != nil {
		r.log.Print(err)
	}
	return err
}
