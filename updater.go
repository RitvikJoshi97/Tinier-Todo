package main

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Update checks. About once a day the app asks GitHub for the newest release
// of this project (one HTTPS request to the public releases API, with no
// account, identifier or personal data) and, when there is a newer version,
// shows a banner. The person can update from the banner, put it off, skip a
// version, or turn the checks off in Settings.
//
// Installing downloads the release asset for this platform, checks it against
// the SHA-256 list published with the release, and (on macOS) checks that it
// is signed by the same developer as the running app, before replacing the
// app. See updater_apply_*.go for the per-platform part.

const updateRepo = "RitvikJoshi97/Tinier-Todo"

const (
	updateCheckEvery   = 24 * time.Hour
	updateMaxDownload  = 200 << 20 // far above the real size (~10 MB): a safety limit
	updateReleaseURL   = "https://github.com/" + updateRepo + "/releases/"
	updateHTTPTimeout  = 20 * time.Second
	updateDownloadTime = 10 * time.Minute
)

// updateAPIURL is a variable so tests can point it at a local server.
var updateAPIURL = "https://api.github.com/repos/" + updateRepo + "/releases/latest"

// allowedDownloadHost says which hosts the app will contact for an update:
// GitHub, and the hosts GitHub serves release files from. It is a variable so
// tests can allow their local server.
var allowedDownloadHost = func(host string) bool {
	host = strings.ToLower(host)
	return host == "api.github.com" || host == "github.com" || strings.HasSuffix(host, ".githubusercontent.com")
}

// updateTestHook is nil in every shipped build. Only a build made with
// `-tags updatetest` (updater_e2e.go) sets it, to drive an update by itself
// in an end-to-end test.
var updateTestHook func(*App)

// UpdateSettings are the person's choices about update checks.
type UpdateSettings struct {
	Enabled        bool   `json:"enabled"`
	SkippedVersion string `json:"skippedVersion"`
	SnoozedUntil   string `json:"snoozedUntil"` // RFC 3339, empty when not snoozed
	LastChecked    string `json:"lastChecked"`  // RFC 3339
}

// UpdateStatus is what the UI shows.
type UpdateStatus struct {
	Current     string `json:"current"`
	Latest      string `json:"latest"`
	Available   bool   `json:"available"`   // a newer version exists
	Show        bool   `json:"show"`        // ...and the banner should be showing
	Notes       string `json:"notes"`       // the release notes (Markdown)
	URL         string `json:"url"`         // the release page
	PublishedAt string `json:"publishedAt"` // RFC 3339
	CanInstall  bool   `json:"canInstall"`  // this copy of the app can replace itself
	Reason      string `json:"reason"`      // why it can't, when it can't
	Enabled     bool   `json:"enabled"`     // update checks are on
	DevBuild    bool   `json:"devBuild"`    // not a release build: nothing to compare
	LastChecked string `json:"lastChecked"`
	Error       string `json:"error"` // the last check failed
}

type releaseAsset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

type releaseInfo struct {
	Tag         string         `json:"tag_name"`
	HTMLURL     string         `json:"html_url"`
	Body        string         `json:"body"`
	PublishedAt string         `json:"published_at"`
	Draft       bool           `json:"draft"`
	Prerelease  bool           `json:"prerelease"`
	Assets      []releaseAsset `json:"assets"`
}

type updaterState struct {
	mu         sync.Mutex
	release    *releaseInfo
	lastError  string
	installing bool
}

// ---------- versions ----------

// parseVersion reads "v1.2.3" or "1.2.3" (anything after a "-" or "+" is
// ignored). Builds that aren't releases ("dev", "dev-1a2b3c4") don't parse.
func parseVersion(s string) ([3]int, bool) {
	var v [3]int
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return v, false
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

// newerVersion reports whether candidate is a higher version than current.
func newerVersion(candidate, current string) bool {
	c, ok := parseVersion(candidate)
	if !ok {
		return false
	}
	cur, ok := parseVersion(current)
	if !ok {
		return false
	}
	for i := range c {
		if c[i] != cur[i] {
			return c[i] > cur[i]
		}
	}
	return false
}

func isReleaseBuild() bool {
	_, ok := parseVersion(version)
	return ok
}

// ---------- settings ----------

func (s *Store) updateSettings() (UpdateSettings, error) {
	settings, err := s.Settings()
	return settings.Updates, err
}

// saveUpdateSettings changes only the update part of the settings file.
func (s *Store) saveUpdateSettings(change func(*UpdateSettings)) (UpdateSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	settings := defaultSettings()
	if err := readJSON(s.settingsPath(), &settings); err != nil {
		return settings.Updates, err
	}
	settings = sanitizeSettings(settings)
	change(&settings.Updates)
	return settings.Updates, writeJSONAtomic(s.settingsPath(), settings, false)
}

// ---------- talking to GitHub ----------

func updateHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return checkDownloadURL(req.URL)
		},
	}
}

