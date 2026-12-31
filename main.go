package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"runtime"
	"strings"

	"github.com/ochronus/instapaper-go-client/instapaper"
)

func fatal(format string, args ...interface{}) {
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

// readPassword reads the password from stdin.
func readPassword(passwordFile string) (string, error) {
	var f io.Reader = os.Stdin
	if passwordFile != "-" {
		file, err := os.Open(passwordFile)
		if err != nil {
			return "", fmt.Errorf("unable to read password file %q: %v", passwordFile, err)
		}
		defer file.Close()
		f = file
	}
	data, err := io.ReadAll(f)
	return strings.TrimSpace(string(data)), err
}

func newInstapaperClient(emailAddress, password string) (*instapaper.Client, error) {
	clientID := os.Getenv("INSTAPAPER_CLIENT_ID")
	clientSecret := os.Getenv("INSTAPAPER_CLIENT_SECRET")
	if err := validateClientConfig(clientID, clientSecret, emailAddress, password); err != nil {
		return nil, err
	}
	apiClient, err := instapaper.NewClient(
		clientID,
		clientSecret,
		emailAddress,
		password,
	)
	if err != nil {
		return nil, fmt.Errorf("error initializing the client: %v", err)
	}
	authErr := apiClient.Authenticate()
	if authErr != nil {
		return nil, fmt.Errorf("error authenticating: %v", authErr)
	}
	return &apiClient, nil
}

func createInstapaperArchive(client instapaper.Client, directory string, exportCSVFileName string, outputWriter OutputWriter, queue *JobQueue) error {
	// 0. Create directories
	if err := outputWriter.Preflight(); err != nil {
		return err
	}

	bookmarkService := instapaper.BookmarkService{Client: client}
	highlightService := instapaper.HighlightService{Client: client}
	folderService := instapaper.FolderService{Client: client}

	// 1. Read in instapaper-export.csv, which has URLs but no IDs
	// Download from https://www.instapaper.com/user -> Download .CSV file
	allBookmarks, err := readBookmarksFromCSVExport(exportCSVFileName)
	if err != nil {
		return err
	}

	// 2. List folders and get all the bookmarks we can from them.
	// I can't get pagination to work with the 'have' parameter.
	folders, err := folderService.List()
	if err != nil {
		return err
	}
	folders = append(folders,
		instapaper.Folder{ID: instapaper.FolderIDUnread, Title: "Unread", Slug: "unread"},
		instapaper.Folder{ID: instapaper.FolderIDStarred, Title: "Starred", Slug: "starred"},
		instapaper.Folder{ID: instapaper.FolderIDArchive, Title: "Archive", Slug: "archive"},
	)
	err = listBookmarksFromFolders(bookmarkService, folders, allBookmarks)
	if err != nil {
		return err
	}

	// 2. Enqueue bookmarks to be archived.
	log.Printf("Bookmarks to archive: %d", len(allBookmarks))
	for _, bookmarkDatum := range allBookmarks {
		queue.Submit(&InstapaperBookmarkDownloadJob{
			BookmarkData:     bookmarkDatum,
			Directory:        directory,
			APIClient:        &client,
			BookmarkService:  &bookmarkService,
			HighlightService: &highlightService,
			OutputWriter:     outputWriter,
		})
	}

	return nil
}

func listBookmarksFromFolders(bookmarkService instapaper.BookmarkService, folders []instapaper.Folder, bookmarks map[string]*bookmarkData) error {
	for _, folder := range folders {
		resp, err := bookmarkService.List(instapaper.BookmarkListRequestParams{
			// this is limited to 500 by the API, and pagination doesn't work,
			// so only the latest 500 bookmarks are returned.
			Limit:  100000,
			Folder: folder.ID.String(),
		})
		if err != nil {
			return err
		}
		for _, bookmark := range resp.Bookmarks {
			bookmark := bookmark
			data, ok := bookmarks[bookmark.URL]
			if ok {
				data.Bookmark = &bookmark
			} else {
				bookmarks[bookmark.URL] = &bookmarkData{Bookmark: &bookmark, ContainingFolder: folder.Slug}
			}
		}
	}
	return nil
}

func readBookmarksFromCSVExport(exportCSVFileName string) (map[string]*bookmarkData, error) {
	csvFile, err := os.Open(exportCSVFileName)
	if err != nil {
		return nil, err
	}
	defer csvFile.Close()
	records, err := csv.NewReader(csvFile).ReadAll()
	if err != nil {
		return nil, err
	}
	bookmarks := map[string]*bookmarkData{}
	if len(records) == 0 {
		return bookmarks, nil
	}
	for i, row := range records {
		if len(row) == 0 {
			continue
		}
		if i == 0 && row[0] == "URL" {
			// CSV title row
			continue
		}
		if len(row) < 5 {
			return nil, fmt.Errorf("csv row %d has %d columns, expected at least 5", i+1, len(row))
		}
		url := row[0]
		bookmarks[url] = &bookmarkData{
			BookmarkExportMeta: &bookmarkExportMeta{
				// URL,Title,Selection,Folder,Timestamp
				URL:       url,
				Title:     row[1],
				Selection: row[2],
				Folder:    row[3],
				Timestamp: row[4],
			},
			ContainingFolder: row[3],
		}
	}
	return bookmarks, nil
}

func main() {
	var emailAddress string
	flag.StringVar(&emailAddress, "email", "", "The email address for the login credentials")
	var passwordFile string
	flag.StringVar(&passwordFile, "password-file", "-", "The file containing the password (defaults to stdin)")
	var password string
	flag.StringVar(&password, "password", "", "The password associated with the given email")
	var directory string
	flag.StringVar(&directory, "directory", "archive", "The directory in which to write the archive")
	var exportCSVFileName string
	flag.StringVar(&exportCSVFileName, "export-csv-file", "instapaper-export.csv", "The path to the instapaper export CSV")
	var numWorkers int
	flag.IntVar(&numWorkers, "workers", runtime.NumCPU(), "Number of workers")
	var outputFormat string
	flag.StringVar(&outputFormat, "format", "jekyll", "Archive format")
	flag.Parse()

	if err := validateAuthEnvAndEmail(os.Getenv("INSTAPAPER_CLIENT_ID"), os.Getenv("INSTAPAPER_CLIENT_SECRET"), emailAddress); err != nil {
		fatal("%v", err)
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
	if len(password) == 0 {
		fatal("must supply password from stdin, via -password flag, or via -password-file flag")
	}

	apiClient, err := newInstapaperClient(emailAddress, password)
	if err != nil {
		fatal("error creating instapaper client: %v", err)
	}

	var outputWriter OutputWriter
	switch strings.ToLower(outputFormat) {
	case "jekyll":
		outputWriter = jekyllOutputWriter{Directory: directory}
	default:
		log.Fatalf("unsupported output format: %q", outputFormat)
	}

	if numWorkers < 1 {
		fatal("-workers must be at least 1, got %d", numWorkers)
	}
	queue := NewJobQueue(numWorkers)
	queue.Start()
	err = runArchive(queue, func() error {
		return createInstapaperArchive(*apiClient, directory, exportCSVFileName, outputWriter, queue)
	})
	if err != nil {
		fatal("error archiving bookmarks: %v", err)
	}
}

func runArchive(queue *JobQueue, archiveFn func() error) error {
	err := archiveFn()
	stopErr := queue.Stop()
	if err != nil {
		if stopErr != nil {
			return fmt.Errorf("%w (also failed to stop queue: %v)", err, stopErr)
		}
		return err
	}
	return stopErr
}
