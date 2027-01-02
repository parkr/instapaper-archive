## v2.1.0 / 2027-01-01

### Breaking Changes

- Replace the GitHub Release tarballs and `checksums.txt` with individual `<cmd>-<os>-<arch>` binaries and `SHA256SUMS` (#126)

### Enhancements

- Add instapaper-archive-migrate-v1 command for offline v1-to-v2 migration (#123)
- Add instapaper-archive-fetch command writing to canonical v2 store (#124)
- Add internal/render (Jekyll and Hugo) and instapaper-archive-render command (#125)
- Package and document all v2 commands in Dockerfile, Makefile, release workflow, and README (#126)

## v2.0.0 / 2026-12-31

### Breaking Changes

- Upgrade Go module path to `github.com/parkr/instapaper-archive/v2` for Go v2+ compliance (#121)
- Upgrade Go to 1.27 and replace deprecated io/ioutil (#107)
- Format bookmark dates in UTC, use 64-bit timestamps, and add GetTime (#113)
- Validate CLI inputs early, write fatal errors to stderr, and warn on -password (#119)

### Enhancements

- Add canonical v2 bookmark store package under internal/store (#120)
- Add release workflow for precompiled binaries (#122)

### Bug Fixes

- Fix CSV export off-by-one, bounds checks, and file close (#108)
- Return errors on transient API failures instead of writing incomplete bookmarks (#109)
- Escape YAML front matter and Liquid raw blocks in Jekyll posts (#110)
- Fix WaitGroup race, clamp maxWorkers, and propagate job errors (#111)
- Respect -workers flag and validate minimum value (#112)
- Return NO_TITLE instead of NO_HASH from GetTitle fallback (#114)
- Close opened files in readPassword and fileContentsMatch (#115)
- Return stat errors from fileExists and write archive files atomically (#118)

### Development Fixes

- Clean up Docker login input, Preflight paths, and README usage (#116)
- Isolate Jekyll tests with t.TempDir, run -race in CI, and test folder listing (#117)

## v1.1.0 / 2023-02-12

- Add containing folder as Jekyll post category
- Add CodeQL workflow for GitHub code scanning (#14)

## v1.0.0 / 2022-05-02

- Initial release.