func checkDownloadURL(u *url.URL) error {
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackHost(u.Hostname())) {
		return fmt.Errorf("refusing to use %s", u.Redacted())
	}
	if !allowedDownloadHost(u.Hostname()) {
		return fmt.Errorf("refusing to contact %s", u.Hostname())
	}
	return nil
}

func httpGet(ctx context.Context, client *http.Client, rawURL string) (*http.Response, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if err := checkDownloadURL(u); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Tinier-Todo-update-check")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	return resp, nil
}

func fetchLatestRelease(ctx context.Context) (*releaseInfo, error) {
	resp, err := httpGet(ctx, updateHTTPClient(updateHTTPTimeout), updateAPIURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var release releaseInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&release); err != nil {
		return nil, fmt.Errorf("couldn't read the release information: %w", err)
	}
	if release.Draft || release.Prerelease {
		return nil, errors.New("the latest release is not a final release")
	}
	if _, ok := parseVersion(release.Tag); !ok {
		return nil, fmt.Errorf("unexpected release name %q", release.Tag)
	}
	return &release, nil
}

func (r *releaseInfo) asset(name string) (releaseAsset, bool) {
	for _, asset := range r.Assets {
		if asset.Name == name {
			return asset, true
		}
	}
	return releaseAsset{}, false
}

// releasePageURL is the release's page on GitHub, falling back to the
// releases list if the response had something unexpected.
func (r *releaseInfo) releasePageURL() string {
	if strings.HasPrefix(r.HTMLURL, updateReleaseURL) {
		return r.HTMLURL
	}
	return updateReleaseURL + "latest"
}

// ---------- status ----------

func (a *App) updateStatus(now time.Time) UpdateStatus {
	status := UpdateStatus{Current: version, DevBuild: !isReleaseBuild()}
	settings, _ := a.store.updateSettings()
	status.Enabled = settings.Enabled
	status.LastChecked = settings.LastChecked

	a.updater.mu.Lock()
	release := a.updater.release
	status.Error = a.updater.lastError
	a.updater.mu.Unlock()

	if release == nil || status.DevBuild {
		return status
	}
	status.Latest = strings.TrimPrefix(release.Tag, "v")
	status.Notes = release.Body
	status.URL = release.releasePageURL()
	status.PublishedAt = release.PublishedAt
	status.Available = newerVersion(release.Tag, version)
	if !status.Available {
		return status
	}
	status.CanInstall, status.Reason = inPlaceUpdateSupported()
	if _, ok := release.asset(updateAssetName()); !ok {
		status.CanInstall, status.Reason = false, "This release has no download for this system."
	}
	status.Show = settings.Enabled && settings.SkippedVersion != status.Latest && !snoozed(settings, now)
	return status
}

func snoozed(settings UpdateSettings, now time.Time) bool {
	until, err := time.Parse(time.RFC3339, settings.SnoozedUntil)
	return err == nil && now.Before(until)
}

// checkForUpdate asks GitHub for the latest release. A manual check (from the
// menu or Settings) works even when automatic checks are off, and shows the
// banner even for a skipped or snoozed version.
func (a *App) checkForUpdate(manual bool, now time.Time) (UpdateStatus, error) {
	if !isReleaseBuild() {
		return a.updateStatus(now), nil
	}
	settings, err := a.store.updateSettings()
	if err != nil {
		return a.updateStatus(now), err
	}
	if !manual && !settings.Enabled {
		return a.updateStatus(now), nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), updateHTTPTimeout+5*time.Second)
	defer cancel()
	release, err := fetchLatestRelease(ctx)

	a.updater.mu.Lock()
	if err != nil {
		a.updater.lastError = "Couldn't check for updates: " + err.Error()
	} else {
		a.updater.lastError = ""
		a.updater.release = release
	}
	a.updater.mu.Unlock()
	if err != nil {
		return a.updateStatus(now), err
	}

	_, saveErr := a.store.saveUpdateSettings(func(u *UpdateSettings) {
		u.LastChecked = now.UTC().Format(time.RFC3339)
		if manual && newerVersion(release.Tag, version) {
			// Asking again means "show me": forget an earlier snooze or skip.
			u.SnoozedUntil = ""
			u.SkippedVersion = ""
		}
	})
	if saveErr != nil {
		log.Printf("Couldn't save the update check time: %v", saveErr)
	}
	return a.updateStatus(now), nil
}

