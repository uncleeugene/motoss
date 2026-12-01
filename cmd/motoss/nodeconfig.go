package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/urfave/cli/v2"

	"github.com/uncleeugene/motoss/config"
)

func nodeConfigCommand() *cli.Command {
	return &cli.Command{
		Name:  "node-config",
		Usage: "write one configuration for momail, motoss and moread from their own files",
		Description: "Moves what the files share (addresses, sysop, directories, links and their\n" +
			"passwords) into node, paths and links, and leaves each program's other\n" +
			"settings in its section (docs/node-config-spec.md). Where the files\n" +
			"disagree, it says so and keeps each program's own value. Comments are\n" +
			"not carried over.",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "mailer", Usage: "momail's configuration (config.yaml)"},
			&cli.StringFlag{Name: "tosser", Usage: "motoss's configuration (motoss.yaml)"},
			&cli.StringFlag{Name: "reader", Usage: "moread's configuration (moread.yaml)"},
			&cli.StringFlag{Name: "output", Aliases: []string{"o"}, Value: "node.yaml", Usage: "file to write"},
			&cli.BoolFlag{Name: "force", Usage: "overwrite the output file"},
		},
		Action: func(c *cli.Context) error {
			return makeNodeConfig(c.String("mailer"), c.String("tosser"), c.String("reader"), c.String("output"), c.Bool("force"), c.App.Writer)
		},
	}
}

func makeNodeConfig(mailer, tosser, reader, out string, force bool, w io.Writer) error {
	var src config.NodeSources
	read := func(p string) (*config.NodeSource, error) {
		if p == "" {
			return nil, nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		return &config.NodeSource{Data: b, Path: p}, nil
	}
	var err error
	if src.Mailer, err = read(mailer); err != nil {
		return err
	}
	if src.Tosser, err = read(tosser); err != nil {
		return err
	}
	if src.Reader, err = read(reader); err != nil {
		return err
	}
	if src.Mailer == nil && src.Tosser == nil && src.Reader == nil {
		return errors.New("give the files to merge: --mailer, --tosser, --reader")
	}
	if _, err := os.Stat(out); err == nil && !force {
		return fmt.Errorf("%s exists; use --force to overwrite it", out)
	}
	data, notes, err := config.MakeNode(src)
	if err != nil {
		return err
	}
	// motoss's part must load as its own file did.
	if src.Tosser != nil {
		proj, err := config.FromNode(data, out)
		if err == nil {
			_, err = config.Parse(proj)
		}
		if err != nil {
			return fmt.Errorf("the node configuration would not load: %w", err)
		}
	}
	if err := os.WriteFile(out, data, 0o600); err != nil {
		return err
	}
	fmt.Fprintf(w, "wrote %s (readable by you only: it holds every password)\n", out)
	for _, n := range notes {
		fmt.Fprintf(w, "note: %s\n", n)
	}
	fmt.Fprintln(w, "Each program finds it with -c, or in ~/.config/ftn/node.yaml or /etc/ftn/node.yaml.")
	return nil
}
