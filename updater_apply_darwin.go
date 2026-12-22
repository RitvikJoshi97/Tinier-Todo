//go:build darwin

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

func updateAssetName() string    { return "Tinier-Todo-macOS-universal.zip" }
func updateChecksumName() string { return "SHA256SUMS-macOS.txt" }

var teamIDPattern = regexp.MustCompile(`(?m)^TeamIdentifier=([A-Z0-9]{10})$`)

// signingTeam returns the Developer ID team that signed the app, or "" when
// it is unsigned or only ad-hoc signed (as a local build is).
func signingTeam(app string) string {
	out, err := exec.Command("/usr/bin/codesign", "-dv", "--verbose=2", app).CombinedOutput()
	if err != nil {
		return ""
	}
	if m := teamIDPattern.FindStringSubmatch(string(out)); m != nil {
		return m[1]
	}
	return ""
}

// currentApp is the .app bundle this process runs from.
func currentApp() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	// …/Tinier Todo.app/Contents/MacOS/tinier-todo
	app := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
	if !strings.HasSuffix(app, ".app") {
		return "", errors.New("Tinier Todo isn't running from an app bundle.")
	}
	return app, nil
}

// inPlaceUpdateSupported says whether this copy can replace itself. It
// can't when it runs from a disk image or a quarantined download (macOS
// runs those from a read-only copy), from a folder the person can't write
// to, or when it isn't signed, since then the new version couldn't be
// checked against the old.
func inPlaceUpdateSupported() (bool, string) {
	app, err := currentApp()
	if err != nil {
		return false, err.Error()
	}
	if strings.Contains(app, "/AppTranslocation/") || strings.HasPrefix(app, "/Volumes/") {
		return false, "Move Tinier Todo to your Applications folder and open it from there, then update."
	}
	if !dirWritable(filepath.Dir(app)) {
		return false, "Tinier Todo can't replace itself in " + filepath.Dir(app) + ". Download the update instead."
	}
	if signingTeam(app) == "" {
		return false, "This copy isn't signed by a developer, so it can't check an update. Download it instead."
	}
	return true, ""
}

// The helper waits for the app to quit, swaps the bundle (keeping the old one
// until the new one is in place, and putting it back if anything fails),
// removes the download, and opens the app again.
const darwinSwapScript = `
PID="$1"; NEW="$2"; TARGET="$3"; WORK="$4"
i=0
while kill -0 "$PID" 2>/dev/null && [ "$i" -lt 150 ]; do sleep 0.2; i=$((i+1)); done
STAGE="$TARGET.updating"; OLD="$TARGET.old"
rm -rf "$STAGE" "$OLD"
if /usr/bin/ditto "$NEW" "$STAGE" && mv "$TARGET" "$OLD" && mv "$STAGE" "$TARGET"; then
  rm -rf "$OLD"
else
  if [ ! -e "$TARGET" ] && [ -e "$OLD" ]; then mv "$OLD" "$TARGET"; fi
  rm -rf "$STAGE"
fi
rm -rf "$WORK"
/usr/bin/open "$TARGET"
`

// applyUpdate unpacks the downloaded zip, checks that the new app is signed
// by the same developer as this one and accepted by Gatekeeper, then hands
// over to a helper that swaps the bundles once we've quit.
func applyUpdate(zip, workDir string, quit func()) error {
	app, err := currentApp()
	if err != nil {
		return err
	}
	team := signingTeam(app)
	if team == "" {
		return errors.New("this copy isn't signed, so an update can't be checked")
	}

	unpacked := filepath.Join(workDir, "unpacked")
	if out, err := exec.Command("/usr/bin/ditto", "-x", "-k", zip, unpacked).CombinedOutput(); err != nil {
		return fmt.Errorf("couldn't unpack the update: %v: %s", err, strings.TrimSpace(string(out)))
	}
	matches, _ := filepath.Glob(filepath.Join(unpacked, "*.app"))
	if len(matches) != 1 {
		return errors.New("the update doesn't contain exactly one app")
	}
	newApp := matches[0]

	if out, err := exec.Command("/usr/bin/codesign", "--verify", "--deep", "--strict", newApp).CombinedOutput(); err != nil {
		return fmt.Errorf("the update's signature is not valid: %s", strings.TrimSpace(string(out)))
	}
	if newTeam := signingTeam(newApp); newTeam != team {
		return errors.New("the update isn't signed by the same developer as this app, so it was not installed")
	}
	if out, err := exec.Command("/usr/sbin/spctl", "--assess", "--type", "execute", newApp).CombinedOutput(); err != nil {
		return fmt.Errorf("macOS would not accept the update: %s", strings.TrimSpace(string(out)))
	}

	if err := runDetached(darwinSwapScript, ownPID(), newApp, app, workDir); err != nil {
		return fmt.Errorf("couldn't start the installer step: %w", err)
	}
	quit()
	return nil
}