func (a *App) emitUpdateStatus(status UpdateStatus) {
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "updateStatus", status)
	}
}

// startUpdateChecks checks shortly after start-up and then whenever a day has
// passed since the last check.
func (a *App) startUpdateChecks() {
	if updateTestHook != nil {
		go updateTestHook(a)
	}
	if !isReleaseBuild() {
		return
	}
	go func() {
		time.Sleep(8 * time.Second)
		for {
			settings, err := a.store.updateSettings()
			if err == nil && settings.Enabled && updateDue(settings, time.Now()) {
				if status, err := a.checkForUpdate(false, time.Now()); err != nil {
					log.Printf("Update check failed: %v", err)
				} else {
					a.emitUpdateStatus(status)
				}
			}
			time.Sleep(time.Hour)
		}
	}()
}

func updateDue(settings UpdateSettings, now time.Time) bool {
	last, err := time.Parse(time.RFC3339, settings.LastChecked)
	return err != nil || now.Sub(last) >= updateCheckEvery-time.Hour
}

// ---------- methods the UI calls ----------

// GetUpdateStatus returns what is known about updates, without going online.
func (a *App) GetUpdateStatus() UpdateStatus {
	return a.updateStatus(time.Now())
}

// CheckForUpdate asks GitHub now. It's what *Check now* and *Tools → Check for
// Updates…* do.
func (a *App) CheckForUpdate() (UpdateStatus, error) {
	status, err := a.checkForUpdate(true, time.Now())
	a.emitUpdateStatus(status)
	return status, err
}

// SnoozeUpdate hides the banner for a number of days.
func (a *App) SnoozeUpdate(days int) (UpdateStatus, error) {
	if days < 1 || days > 90 {
		return a.updateStatus(time.Now()), errors.New("choose between 1 and 90 days")
	}
	until := time.Now().Add(time.Duration(days) * 24 * time.Hour).UTC().Format(time.RFC3339)
	_, err := a.store.saveUpdateSettings(func(u *UpdateSettings) { u.SnoozedUntil = until })
	return a.updateStatus(time.Now()), err
}

// SkipUpdate hides the banner until a version newer than the one on offer.
func (a *App) SkipUpdate() (UpdateStatus, error) {
	status := a.updateStatus(time.Now())
	if status.Latest == "" {
		return status, nil
	}
	_, err := a.store.saveUpdateSettings(func(u *UpdateSettings) { u.SkippedVersion = status.Latest })
	return a.updateStatus(time.Now()), err
}

// SetUpdateChecks turns the automatic checks on or off.
func (a *App) SetUpdateChecks(enabled bool) (UpdateStatus, error) {
	_, err := a.store.saveUpdateSettings(func(u *UpdateSettings) {
		u.Enabled = enabled
		if enabled {
			u.SnoozedUntil = ""
		}
	})
	return a.updateStatus(time.Now()), err
}

// OpenUpdatePage opens the release page in the browser, for when the app
// can't install the update itself.
func (a *App) OpenUpdatePage() {
	a.updater.mu.Lock()
	release := a.updater.release
	a.updater.mu.Unlock()
	target := updateReleaseURL + "latest"
	if release != nil {
		target = release.releasePageURL()
	}
	runtime.BrowserOpenURL(a.ctx, target)
}

type updateProgress struct {
	Stage   string  `json:"stage"` // downloading, verifying, installing, restarting, error
	Percent float64 `json:"percent"`
	Error   string  `json:"error"`
}

func (a *App) emitUpdateProgress(p updateProgress) {
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "updateProgress", p)
	}
}

// InstallUpdate downloads and installs the available update, then restarts
// the app. It returns at once; progress arrives as "updateProgress" events.
func (a *App) InstallUpdate() error {
	status := a.updateStatus(time.Now())
	if !status.Available {
		return errors.New("there is no update to install")
	}
	if !status.CanInstall {
		return errors.New(status.Reason)
	}
	a.updater.mu.Lock()
	if a.updater.installing {
		a.updater.mu.Unlock()
		return errors.New("an update is already being installed")
	}
	a.updater.installing = true
	release := a.updater.release
	a.updater.mu.Unlock()

	go func() {
		err := a.runUpdate(release)
		a.updater.mu.Lock()
		a.updater.installing = false
		a.updater.mu.Unlock()
		if err != nil {
			log.Printf("Update failed: %v", err)
			a.emitUpdateProgress(updateProgress{Stage: "error", Error: err.Error()})
		}
	}()
	return nil
}

