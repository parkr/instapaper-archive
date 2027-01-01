package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/parkr/instapaper-archive/v2/internal/render"
	"github.com/parkr/instapaper-archive/v2/internal/store"
)

func run(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("instapaper-archive-render", flag.ContinueOnError)
	fs.SetOutput(stderr)

	fromDir := fs.String("from", "archive", "path to v2 canonical store directory")
	toDir := fs.String("to", "site", "path to output site directory")
	format := fs.String("format", "jekyll", fmt.Sprintf("output format (%s)", strings.Join(render.Formats(), "|")))
	byYear := fs.Bool("by-year", false, "group posts into YYYY/ subdirectories")

	if err := fs.Parse(args); err != nil {
		return err
	}

	r, err := render.New(*format, render.Options{
		OutputDir: *toDir,
		ByYear:    *byYear,
	})
	if err != nil {
		return err
	}

	st := store.New(*fromDir)
	count, err := render.RenderStore(st, r)
	if err != nil {
		return err
	}

	normalizedFormat := strings.ToLower(strings.TrimSpace(*format))
	_, err = fmt.Fprintf(stdout, "Rendered %d bookmarks as %s to %s\n", count, normalizedFormat, *toDir)
	return err
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
