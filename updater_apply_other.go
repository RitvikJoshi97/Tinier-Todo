//go:build !darwin && !linux && !windows

package main

import "errors"

func updateAssetName() string    { return "" }
func updateChecksumName() string { return "" }

func inPlaceUpdateSupported() (bool, string) {
	return false, "Updating in the app isn't supported on this system. Download the update instead."
}

func applyUpdate(string, string, func()) error {
	return errors.New("updating in the app isn't supported on this system")
}
