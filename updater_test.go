package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVersionComparison(t *testing.T) {
	cases := []struct {
		candidate, current string
		want               bool
	}{
		{"v1.1.1", "1.1.0", true},
		{"v1.2.0", "1.1.9", true},
		{"v2.0.0", "1.9.9", true},
		{"v1.1.0", "1.1.0", false},
		{"v1.0.9", "1.1.0", false},
		{"v1.10.0", "1.9.0", true}, // numbers, not text
		{"v1.1.0", "dev", false},
		{"v1.1.0", "dev-1a2b3c4", false},
		{"banana", "1.0.0", false},
		{"v1.2", "1.1.0", true},
	}
	for _, c := range cases {
		if got := newerVersion(c.candidate, c.current); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v, want %v", c.candidate, c.current, got, c.want)
		}
	}
}

func TestParseChecksums(t *testing.T) {
	hash := strings.Repeat("ab", 32)
	sums := parseChecksums(strings.NewReader(hash + "  Tinier-Todo.zip\n" + strings.ToUpper(hash) + " *Other.exe\nnot a checksum line\n"))
	if sums["Tinier-Todo.zip"] != hash || sums["Other.exe"] != hash || len(sums) != 2 {
		t.Fatalf("unexpected checksums: %v", sums)
	}
}

func TestExtractFromTarGz(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.tar.gz")
	writeTarGz(t, archive, map[string]string{"tinier-todo": "binary-bytes", "README": "x"})
	out := filepath.Join(dir, "out")
	if err := extractFromTarGz(archive, "tinier-todo", out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(out); string(b) != "binary-bytes" {
		t.Fatalf("got %q", b)
	}
	if err := extractFromTarGz(archive, "missing", filepath.Join(dir, "x")); err == nil {
		t.Fatal("expected an error for a file that isn't in the archive")
	}
}

func writeTarGz(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
}

// fakeGitHub serves a release whose assets are the given files, plus a
// checksum list for them. It returns the server and the release it serves.
func fakeGitHub(t *testing.T, tag string, assets map[string]string, sums map[string]string) *httptest.Server {
	t.Helper()
	var server *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/release", func(w http.ResponseWriter, r *http.Request) {
		release := releaseInfo{Tag: tag, HTMLURL: updateReleaseURL + "tag/" + tag, Body: "What's new", PublishedAt: "2026-12-22T10:00:00Z"}
		for name, body := range assets {
			release.Assets = append(release.Assets, releaseAsset{Name: name, URL: server.URL + "/dl/" + name, Size: int64(len(body))})
		}
		var list strings.Builder
		for name, sum := range sums {
			fmt.Fprintf(&list, "%s  %s\n", sum, name)
		}
		release.Assets = append(release.Assets, releaseAsset{Name: updateChecksumName(), URL: server.URL + "/dl/sums", Size: int64(list.Len())})
		json.NewEncoder(w).Encode(release)
	})
	mux.HandleFunc("/dl/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/dl/")
		if name == "sums" {
			for n, sum := range sums {
				fmt.Fprintf(w, "%s  %s\n", sum, n)
			}
			return
		}
		fmt.Fprint(w, assets[name])
	})
	server = httptest.NewServer(mux)
	t.Cleanup(server.Close)

	savedURL, savedHost, savedVersion := updateAPIURL, allowedDownloadHost, version
	updateAPIURL = server.URL + "/release"
	allowedDownloadHost = func(host string) bool { return isLoopbackHost(host) }
	t.Cleanup(func() { updateAPIURL, allowedDownloadHost, version = savedURL, savedHost, savedVersion })
	return server
}

func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestCheckFindsNewerRelease(t *testing.T) {
	asset := updateAssetName()
	fakeGitHub(t, "v1.2.0", map[string]string{asset: "new-app"}, map[string]string{asset: sha("new-app")})
	version = "1.1.0"
	app := &App{store: newTestStore(t)}
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

	status, err := app.checkForUpdate(false, now)
	if err != nil {
		t.Fatal(err)
	}
	if !status.Available || !status.Show || status.Latest != "1.2.0" || status.Notes != "What's new" {
		t.Fatalf("unexpected status: %+v", status)
	}
	if !strings.HasPrefix(status.URL, updateReleaseURL) {
		t.Fatalf("release page URL not trusted: %q", status.URL)
	}
	if status.LastChecked == "" {
		t.Fatal("the check time should be saved")
	}
}

func TestCheckSameVersionAndDevBuild(t *testing.T) {
	asset := updateAssetName()
	fakeGitHub(t, "v1.1.0", map[string]string{asset: "x"}, map[string]string{asset: sha("x")})
	app := &App{store: newTestStore(t)}
	now := time.Now()

	version = "1.1.0"
	if status, _ := app.checkForUpdate(true, now); status.Available || status.Show {
		t.Fatalf("same version should not offer an update: %+v", status)
	}
	version = "dev-abc1234"
	status, err := app.checkForUpdate(true, now)
	if err != nil || !status.DevBuild || status.Available {
		t.Fatalf("a development build should not check: %+v, %v", status, err)
	}
}

