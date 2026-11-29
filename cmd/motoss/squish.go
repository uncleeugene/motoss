package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/urfave/cli/v2"

	"github.com/uncleeugene/motoss/hptimport"
	"github.com/uncleeugene/motoss/msgbase"
	"github.com/uncleeugene/motoss/squishimport"
	"github.com/uncleeugene/motoss/toss"
)

func importSquishCommand() *cli.Command {
	return &cli.Command{
		Name:      "import-squish",
		Usage:     "move the mail of hpt's Squish areas into the motoss message base",
		ArgsUsage: "[path to husky.cfg, default $FIDOCONFIG]",
		Description: "Reads the area list of the hpt configuration and imports each Squish area that\n" +
			"motoss is configured for. --area TAG=PATH imports single bases instead.\n" +
			"Areas that already have messages are skipped, so the import can be run again.\n" +
			"Local messages hpt had not sent are sent by the next scan, unless --no-send.",
		Flags: []cli.Flag{
			configFlag(), waitFlag(),
			&cli.StringSliceFlag{Name: "area", Usage: "import one base: TAG=PATH (the path without .sqd); repeatable"},
			&cli.StringFlag{Name: "reader", Usage: "whose read state the Squish last-read pointers become (default: system.sysop)"},
			&cli.BoolFlag{Name: "no-send", Usage: "treat every local message as sent"},
			&cli.BoolFlag{Name: "force", Usage: "import into areas that already have messages"},
		},
		Action: func(c *cli.Context) error {
			var bases []hptimport.Base
			for _, a := range c.StringSlice("area") {
				tag, path, ok := strings.Cut(a, "=")
				if !ok || tag == "" || path == "" {
					return fmt.Errorf("--area %q: give TAG=PATH", a)
				}
				bases = append(bases, hptimport.Base{Tag: tag, Path: path, Format: "squish"})
			}
			if len(bases) == 0 {
				src := c.Args().First()
				if src == "" {
					src = os.Getenv("FIDOCONFIG")
				}
				if src == "" {
					return errors.New("give the path to husky.cfg, set FIDOCONFIG, or name bases with --area")
				}
				res, err := hptimport.Import(src, hptimport.Options{})
				if err != nil {
					return err
				}
				bases = res.Bases
			}
			return importSquish(configPath(c), bases, squishimport.Options{
				Reader: c.String("reader"), NoSend: c.Bool("no-send"), Force: c.Bool("force"),
			}, c.IsSet("reader"), c.Duration("wait"), c.App.Writer)
		},
	}
}

func importSquish(path string, bases []hptimport.Base, opt squishimport.Options, readerSet bool, wait time.Duration, out io.Writer) error {
	r, err := startRun(path, wait, out)
	if err != nil {
		return err
	}
	defer r.close()
	if !readerSet {
		opt.Reader = r.cfg.System.Sysop
	}
	opt.DefaultZone = r.tc.Addresses[0].Zone
	// Creates the configured areas in the base.
	if _, err := toss.New(r.tc, r.base); err != nil {
		return err
	}

	var total, pending, failed int
	for _, b := range bases {
		if b.Format != "squish" {
			r.log.Printf("%s: skipped: its base is %s; only Squish is imported", b.Tag, b.Format)
			continue
		}
		area, err := r.base.Area(b.Tag)
		if errors.Is(err, msgbase.ErrNotFound) {
			r.log.Printf("%s: skipped: not an area of %s", b.Tag, path)
			continue
		} else if err != nil {
			return err
		}
		res, err := squishimport.Import(r.base, area, b.Path, opt)
		if errors.Is(err, os.ErrNotExist) {
			r.log.Printf("%s: skipped: no Squish base at %s", area.Tag, b.Path)
			continue
		}
		if err != nil {
			r.log.Printf("%s: failed, nothing imported: %v", area.Tag, err)
			failed++
			continue
		}
		if res.Skipped != "" {
			r.log.Printf("%s: skipped: %s (--force imports anyway)", area.Tag, res.Skipped)
			continue
		}
		line := fmt.Sprintf("%s: imported %d messages", area.Tag, res.Imported)
		if opt.Reader != "" {
			line += fmt.Sprintf(", %d read by %s", res.Read, opt.Reader)
		}
		if res.Pending > 0 {
			line += fmt.Sprintf(", %d not sent yet (the next scan sends them)", res.Pending)
		}
		r.log.Print(line)
		for _, p := range res.Problems {
			r.log.Printf("  %s: %s", area.Tag, p)
		}
		for _, m := range res.Recovered {
			r.log.Printf("  %s: recovered, check it: %s", area.Tag, m)
		}
		total += res.Imported
		pending += res.Pending
	}
	r.log.Printf("import-squish: %d messages imported, %d waiting to be sent", total, pending)
	if failed > 0 {
		return fmt.Errorf("%d areas failed to import", failed)
	}
	return nil
}
