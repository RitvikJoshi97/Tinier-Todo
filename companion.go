package main

// The listener the iPhone and iPad app connects to: certificate, pairing,
// device tokens and HTTP handlers. See docs/companion-protocol.md.

import (
	"compress/gzip"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	companionDefaultPort = 3536
	pairingLifetime      = 2 * time.Minute
	pairingWait          = time.Minute
	companionMaxBody     = 8 << 20 // a copied board, from a paired device
	companionMaxPairBody = 4 << 10 // anyone nearby can send this one
	// A pairing lapses when unused this long, and in any case at this age.
	deviceIdleLifetime   = 30 * 24 * time.Hour
	deviceMaxLifetime    = 180 * 24 * time.Hour
	companionKeptResults = 2000
)

type companionSettings struct {
	Enabled bool `json:"enabled"`
	Port    int  `json:"port"`
}

type companionDevice struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	TokenHash string `json:"tokenHash"`
	CreatedAt string `json:"createdAt"`
	LastSeen  string `json:"lastSeen,omitempty"`
	// LastAway is when it last connected through a VPN address: proof that it
	// can reach this computer away from home.
	LastAway string `json:"lastAway,omitempty"`
}

type pairingRequest struct {
	ID         string `json:"id"`
	DeviceName string `json:"deviceName"`
	answer     chan bool
}

// expires is when this pairing stops working.
func (d companionDevice) expires() time.Time {
	created, _ := time.Parse(time.RFC3339, d.CreatedAt)
	used, err := time.Parse(time.RFC3339, d.LastSeen)
	if err != nil {
		used = created
	}
	idle, max := used.Add(deviceIdleLifetime), created.Add(deviceMaxLifetime)
	if idle.Before(max) {
		return idle
	}
	return max
}

// companion serves paired phones. Its files live in <data>/companion.
type companion struct {
	store   *Store
	dir     string
	changed func() // tells the UI that the status changed
	hosts   func() []string

	mu             sync.Mutex
	settings       companionSettings
	devices        []companionDevice
	secret         string
	secretExpires  time.Time
	pending        *pairingRequest
	server         *http.Server
	listenAddr     net.Addr
	certificateSum string
	startErr       string // why the listener isn't running, if it should be

	opsMu sync.Mutex // one batch of changes at a time
}

func newCompanion(store *Store, changed func()) (*companion, error) {
	c := &companion{
		store:    store,
		dir:      filepath.Join(store.Dir(), "companion"),
		changed:  changed,
		hosts:    companionHosts,
		settings: companionSettings{Port: companionDefaultPort},
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return nil, err
	}
	if err := readJSON(filepath.Join(c.dir, "settings.json"), &c.settings); err != nil {
		return nil, err
	}
	if err := readJSON(filepath.Join(c.dir, "devices.json"), &c.devices); err != nil {
		return nil, err
	}
	return c, nil
}

func randomToken(bytes int) string {
	b := make([]byte, bytes)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("no randomness: %v", err))
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// certificate loads this computer's certificate, making it the first time.
// Phones accept exactly this one, so it is never replaced on its own.
func (c *companion) certificate() (tls.Certificate, error) {
	certPath := filepath.Join(c.dir, "cert.pem")
	keyPath := filepath.Join(c.dir, "key.pem")
	if cert, err := tls.LoadX509KeyPair(certPath, keyPath); err == nil {
		return cert, nil
	} else if _, statErr := os.Stat(certPath); statErr == nil {
		return tls.Certificate{}, fmt.Errorf("the companion certificate is unreadable: %w", err)
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return tls.Certificate{}, err
	}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "Tinier Todo"},
		DNSNames:     []string{"tinier-todo.local"},
		NotBefore:    time.Now().Add(-24 * time.Hour),
		NotAfter:     time.Now().AddDate(10, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return tls.Certificate{}, err
	}
	if err := writeFileAtomic(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})); err != nil {
		return tls.Certificate{}, err
	}
	if err := writeFileAtomic(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})); err != nil {
		return tls.Certificate{}, err
	}
	return tls.LoadX509KeyPair(certPath, keyPath)
}

