package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"github.com/ochronus/instapaper-go-client/instapaper"
)

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "fatal: "+format+"\n", args...)
	os.Exit(1)
}

func validateAuthEnvAndEmail(clientID, clientSecret, emailAddress string) error {
	if strings.TrimSpace(clientID) == "" {
		return fmt.Errorf("missing required environment variable INSTAPAPER_CLIENT_ID")
	}
	if strings.TrimSpace(clientSecret) == "" {
		return fmt.Errorf("missing required environment variable INSTAPAPER_CLIENT_SECRET")
	}
	if strings.TrimSpace(emailAddress) == "" {
		return fmt.Errorf("missing required -email flag")
	}
	return nil
}

func validateClientConfig(clientID, clientSecret, emailAddress, password string) error {
	if err := validateAuthEnvAndEmail(clientID, clientSecret, emailAddress); err != nil {
		return err
	}
	if strings.TrimSpace(password) == "" {
		return fmt.Errorf("missing required password (supply from stdin, via -password-file, or via -password)")
	}
	return nil
}

func readPassword(passwordFile string) (string, error) {
	var r io.Reader = os.Stdin
	if passwordFile != "-" {
		f, err := os.Open(passwordFile)
		if err != nil {
			return "", fmt.Errorf("unable to read password file %q: %w", passwordFile, err)
		}
		defer f.Close()
		r = f
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func newInstapaperClient(emailAddress, password string) (*instapaper.Client, error) {
	clientID := os.Getenv("INSTAPAPER_CLIENT_ID")
	clientSecret := os.Getenv("INSTAPAPER_CLIENT_SECRET")
	if err := validateClientConfig(clientID, clientSecret, emailAddress, password); err != nil {
		return nil, err
	}
	apiClient, err := instapaper.NewClient(clientID, clientSecret, emailAddress, password)
	if err != nil {
		return nil, fmt.Errorf("error initializing the client: %w", err)
	}
	if _, authErr := callWithPanicRecovery(func() (struct{}, error) {
		return struct{}{}, apiClient.Authenticate()
	}); authErr != nil {
		return nil, fmt.Errorf("error authenticating: %w", authErr)
	}
	return &apiClient, nil
}

func main() {
	var emailAddress string
	flag.StringVar(&emailAddress, "email", "", "The email address for the login credentials")
	var passwordFile string
	flag.StringVar(&passwordFile, "password-file", "-", "The file containing the password (defaults to stdin)")
	var password string
	flag.StringVar(&password, "password", "", "The password associated with the given email")
	var directory string
	flag.StringVar(&directory, "directory", "archive", "The v2 canonical store directory")
	var exportCSVFile string
	flag.StringVar(&exportCSVFile, "export-csv-file", "", "Optional path to an Instapaper export CSV file")
	var numWorkers int
	flag.IntVar(&numWorkers, "workers", runtime.NumCPU(), "Number of concurrent fetch workers")
	flag.Parse()

	if err := validateAuthEnvAndEmail(os.Getenv("INSTAPAPER_CLIENT_ID"), os.Getenv("INSTAPAPER_CLIENT_SECRET"), emailAddress); err != nil {
		fatal("%v", err)
	}
	if numWorkers < 1 {
		fatal("-workers must be at least 1, got %d", numWorkers)
	}

	if password != "" {
		fmt.Fprintln(os.Stderr, "warning: -password may be visible in process listings; prefer -password-file or stdin")
	} else {
		var err error
		password, err = readPassword(passwordFile)
		if err != nil {
			fatal("error reading password: %v", err)
		}
	}
	if strings.TrimSpace(password) == "" {
		fatal("must supply password from stdin, via -password-file flag, or via -password flag")
	}

	apiClient, err := newInstapaperClient(emailAddress, password)
	if err != nil {
		fatal("error creating instapaper client: %v", err)
	}

	report, err := fetchArchive(*apiClient, fetchOptions{
		Directory:     directory,
		ExportCSVFile: exportCSVFile,
		Workers:       numWorkers,
		LogOut:        os.Stderr,
	})
	fmt.Fprintf(
		os.Stderr,
		"bookmarks=%d metadata_written=%d metadata_unchanged=%d html_written=%d html_skipped=%d\n",
		report.Bookmarks,
		report.MetadataWritten,
		report.MetadataUnchanged,
		report.HTMLWritten,
		report.HTMLSkipped,
	)
	if err != nil {
		fatal("error fetching archive: %v", err)
	}
}
