//go:build windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func updateAssetName() string    { return "Tinier-Todo-Windows-x64-setup.exe" }
func updateChecksumName() string { return "SHA256SUMS-Windows.txt" }

func ownPID() string { return itoa(os.Getpid()) }

// inPlaceUpdateSupported: the installer updates a copy that was installed
// with it (under Program Files). A portable copy is just downloaded again.
func inPlaceUpdateSupported() (bool, string) {
	exe, err := os.Executable()
	if err != nil {
		return false, "Couldn't find where Tinier Todo is installed."
	}
	for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432"} {
		root := os.Getenv(env)
		if root != "" && strings.HasPrefix(strings.ToLower(exe), strings.ToLower(filepath.Clean(root))+`\`) {
			return true, ""
		}
	}
	return false, "This looks like the portable copy. Download the update instead."
}

// applyUpdate runs the downloaded installer (Windows asks for permission, as
// the installer needs it) and quits so the installer can replace the files.
func applyUpdate(installer, workDir string, quit func()) error {
	if !strings.HasSuffix(strings.ToLower(installer), ".exe") {
		return errors.New("unexpected installer file")
	}
	// "start" opens the file the way Explorer does, so the permission prompt
	// appears; starting an installer that needs it directly would fail.
	cmd := exec.Command("cmd", "/c", "start", "", installer)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	quit()
	return nil
}
