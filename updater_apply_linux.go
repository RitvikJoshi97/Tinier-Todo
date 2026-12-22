//go:build linux

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func updateAssetName() string    { return "Tinier-Todo-Linux-x64.tar.gz" }
func updateChecksumName() string { return "SHA256SUMS-Linux.txt" }

func currentExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return exe, nil
}

// inPlaceUpdateSupported says whether the program file can be replaced: the
// folder it lives in has to be writable by the person running it (a copy in
// their home folder, yes; one under /usr/bin, no).
func inPlaceUpdateSupported() (bool, string) {
	exe, err := currentExecutable()
	if err != nil {
		return false, "Couldn't find where Tinier Todo is installed."
	}
	if !dirWritable(filepath.Dir(exe)) {
		return false, "Tinier Todo can't replace itself in " + filepath.Dir(exe) + ". Download the update instead."
	}
	return true, ""
}

// Waits for the app to quit, then starts the new program file.
const linuxRestartScript = `
PID="$1"; EXE="$2"; WORK="$3"
i=0
while kill -0 "$PID" 2>/dev/null && [ "$i" -lt 150 ]; do sleep 0.2; i=$((i+1)); done
rm -rf "$WORK"
exec "$EXE"
`

// applyUpdate unpacks the downloaded tarball and swaps the program file. On
// Linux a running program can be replaced by renaming a new file over it.
func applyUpdate(archive, workDir string, quit func()) error {
	exe, err := currentExecutable()
	if err != nil {
		return err
	}
	fresh := exe + ".new"
	if err := extractFromTarGz(archive, "tinier-todo", fresh); err != nil {
		_ = os.Remove(fresh)
		return fmt.Errorf("couldn't unpack the update: %w", err)
	}
	info, err := os.Stat(fresh)
	if err != nil || info.Size() < 1<<20 {
		_ = os.Remove(fresh)
		return errors.New("the update's program file looks wrong, so it was not installed")
	}
	if err := os.Rename(fresh, exe); err != nil {
		_ = os.Remove(fresh)
		return fmt.Errorf("couldn't replace the program file: %w", err)
	}
	if err := runDetached(linuxRestartScript, ownPID(), exe, workDir); err != nil {
		return fmt.Errorf("couldn't restart: %w", err)
	}
	quit()
	return nil
}