// ---------- listener ----------

func (c *companion) start(port int) error {
	cert, err := c.certificate()
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", fmt.Sprintf(":%d", port))
	if err != nil {
		err = fmt.Errorf("port %d is not available: %w", port, err)
		c.mu.Lock()
		c.startErr = err.Error()
		c.mu.Unlock()
		return err
	}
	server := &http.Server{
		Handler:           c.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       time.Minute,
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13},
	}
	sum := sha256.Sum256(cert.Certificate[0])

	c.mu.Lock()
	c.server, c.listenAddr, c.certificateSum = server, listener.Addr(), hex.EncodeToString(sum[:])
	c.startErr = ""
	c.mu.Unlock()

	go func() {
		if err := server.ServeTLS(listener, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("Companion listener stopped: %v", err)
		}
	}()
	return nil
}

func (c *companion) stop() {
	c.mu.Lock()
	server := c.server
	c.server, c.secret, c.startErr = nil, "", ""
	c.mu.Unlock()
	c.answerPairing("", false)
	if server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if server.Shutdown(ctx) != nil {
			_ = server.Close()
		}
	}
}

// setEnabled starts or stops the listener and remembers the choice.
func (c *companion) setEnabled(enabled bool, port int) error {
	if port < 1024 || port > 65535 {
		return errors.New("choose a port between 1024 and 65535")
	}
	c.stop()
	if enabled {
		if err := c.start(port); err != nil {
			return err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.settings = companionSettings{Enabled: enabled, Port: port}
	return writeJSONAtomic(filepath.Join(c.dir, "settings.json"), c.settings, false)
}

var vpnRange = netip.MustParsePrefix("100.64.0.0/10") // Tailscale and other VPNs

// nearbyAddress reports whether an address is on a private network or VPN.
func nearbyAddress(addr netip.Addr) bool {
	addr = addr.Unmap()
	return addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || vpnRange.Contains(addr)
}

func (c *companion) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/pair", c.handlePair)
	mux.HandleFunc("GET /v1/snapshot", c.authorised(c.handleSnapshot))
	mux.HandleFunc("POST /v1/ops", c.authorised(c.handleOps))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		remote, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !nearbyAddress(remote.Addr()) || r.Header.Get("Origin") != "" {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if v := r.Header.Get("X-Tinier-Protocol"); v != "" && v != strconv.Itoa(companionProtocol) {
			updateNeeded(w)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func updateNeeded(w http.ResponseWriter) {
	http.Error(w, "Update Tinier Todo on your computer and this device so their versions match. "+
		"Your changes are kept.", http.StatusUpgradeRequired)
}

func (c *companion) authorised(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		deviceID := ""
		if ok {
			remote, _ := netip.ParseAddrPort(r.RemoteAddr)
			deviceID = c.deviceFor(token, vpnRange.Contains(remote.Addr().Unmap()))
		}
		if deviceID == "" {
			http.Error(w, "This device isn't paired", http.StatusUnauthorized)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, companionMaxBody)
		next(w, r, deviceID)
	}
}

func (c *companion) deviceFor(token string, viaVPN bool) string {
	hash := []byte(hashToken(token))
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range c.devices {
		if subtle.ConstantTimeCompare(hash, []byte(c.devices[i].TokenHash)) != 1 {
			continue
		}
		if time.Now().After(c.devices[i].expires()) {
			return ""
		}
		// Saved at most once a minute: phones ask every few seconds.
		last, _ := time.Parse(time.RFC3339, c.devices[i].LastSeen)
		firstAway := viaVPN && c.devices[i].LastAway == ""
		if firstAway || time.Since(last) > time.Minute {
			c.devices[i].LastSeen = nowRFC3339()
			if viaVPN {
				c.devices[i].LastAway = c.devices[i].LastSeen
			}
			if err := c.saveDevices(); err != nil {
				log.Printf("Failed to save paired devices: %v", err)
			}
		}
		return c.devices[i].ID
	}
	return ""
}

func writeResponse(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

// ---------- pairing ----------

// pairingLink starts a pairing window and returns the link the QR code holds.
func (c *companion) pairingLink(name string, hosts []string) (string, time.Time, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.server == nil {
		return "", time.Time{}, errors.New("turn on the connection first")
	}
	c.secret = randomToken(16)
	c.secretExpires = time.Now().Add(pairingLifetime)
	data, err := json.Marshal(map[string]any{
		"v": companionProtocol, "name": name, "fp": c.certificateSum, "secret": c.secret,
		"port": c.listenAddr.(*net.TCPAddr).Port, "hosts": hosts,
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return "tinytodo://pair?d=" + base64.RawURLEncoding.EncodeToString(data), c.secretExpires, nil
}

func (c *companion) cancelPairing() {
	c.mu.Lock()
	c.secret = ""
	c.mu.Unlock()
	c.answerPairing("", false)
}

// answerPairing allows or refuses the waiting request. An empty id matches
// whatever is waiting.
func (c *companion) answerPairing(id string, allow bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending != nil && (id == "" || c.pending.ID == id) {
		c.pending.answer <- allow
		c.pending = nil
	}
}

func (c *companion) handlePair(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Secret     string `json:"secret"`
		DeviceName string `json:"deviceName"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, companionMaxPairBody)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	// Read to the end so the server notices if the phone gives up.
	_, _ = io.Copy(io.Discard, r.Body)

	c.mu.Lock()
	valid := c.secret != "" && time.Now().Before(c.secretExpires) &&
		subtle.ConstantTimeCompare([]byte(body.Secret), []byte(c.secret)) == 1
	if !valid {
		c.mu.Unlock()
		http.Error(w, "This code has expired. Show a new one on your computer.", http.StatusForbidden)
		return
	}
	c.secret = "" // works once
	name := []rune(strings.Join(strings.Fields(body.DeviceName), " "))
	if len(name) == 0 {
		name = []rune("Phone")
	}
	request := &pairingRequest{ID: randomToken(8), DeviceName: string(name[:min(len(name), 60)]), answer: make(chan bool, 1)}
	c.pending = request
	c.mu.Unlock()
	c.changed()

	allow := false
	select {
	case allow = <-request.answer:
	case <-r.Context().Done():
	case <-time.After(pairingWait):
	}

	c.mu.Lock()
	if c.pending == request {
		c.pending = nil
	}
	var deviceID, token string
	var err error
	if allow && r.Context().Err() == nil {
		deviceID, token = randomToken(8), randomToken(32)
		c.devices = slices.DeleteFunc(c.devices, func(d companionDevice) bool {
			return d.Name == request.DeviceName && time.Now().After(d.expires())
		})
		c.devices = append(c.devices, companionDevice{
			ID: deviceID, Name: request.DeviceName, TokenHash: hashToken(token), CreatedAt: nowRFC3339(),
		})
		err = c.saveDevices()
	}
	c.mu.Unlock()
	c.changed()

	switch {
	case err != nil:
		http.Error(w, "The computer couldn't save the pairing", http.StatusInternalServerError)
	case token == "":
		http.Error(w, "Pairing wasn't allowed on the computer", http.StatusForbidden)
	default:
		writeResponse(w, map[string]string{"deviceId": deviceID, "token": token})
	}
}

// saveDevices writes the paired devices. Callers hold c.mu.
func (c *companion) saveDevices() error {
	return writeJSONAtomic(filepath.Join(c.dir, "devices.json"), c.devices, false)
}

func (c *companion) revoke(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.devices = slices.DeleteFunc(c.devices, func(d companionDevice) bool { return d.ID == id })
	_ = os.Remove(c.resultsPath(id))
	return c.saveDevices()
}

// ---------- reading and writing ----------

func (c *companion) handleSnapshot(w http.ResponseWriter, r *http.Request, _ string) {
	snapshot, err := c.store.Snapshot()
	if err != nil {
		log.Printf("Companion snapshot: %v", err)
		http.Error(w, "The computer couldn't read your boards", http.StatusInternalServerError)
		return
	}
	snapshot.Hosts = c.hosts()
	if err := snapshot.setRevision(); err != nil {
		log.Printf("Companion snapshot: %v", err)
	}
	etag := `"` + snapshot.Revision + `"`
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	// Boards are repetitive text, which compresses well.
	if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		writeResponse(w, snapshot)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Encoding", "gzip")
	compressed := gzip.NewWriter(w)
	defer compressed.Close()
	_ = json.NewEncoder(compressed).Encode(snapshot)
}

func (c *companion) resultsPath(deviceID string) string {
	return filepath.Join(c.dir, "applied-"+deviceID+".json")
}

// handleOps applies changes in order. Answers are remembered per device, so a
// phone that didn't hear back can send the same changes again.
func (c *companion) handleOps(w http.ResponseWriter, r *http.Request, deviceID string) {
	var body struct {
		Ops []companionOp `json:"ops"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}

	// All or nothing: a newer phone app may send changes this one can't make.
	for _, op := range body.Ops {
		if !slices.Contains(knownOps, op.Type) {
			updateNeeded(w)
			return
		}
	}

	c.opsMu.Lock()
	defer c.opsMu.Unlock()

	var kept []companionResult
	if err := readJSON(c.resultsPath(deviceID), &kept); err != nil {
		log.Printf("Companion changes: %v", err)
		http.Error(w, "The computer couldn't read its record of changes", http.StatusInternalServerError)
		return
	}
	byID := map[string]companionResult{}
	for _, result := range kept {
		byID[result.ID] = result
	}
	createdTicket := func(opID string) (int64, bool) {
		result, ok := byID[opID]
		return result.TicketID, ok && result.TicketID != 0
	}

	results := []companionResult{}
	for _, op := range body.Ops {
		if op.ID == "" {
			results = append(results, companionResult{Status: opRejected, Error: "a change needs an id"})
			continue
		}
		result, seen := byID[op.ID]
		if !seen {
			result = c.store.applyOp(op, createdTicket)
			byID[op.ID] = result
			kept = append(kept, result)
			kept = kept[max(0, len(kept)-companionKeptResults):]
			if err := writeJSONAtomic(c.resultsPath(deviceID), kept, false); err != nil {
				log.Printf("Failed to record a change from a phone: %v", err)
			}
		}
		results = append(results, result)
	}
	writeResponse(w, map[string]any{"results": results})
}

// ---------- addresses ----------

// companionHosts lists the addresses a phone can try: private network and VPN
// IPv4 addresses, then the .local name, which survives an address change.
func companionHosts() []string {
	var private, vpn []string
	interfaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range interfaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, _ := iface.Addrs()
			for _, a := range addrs {
				prefix, err := netip.ParsePrefix(a.String())
				if err != nil || !prefix.Addr().Is4() {
					continue
				}
				switch addr := prefix.Addr(); {
				case addr.IsPrivate():
					private = append(private, addr.String())
				case vpnRange.Contains(addr):
					vpn = append(vpn, addr.String())
				}
			}
		}
	}
	hosts := append(private, vpn...)
	if name, err := os.Hostname(); err == nil && name != "" {
		hosts = append(hosts, localName(name))
	}
	return hosts
}

// localName is the multicast DNS name for a host name, which may carry a
// network's domain such as ".lan".
func localName(hostname string) string {
	label, _, _ := strings.Cut(hostname, ".")
	return strings.ToLower(label) + ".local"
}

func hasVPNAddress(hosts []string) bool {
	return slices.ContainsFunc(hosts, func(host string) bool {
		addr, err := netip.ParseAddr(host)
		return err == nil && vpnRange.Contains(addr)
	})
}

func computerName() string {
	name, err := os.Hostname()
	if err != nil || name == "" {
		return "My computer"
	}
	return strings.TrimSuffix(name, ".local")
}