func (a *App) runUpdate(release *releaseInfo) error {
	dir, err := os.MkdirTemp("", "tinier-todo-update-")
	if err != nil {
		return err
	}
	// The directory stays until the update has been applied (the macOS and
	// Linux helpers delete it); remove it ourselves if we give up.
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(dir)
		}
	}()

	file, err := downloadAndVerify(release, dir, func(p updateProgress) { a.emitUpdateProgress(p) })
	if err != nil {
		return err
	}
	a.emitUpdateProgress(updateProgress{Stage: "installing", Percent: 100})
	if err := applyUpdate(file, dir, func() {
		keep = true
		a.emitUpdateProgress(updateProgress{Stage: "restarting", Percent: 100})
		// A moment for the UI to show "Restarting…".
		time.Sleep(600 * time.Millisecond)
		runtime.Quit(a.ctx)
	}); err != nil {
		return err
	}
	return nil
}

// ---------- downloading ----------

func downloadAndVerify(release *releaseInfo, dir string, progress func(updateProgress)) (string, error) {
	assetName := updateAssetName()
	asset, ok := release.asset(assetName)
	if !ok {
		return "", fmt.Errorf("the release has no %s", assetName)
	}
	sumsAsset, ok := release.asset(updateChecksumName())
	if !ok {
		return "", fmt.Errorf("the release has no checksum list (%s), so the download can't be verified", updateChecksumName())
	}

	ctx, cancel := context.WithTimeout(context.Background(), updateDownloadTime)
	defer cancel()
	client := updateHTTPClient(updateDownloadTime)

	wantSum, err := fetchChecksum(ctx, client, sumsAsset.URL, assetName)
	if err != nil {
		return "", err
	}

	dest := filepath.Join(dir, assetName)
	progress(updateProgress{Stage: "downloading", Percent: 0})
	gotSum, err := downloadFile(ctx, client, asset.URL, dest, asset.Size, func(percent float64) {
		progress(updateProgress{Stage: "downloading", Percent: percent})
	})
	if err != nil {
		return "", err
	}
	progress(updateProgress{Stage: "verifying", Percent: 100})
	if gotSum != wantSum {
		return "", errors.New("the download doesn't match its published checksum, so it was discarded")
	}
	return dest, nil
}

// parseChecksums reads the output of sha256sum / shasum: "<hash>  <file>".
func parseChecksums(r io.Reader) map[string]string {
	sums := map[string]string{}
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 2 || len(fields[0]) != 64 {
			continue
		}
		sums[strings.TrimPrefix(fields[1], "*")] = strings.ToLower(fields[0])
	}
	return sums
}

func fetchChecksum(ctx context.Context, client *http.Client, sumsURL, name string) (string, error) {
	resp, err := httpGet(ctx, client, sumsURL)
	if err != nil {
		return "", fmt.Errorf("couldn't get the checksum list: %w", err)
	}
	defer resp.Body.Close()
	sum, ok := parseChecksums(io.LimitReader(resp.Body, 1<<20))[name]
	if !ok {
		return "", fmt.Errorf("the checksum list has no entry for %s", name)
	}
	return sum, nil
}

// downloadFile saves the URL to dest and returns the SHA-256 of what it saved.
func downloadFile(ctx context.Context, client *http.Client, rawURL, dest string, size int64, progress func(float64)) (string, error) {
	resp, err := httpGet(ctx, client, rawURL)
	if err != nil {
		return "", fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()
	total := resp.ContentLength
	if total <= 0 {
		total = size
	}
	if total > updateMaxDownload {
		return "", errors.New("the download is larger than expected")
	}

	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	var done int64
	lastPercent := -1.0
	buf := make([]byte, 64<<10)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			done += int64(n)
			if done > updateMaxDownload {
				out.Close()
				return "", errors.New("the download is larger than expected")
			}
			hash.Write(buf[:n])
			if _, err := out.Write(buf[:n]); err != nil {
				out.Close()
				return "", err
			}
			if total > 0 {
				if p := float64(int(float64(done) / float64(total) * 100)); p != lastPercent {
					lastPercent = p
					progress(p)
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			out.Close()
			return "", fmt.Errorf("download failed: %w", readErr)
		}
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// extractFromTarGz copies one regular file out of a .tar.gz, by base name.
func extractFromTarGz(archive, name, dest string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			return fmt.Errorf("%s is not in the archive", name)
		}
		if err != nil {
			return err
		}
		if header.Typeflag != tar.TypeReg || filepath.Base(header.Name) != name {
			continue
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, io.LimitReader(tr, updateMaxDownload)); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// dirWritable reports whether files can be created in dir.
func dirWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".tinier-todo-write-test-")
	if err != nil {
		return false
	}
	name := f.Name()
	f.Close()
	_ = os.Remove(name)
	return true
}
