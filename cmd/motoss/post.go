package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/urfave/cli/v2"

	"github.com/uncleeugene/motoss/ftn"
	"github.com/uncleeugene/motoss/toss"
)

func postCommand() *cli.Command {
	return &cli.Command{
		Name:      "post",
		Usage:     "post a text file (or standard input) as a message to an area",
		ArgsUsage: "[file, or - for standard input (the default)]",
		Description: "The message is stored as written on this system; the next scan sends it:\n" +
			"  motoss-stats.py 1 | motoss post -a 85.talks -s \"Tosser statistics\" && motoss scan\n" +
			"The text is read as UTF-8 and converted to the area's character set.\n" +
			"To post netmail, give the netmail area, --to and --to-addr.",
		Flags: []cli.Flag{
			configFlag(), waitFlag(),
			&cli.StringFlag{Name: "area", Aliases: []string{"a"}, Required: true, Usage: "area tag"},
			&cli.StringFlag{Name: "subject", Aliases: []string{"s"}, Usage: "subject"},
			&cli.StringFlag{Name: "from", Aliases: []string{"f"}, Usage: "author (default: system.sysop)"},
			&cli.StringFlag{Name: "to", Aliases: []string{"t"}, Usage: "recipient (default: All)"},
			&cli.StringFlag{Name: "to-addr", Usage: "recipient's address, for netmail"},
			&cli.StringFlag{Name: "origin", Usage: "origin line text (default: system.name)"},
		},
		Action: func(c *cli.Context) error {
			var in io.Reader = os.Stdin
			if f := c.Args().First(); f != "" && f != "-" {
				fh, err := os.Open(f)
				if err != nil {
					return err
				}
				defer fh.Close()
				in = fh
			}
			text, err := io.ReadAll(in)
			if err != nil {
				return err
			}
			p := toss.Post{
				Area: c.String("area"), Subject: c.String("subject"), From: c.String("from"),
				To: c.String("to"), Origin: c.String("origin"), Text: string(text),
			}
			if a := c.String("to-addr"); a != "" {
				if p.ToAddr, err = ftn.ParseAddr(a); err != nil {
					return fmt.Errorf("--to-addr: %w", err)
				}
			}
			return post(configPath(c), p, c.Duration("wait"), c.App.Writer)
		},
	}
}

func post(path string, p toss.Post, wait time.Duration, out io.Writer) error {
	if strings.TrimSpace(p.Text) == "" {
		return errors.New("nothing to post: the text is empty")
	}
	if !utf8.ValidString(p.Text) {
		return errors.New("the text is not UTF-8")
	}
	r, err := startRun(path, wait, out)
	if err != nil {
		return err
	}
	defer r.close()
	t, err := toss.New(r.tc, r.base)
	if err != nil {
		return err
	}
	defer t.Close()
	t.Log = r.log
	_, err = t.Post(p)
	return err
}
