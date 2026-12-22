//go:build updatetest

package main

import (
	"log"
	"os"
	"time"
)

// Test-only build (`wails build -tags updatetest`), never released: lets an
// end-to-end test point the updater at a server on this machine and have the
// app install the update by itself, with no one clicking.
func init() {
	allowedDownloadHost = func(host string) bool { return isLoopbackHost(host) }
	if os.Getenv("TINIER_E2E_AUTOUPDATE") != "1" {
		return
	}
	updateTestHook = func(a *App) {
		time.Sleep(4 * time.Second)
		status, err := a.checkForUpdate(true, time.Now())
		log.Printf("e2e: check: %+v err=%v", status, err)
		if err != nil || !status.Available {
			return
		}
		if err := a.InstallUpdate(); err != nil {
			log.Printf("e2e: install refused: %v", err)
		}
	}
}
