# instapaper-archive

Archive your Instapaper bookmarks into a git-tracked canonical v2 store
(`bookmarks/<id>.json` + write-once `bookmarks/<id>.html`), then render a
**Jekyll** or **Hugo** site offline without re-fetching from Instapaper's API.

## Installing

Install all commands with Go:

```text
go install github.com/parkr/instapaper-archive/v2/...@latest
```

Or download precompiled binaries (`linux/amd64`, `linux/arm64`, `darwin/arm64`)
from the [GitHub Releases](https://github.com/parkr/instapaper-archive/releases)
page.

## Recommended Workflow (v2 Canonical Store)

0. Create a dedicated directory – do not use a checkout of this repository.

1. Set your Instapaper API credentials (for example in a `.env` file):

```text
export INSTAPAPER_CLIENT_ID=...
export INSTAPAPER_CLIENT_SECRET=...
```

2. Fetch bookmarks, metadata, highlights, and full text into the canonical store
   (optionally merging an Instapaper CSV export):

```text
cat instapaper-password | instapaper-archive-fetch -email=instapaper-email -export-csv-file=instapaper-export.csv -directory=archive
```

3. Render a Jekyll or Hugo site offline from the store (add `-by-year` to group
   posts into `YYYY/` subdirectories):

```text
instapaper-archive-render -from=archive -to=site -format=jekyll
instapaper-archive-render -from=archive -to=site -format=hugo -by-year
```

Re-running `instapaper-archive-fetch` skips `get_text` for bookmarks that already
have `<id>.html`, refreshes mutable metadata and highlights, and never overwrites
newer `schema_version` records. Re-running `instapaper-archive-render` updates
changed files and cleans up stale generated posts/mirrors (without touching
hand-written files).

## Migrating an Existing v1 Archive

To convert an existing v1 Jekyll archive (`_data/` and optional `_mirror/`) into
the canonical v2 store without hitting Instapaper's API:

```text
instapaper-archive-migrate-v1 -from=v1-archive -to=archive -dry-run
instapaper-archive-migrate-v1 -from=v1-archive -to=archive
```

`-from` is opened read-only and never modified.

## Command Reference

### `instapaper-archive-fetch`

```text
Usage of instapaper-archive-fetch:
  -directory string
    	The v2 canonical store directory (default "archive")
  -email string
    	The email address for the login credentials
  -export-csv-file string
    	Optional path to an Instapaper export CSV file
  -password string
    	The password associated with the given email
  -password-file string
    	The file containing the password (defaults to stdin) (default "-")
  -workers int
    	Number of concurrent fetch workers (default number of CPUs)
```

### `instapaper-archive-render`

```text
Usage of instapaper-archive-render:
  -by-year
    	group posts into YYYY/ subdirectories
  -format string
    	output format (hugo|jekyll) (default "jekyll")
  -from string
    	path to v2 canonical store directory (default "archive")
  -to string
    	path to output site directory (default "site")
```

### `instapaper-archive-migrate-v1`

```text
Usage of instapaper-archive-migrate-v1:
  -dry-run
    	compute and print migration summary without creating directories or writing files
  -from string
    	path to existing v1 Jekyll archive directory containing _data/ and optional _mirror/
  -overwrite
    	merge differing existing metadata (preserving newer fetched fields) and replace differing HTML files (still refuses newer schema_version)
  -to string
    	path to target v2 canonical store directory
```

## Legacy Single-Step Command (`instapaper-archive`)

The original single-step command remains available for backwards compatibility
and writes a Jekyll site directly (`archive/_posts`, `archive/_data`,
`archive/_mirror`).

```text
Usage of ./instapaper-archive:
  -directory string
    	The directory in which to write the archive (default "archive")
  -email string
    	The email address for the login credentials
  -export-csv-file string
    	The path to the instapaper export CSV (default "instapaper-export.csv")
  -format string
    	Archive format (default "jekyll")
  -password string
    	The password associated with the given email
  -password-file string
    	The file containing the password (defaults to stdin) (default "-")
  -workers int
    	Number of workers (default number of CPUs)
```

```text
cat instapaper-password | instapaper-archive -email=instapaper-email
```
