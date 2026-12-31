package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	fromDir := flag.String("from", "", "path to existing v1 Jekyll archive directory containing _data/ and optional _mirror/")
	toDir := flag.String("to", "", "path to target v2 canonical store directory")
	dryRun := flag.Bool("dry-run", false, "compute and print migration summary without creating directories or writing files")
	overwrite := flag.Bool("overwrite", false, "merge differing existing metadata (preserving newer fetched fields) and replace differing HTML files (still refuses newer schema_version)")
	flag.Parse()

	if *fromDir == "" {
		fmt.Fprintln(os.Stderr, "error: -from flag is required (path to existing v1 archive directory)")
		flag.Usage()
		os.Exit(1)
	}
	if *toDir == "" {
		fmt.Fprintln(os.Stderr, "error: -to flag is required (path to target v2 store directory)")
		flag.Usage()
		os.Exit(1)
	}

	rep, err := migrateV1(options{
		FromDir:   *fromDir,
		ToDir:     *toDir,
		DryRun:    *dryRun,
		Overwrite: *overwrite,
		LogOut:    os.Stderr,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	prefix := ""
	if *dryRun {
		prefix = "[dry-run] "
	}
	fmt.Fprintf(os.Stdout,
		"%smetadata: %d written, %d unchanged; html: %d written, %d unchanged; merged: %d; conflicts: %d; warnings: %d\n",
		prefix,
		rep.MetadataWritten,
		rep.MetadataUnchanged,
		rep.HTMLWritten,
		rep.HTMLUnchanged,
		rep.Merged,
		rep.Conflicts,
		rep.Warnings,
	)

	if rep.Conflicts > 0 && !*overwrite {
		fmt.Fprintf(os.Stderr, "error: %d conflict(s) detected; re-run with -overwrite to merge differing metadata (preserving newer fetched fields) and replace differing HTML files\n", rep.Conflicts)
		os.Exit(1)
	}
}