func TestSnoozeSkipAndTurnOff(t *testing.T) {
	asset := updateAssetName()
	fakeGitHub(t, "v1.2.0", map[string]string{asset: "x"}, map[string]string{asset: sha("x")})
	version = "1.1.0"
	app := &App{store: newTestStore(t)}
	now := time.Now()
	if status, _ := app.checkForUpdate(false, now); !status.Show {
		t.Fatal("banner should show first")
	}

	// Remind me later: hidden for the period, then back.
	if _, err := app.SnoozeUpdate(1); err != nil {
		t.Fatal(err)
	}
	if status := app.updateStatus(now.Add(2 * time.Hour)); status.Show || !status.Available {
		t.Fatalf("snoozed: banner should be hidden but the update still available: %+v", status)
	}
	if status := app.updateStatus(now.Add(25 * time.Hour)); !status.Show {
		t.Fatalf("snooze should have ended: %+v", status)
	}
	if _, err := app.SnoozeUpdate(0); err == nil {
		t.Fatal("a snooze of 0 days should be refused")
	}

	// Skip this version: hidden until a newer one.
	if _, err := app.SkipUpdate(); err != nil {
		t.Fatal(err)
	}
	if status := app.updateStatus(now.Add(30 * 24 * time.Hour)); status.Show {
		t.Fatalf("skipped version should stay hidden: %+v", status)
	}
	fakeGitHub(t, "v1.3.0", map[string]string{asset: "x"}, map[string]string{asset: sha("x")})
	version = "1.1.0"
	now = now.Add(25 * time.Hour) // the one-day snooze from above has ended
	if status, _ := app.checkForUpdate(false, now); !status.Show || status.Latest != "1.3.0" {
		t.Fatalf("a newer version should show again after a skip: %+v", status)
	}

	// A manual check clears an earlier skip.
	app.SkipUpdate()
	if status, _ := app.checkForUpdate(true, now); !status.Show {
		t.Fatalf("a manual check should show the update again: %+v", status)
	}

	// Turn checks off: automatic checks stop, manual ones still work.
	if _, err := app.SetUpdateChecks(false); err != nil {
		t.Fatal(err)
	}
	if status := app.updateStatus(now); status.Show || status.Enabled {
		t.Fatalf("checks are off, banner should be hidden: %+v", status)
	}
	app.updater.release = nil
	if status, _ := app.checkForUpdate(false, now); status.Available {
		t.Fatal("an automatic check must not go online when checks are off")
	}
	if status, _ := app.checkForUpdate(true, now); !status.Available {
		t.Fatal("a manual check should work even when automatic checks are off")
	}
}

func TestSaveSettingsKeepsUpdateChoices(t *testing.T) {
	app := &App{store: newTestStore(t)}
	if _, err := app.SetUpdateChecks(false); err != nil {
		t.Fatal(err)
	}
	// The UI sends back a whole Settings value with default update choices.
	if _, err := app.SaveSettings(Settings{Reminders: ReminderSettings{Enabled: true, Hour: 14}}); err != nil {
		t.Fatal(err)
	}
	settings, _ := app.store.Settings()
	if settings.Updates.Enabled || settings.Reminders.Hour != 14 {
		t.Fatalf("SaveSettings must change only the reminders: %+v", settings)
	}
}

func TestOldSettingsFileDefaultsToChecksOn(t *testing.T) {
	store := newTestStore(t)
	if err := os.WriteFile(store.settingsPath(), []byte(`{"reminders":{"enabled":false,"hour":7}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	settings, err := store.Settings()
	if err != nil || !settings.Updates.Enabled || settings.Reminders.Enabled {
		t.Fatalf("settings from before updates existed: %+v, %v", settings, err)
	}
}

func TestDownloadVerifiesChecksum(t *testing.T) {
	asset := updateAssetName()
	version = "1.1.0"

	t.Run("matching checksum", func(t *testing.T) {
		fakeGitHub(t, "v1.2.0", map[string]string{asset: "new-app"}, map[string]string{asset: sha("new-app")})
		release, err := fetchLatestRelease(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var last updateProgress
		file, err := downloadAndVerify(release, t.TempDir(), func(p updateProgress) { last = p })
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(file); string(b) != "new-app" || last.Stage != "verifying" {
			t.Fatalf("got %q, last progress %+v", b, last)
		}
	})

	t.Run("tampered download", func(t *testing.T) {
		fakeGitHub(t, "v1.2.0", map[string]string{asset: "evil-app"}, map[string]string{asset: sha("new-app")})
		release, _ := fetchLatestRelease(t.Context())
		if _, err := downloadAndVerify(release, t.TempDir(), func(updateProgress) {}); err == nil || !strings.Contains(err.Error(), "checksum") {
			t.Fatalf("a download that doesn't match must be refused, got %v", err)
		}
	})

	t.Run("no checksum entry", func(t *testing.T) {
		fakeGitHub(t, "v1.2.0", map[string]string{asset: "new-app"}, map[string]string{"Something-else.zip": sha("x")})
		release, _ := fetchLatestRelease(t.Context())
		if _, err := downloadAndVerify(release, t.TempDir(), func(updateProgress) {}); err == nil {
			t.Fatal("a download with no published checksum must be refused")
		}
	})
}

func TestRefusesOtherHostsAndPrereleases(t *testing.T) {
	saved := allowedDownloadHost
	defer func() { allowedDownloadHost = saved }()
	if allowedDownloadHost("evil.example.com") || allowedDownloadHost("github.com.evil.com") || allowedDownloadHost("notgithub.com") {
		t.Fatal("only GitHub's hosts should be allowed")
	}
	for _, host := range []string{"api.github.com", "github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com"} {
		if !allowedDownloadHost(host) {
			t.Errorf("%s should be allowed", host)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(releaseInfo{Tag: "v9.9.9", Prerelease: true})
	}))
	defer srv.Close()
	savedURL := updateAPIURL
	defer func() { updateAPIURL = savedURL }()
	updateAPIURL = srv.URL
	allowedDownloadHost = func(host string) bool { return isLoopbackHost(host) }
	if _, err := fetchLatestRelease(t.Context()); err == nil {
		t.Fatal("a prerelease must not be offered")
	}
}
