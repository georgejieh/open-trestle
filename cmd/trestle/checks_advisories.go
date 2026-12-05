package main

import (
	"archive/zip"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/georgejieh/open-trestle/internal/repochecks"
)

// The advisory databases are the whole-ecosystem archives of the OSV
// database, which osv-scanner reads offline. Each download is a plain GET of
// a fixed URL that names only the ecosystem.
var (
	advisoriesBaseURL   = "https://osv-vulnerabilities.storage.googleapis.com"
	advisoriesTransport http.RoundTripper
	advisoriesTerminal  = func(stdin io.Reader) bool { file, ok := stdin.(*os.File); return ok && isTerminal(file) }
)

const (
	// maxAdvisoryArchiveBytes bounds one ecosystem's archive.
	maxAdvisoryArchiveBytes = 1 << 30
	advisoriesTimeout       = 30 * time.Minute
)

// runChecksAdvisories is `trestle checks advisories update [--yes]`.
func runChecksAdvisories(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		writeChecksUsage(stdout)
		return 0
	}
	flags := flag.NewFlagSet("trestle checks advisories update", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	yes := flags.Bool("yes", false, "")
	if len(args) == 0 || args[0] != "update" || flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		writeChecksUsage(stderr)
		return 2
	}
	checkout, err := findRepositoryCheckout(ctx)
	if err != nil {
		return commandFail(stderr, 2, "checks", "this folder is not inside a Git checkout, or git is not installed. Nothing was downloaded.", "cd REPOSITORY && trestle checks advisories update")
	}
	ecosystems, err := repochecks.RepositoryAdvisoryEcosystems(checkout)
	if err != nil {
		return commandFail(stderr, 1, "checks", fmt.Sprintf("the checkout's files could not be listed (%s). Nothing was downloaded.", withoutHomeFolder(err.Error())))
	}
	folder, err := repochecks.AdvisoryDatabaseFolder(os.Getenv)
	if err != nil {
		return commandFail(stderr, 1, "checks", "the advisory database folder cannot be found: "+err.Error()+". Set HOME or XDG_STATE_HOME. Nothing was downloaded.")
	}
	w := latestReviewPrinter(ctx, stdout, "")
	if len(ecosystems) == 0 {
		w.say("  %s This repository has no lock file the dependency advisory check reads, so there is nothing to download.", w.optional)
		return 0
	}
	w.say("%s", w.style.paint(initToneHeading, "Open Trestle · advisory databases"))
	w.say("  Ecosystems: %s, from this repository's lock files.", strings.Join(ecosystems, ", "))
	w.say("  Each is the whole ecosystem's database from %s, saved in %s. The requests name only the ecosystems.", advisoriesBaseURL, initDisplayPath(folder))
	if !*yes && !advisoriesTerminal(stdin) {
		return commandFail(stderr, 2, "checks", "downloading needs your confirmation: run trestle checks advisories update in a terminal, or pass --yes. Nothing was downloaded.")
	}
	if !*yes && !updateConfirm(ctx, w, stdin, "Download them now?") {
		w.say("  Nothing was downloaded.")
		return 0
	}
	failed := 0
	for _, ecosystem := range ecosystems {
		size, err := downloadAdvisoryDatabase(ctx, folder, ecosystem)
		if err != nil {
			failed++
			w.say("  %s %s: %s.", w.bad, ecosystem, err)
			continue
		}
		w.say("  %s %s: %s.", w.ok, ecosystem, updateSize(size))
	}
	if failed > 0 {
		return commandFail(stderr, 1, "checks", fmt.Sprintf("%d of %d advisory databases could not be downloaded. Any earlier copy of them stays.", failed, len(ecosystems)), "trestle checks advisories update")
	}
	return 0
}

// downloadAdvisoryDatabase replaces the database of ecosystem in folder and
// returns its size. A download that is not a zip archive of JSON records,
// or is larger than maxAdvisoryArchiveBytes, is refused, and the earlier
// copy stays.
func downloadAdvisoryDatabase(ctx context.Context, folder, ecosystem string) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, advisoriesTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, advisoriesBaseURL+"/"+url.PathEscape(ecosystem)+"/all.zip", nil)
	if err != nil {
		return 0, err
	}
	response, err := (&http.Client{Transport: advisoriesTransport}).Do(request)
	if err != nil {
		return 0, fmt.Errorf("the download failed (%v)", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("the server answered %s", response.Status)
	}
	target := repochecks.AdvisoryDatabaseFile(folder, ecosystem)
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return 0, fmt.Errorf("the folder could not be made (%s)", withoutHomeFolder(err.Error()))
	}
	partial, err := os.CreateTemp(filepath.Dir(target), "all-*.zip.partial")
	if err != nil {
		return 0, fmt.Errorf("the file could not be written (%s)", withoutHomeFolder(err.Error()))
	}
	defer os.Remove(partial.Name())
	size, err := io.Copy(partial, io.LimitReader(response.Body, maxAdvisoryArchiveBytes+1))
	if closeErr := partial.Close(); err == nil {
		err = closeErr
	}
	switch {
	case err != nil:
		return 0, fmt.Errorf("the download failed (%s)", withoutHomeFolder(err.Error()))
	case size > maxAdvisoryArchiveBytes:
		return 0, fmt.Errorf("the archive is larger than %s, so it was refused", updateSize(maxAdvisoryArchiveBytes))
	}
	if !advisoryArchive(partial.Name()) {
		return 0, errors.New("the download is not a zip archive of advisories, so it was refused")
	}
	if err := os.Rename(partial.Name(), target); err != nil {
		return 0, fmt.Errorf("the file could not be replaced (%s)", withoutHomeFolder(err.Error()))
	}
	return size, nil
}

// advisoryArchive reports whether file is a zip archive whose entries are
// JSON records.
func advisoryArchive(file string) bool {
	archive, err := zip.OpenReader(file)
	if err != nil {
		return false
	}
	defer archive.Close()
	for _, entry := range archive.File {
		if !strings.HasSuffix(entry.Name, ".json") {
			return false
		}
	}
	return len(archive.File) > 0
}
