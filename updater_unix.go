//go:build darwin || linux

package main

import (
	"os"
	"os/exec"
	"syscall"
)

// runDetached starts "/bin/sh -c script sh args…" in its own session, so it
// keeps running after the app quits. The helper scripts wait for the app's
// process to end, swap the files and start the new version.
func runDetached(script string, args ...string) error {
	cmd := exec.Command("/bin/sh", append([]string{"-c", script, "sh"}, args...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func ownPID() string { return itoa(os.Getpid()) }
