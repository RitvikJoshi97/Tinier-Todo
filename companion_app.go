package main

// What the settings screen calls.

import (
	"encoding/base64"
	"errors"
	"log"
	"time"

	qrcode "github.com/skip2/go-qrcode"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

type CompanionDeviceInfo struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"createdAt"`
	LastSeen  string `json:"lastSeen"`
	LastAway  string `json:"lastAway"`
	ExpiresAt string `json:"expiresAt"`
}

type CompanionStatus struct {
	Enabled bool                  `json:"enabled"`
	Running bool                  `json:"running"`
	Port    int                   `json:"port"`
	Error   string                `json:"error"` // why it is on but not running
	Devices []CompanionDeviceInfo `json:"devices"`
	// Pending is a phone waiting to be allowed, or nil.
	Pending *pairingRequest `json:"pending"`
	// VPN says this computer has an address a phone could reach from away.
	VPN bool `json:"vpn"`
}

type CompanionPairing struct {
	Image     string `json:"image"` // the QR code as a data: URL
	Link      string `json:"link"`
	ExpiresAt string `json:"expiresAt"`
}

func (a *App) initializeCompanion() {
	c, err := newCompanion(a.store, func() { runtime.EventsEmit(a.ctx, "companionChanged") })
	if err != nil {
		log.Printf("Cannot set up the phone connection: %v", err)
		return
	}
	a.companion = c
	if c.settings.Enabled {
		if err := c.start(c.settings.Port); err != nil {
			log.Printf("Cannot start the phone connection: %v", err)
		}
	}
}

var errNoCompanion = errors.New("the phone connection couldn't be set up; see the log")

func (a *App) GetCompanionStatus() (CompanionStatus, error) {
	c := a.companion
	if c == nil {
		return CompanionStatus{}, errNoCompanion
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	status := CompanionStatus{
		Enabled: c.settings.Enabled, Running: c.server != nil, Port: c.settings.Port, Error: c.startErr,
		Devices: []CompanionDeviceInfo{}, Pending: c.pending, VPN: hasVPNAddress(c.hosts()),
	}
	for _, d := range c.devices {
		status.Devices = append(status.Devices, CompanionDeviceInfo{ID: d.ID, Name: d.Name, CreatedAt: d.CreatedAt, LastSeen: d.LastSeen, LastAway: d.LastAway,
			ExpiresAt: d.expires().UTC().Format(time.RFC3339)})
	}
	return status, nil
}

func (a *App) SetCompanionEnabled(enabled bool, port int) (CompanionStatus, error) {
	if a.companion == nil {
		return CompanionStatus{}, errNoCompanion
	}
	if err := a.companion.setEnabled(enabled, port); err != nil {
		return CompanionStatus{}, err
	}
	return a.GetCompanionStatus()
}

func (a *App) StartCompanionPairing() (CompanionPairing, error) {
	if a.companion == nil {
		return CompanionPairing{}, errNoCompanion
	}
	link, expires, err := a.companion.pairingLink(computerName(), companionHosts())
	if err != nil {
		return CompanionPairing{}, err
	}
	png, err := qrcode.Encode(link, qrcode.Medium, 512)
	if err != nil {
		return CompanionPairing{}, err
	}
	return CompanionPairing{
		Image:     "data:image/png;base64," + base64.StdEncoding.EncodeToString(png),
		Link:      link,
		ExpiresAt: expires.UTC().Format(time.RFC3339),
	}, nil
}

func (a *App) CancelCompanionPairing() {
	if a.companion != nil {
		a.companion.cancelPairing()
	}
}

func (a *App) AnswerCompanionPairing(id string, allow bool) {
	if a.companion != nil && id != "" {
		a.companion.answerPairing(id, allow)
	}
}

func (a *App) RevokeCompanionDevice(id string) (CompanionStatus, error) {
	if a.companion == nil {
		return CompanionStatus{}, errNoCompanion
	}
	if err := a.companion.revoke(id); err != nil {
		return CompanionStatus{}, err
	}
	return a.GetCompanionStatus()
}
