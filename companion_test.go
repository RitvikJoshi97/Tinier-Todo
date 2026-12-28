package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

type testPhone struct {
	t      *testing.T
	base   string
	token  string
	client *http.Client
}

// startCompanion runs a listener on a free port over a temporary data folder.
func startCompanion(t *testing.T) (*companion, *Store) {
	t.Helper()
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c, err := newCompanion(store, func() {})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.start(0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.stop)
	return c, store
}

type pairingData struct {
	V      int      `json:"v"`
	Fp     string   `json:"fp"`
	Secret string   `json:"secret"`
	Port   int      `json:"port"`
	Hosts  []string `json:"hosts"`
}

func readLink(t *testing.T, link string) pairingData {
	t.Helper()
	parsed, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(parsed.Query().Get("d"))
	if err != nil {
		t.Fatal(err)
	}
	var data pairingData
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	return data
}

// newPhone trusts only the certificate named in the pairing link.
func newPhone(t *testing.T, data pairingData) *testPhone {
	config := &tls.Config{InsecureSkipVerify: true, VerifyConnection: func(state tls.ConnectionState) error {
		sum := sha256.Sum256(state.PeerCertificates[0].Raw)
		if hex.EncodeToString(sum[:]) != data.Fp {
			return fmt.Errorf("wrong certificate")
		}
		return nil
	}}
	return &testPhone{t: t, base: fmt.Sprintf("https://127.0.0.1:%d", data.Port),
		client: &http.Client{Transport: &http.Transport{TLSClientConfig: config}, Timeout: 5 * time.Second}}
}

func (p *testPhone) do(method, path string, body, out any, headers ...string) int {
	p.t.Helper()
	var reader io.Reader
	if body != nil {
		data, _ := json.Marshal(body)
		reader = bytes.NewReader(data)
	}
	request, _ := http.NewRequest(method, p.base+path, reader)
	if p.token != "" {
		request.Header.Set("Authorization", "Bearer "+p.token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	response, err := p.client.Do(request)
	if err != nil {
		p.t.Fatal(err)
	}
	defer response.Body.Close()
	if out != nil && response.StatusCode == http.StatusOK {
		if err := json.NewDecoder(response.Body).Decode(out); err != nil {
			p.t.Fatal(err)
		}
	}
	return response.StatusCode
}

func answerWhenAsked(c *companion, allow bool) {
	go func() {
		for i := 0; i < 500; i++ {
			c.mu.Lock()
			pending := c.pending
			c.mu.Unlock()
			if pending != nil {
				c.answerPairing(pending.ID, allow)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
}

func pairPhone(t *testing.T, c *companion) (*testPhone, string) {
	t.Helper()
	link, _, err := c.pairingLink("Test", []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	data := readLink(t, link)
	phone := newPhone(t, data)
	answerWhenAsked(c, true)
	var paired struct{ DeviceID, Token string }
	if code := phone.do("POST", "/v1/pair", map[string]string{"secret": data.Secret, "deviceName": "Test phone"}, &paired); code != 200 {
		t.Fatalf("pairing: status %d", code)
	}
	phone.token = paired.Token
	return phone, paired.DeviceID
}

func (p *testPhone) send(ops ...companionOp) []companionResult {
	p.t.Helper()
	var out struct{ Results []companionResult }
	if code := p.do("POST", "/v1/ops", map[string]any{"ops": ops}, &out); code != 200 {
		p.t.Fatalf("ops: status %d", code)
	}
	return out.Results
}

func TestCompanionPairing(t *testing.T) {
	c, store := startCompanion(t)

	link, _, _ := c.pairingLink("Test", nil)
	data := readLink(t, link)
	phone := newPhone(t, data)
	body := map[string]string{"secret": data.Secret, "deviceName": "Phone"}

	if code := phone.do("GET", "/v1/snapshot", nil, nil); code != 401 {
		t.Fatalf("unpaired read: %d", code)
	}
	if code := phone.do("POST", "/v1/pair", map[string]string{"secret": "guess"}, nil); code != 403 {
		t.Fatalf("wrong secret: %d", code)
	}
	answerWhenAsked(c, false)
	if code := phone.do("POST", "/v1/pair", body, nil); code != 403 {
		t.Fatalf("refused pairing: %d", code)
	}
	if code := phone.do("POST", "/v1/pair", body, nil); code != 403 {
		t.Fatalf("a secret must work once: %d", code)
	}

	paired, id := pairPhone(t, c)
	if code := paired.do("GET", "/v1/snapshot", nil, nil); code != 200 {
		t.Fatalf("paired read: %d", code)
	}
	if code := paired.do("GET", "/v1/snapshot", nil, nil, "Origin", "https://example.com"); code != 403 {
		t.Fatalf("a web page: %d", code)
	}

	// The pairing and the certificate survive a restart.
	again, err := newCompanion(store, func() {})
	if err != nil {
		t.Fatal(err)
	}
	if again.deviceFor(paired.token, false) != id {
		t.Fatal("the pairing was not saved")
	}
	first, _ := c.certificate()
	second, _ := again.certificate()
	if !bytes.Equal(first.Certificate[0], second.Certificate[0]) {
		t.Fatal("the certificate changed")
	}

	if err := c.revoke(id); err != nil {
		t.Fatal(err)
	}
	if code := paired.do("GET", "/v1/snapshot", nil, nil); code != 401 {
		t.Fatalf("revoked read: %d", code)
	}
}

func TestCompanionSync(t *testing.T) {
	c, store := startCompanion(t)
	phone, _ := pairPhone(t, c)

	// A ticket made offline, then changed before the phone knew its id.
	create := companionOp{ID: "1", Type: "createTicket", BoardID: defaultBoardID, Fields: map[string]string{"name": "Milk"}}
	comment := companionOp{ID: "2", Type: "addComment", BoardID: defaultBoardID, CreatedBy: "1", Text: "two litres"}
	results := phone.send(create, comment)
	if results[0].Status != opApplied || results[1].Status != opApplied {
		t.Fatalf("results: %+v", results)
	}
	id := results[0].TicketID

	// Sending again changes nothing.
	phone.send(create, comment)
	tickets, _ := store.Tickets(defaultBoardID)
	if len(tickets) != 1 || len(tickets[0].Comments) != 1 {
		t.Fatalf("a retry was applied twice: %+v", tickets)
	}

	var snapshot companionSnapshot
	phone.do("GET", "/v1/snapshot", nil, &snapshot)
	if code := phone.do("GET", "/v1/snapshot", nil, nil, "If-None-Match", `"`+snapshot.Revision+`"`); code != 304 {
		t.Fatalf("unchanged: %d", code)
	}

	// The computer renames; the phone, not knowing, renames and sets a project.
	name := "Oat milk"
	if _, err := store.PatchTicket(defaultBoardID, id, TicketPatch{Name: &name}); err != nil {
		t.Fatal(err)
	}
	result := phone.send(companionOp{ID: "3", Type: "updateTicket", BoardID: defaultBoardID, TicketID: id,
		Fields: map[string]string{"name": "Soy milk", "project": "Home"},
		Base:   map[string]string{"name": "Milk", "project": ""}})[0]
	if result.Status != opConflict || len(result.Conflicts) != 1 || result.Conflicts[0].Theirs != "Oat milk" {
		t.Fatalf("conflict: %+v", result)
	}
	tickets, _ = store.Tickets(defaultBoardID)
	if tickets[0].Name != "Oat milk" || tickets[0].Project != "Home" {
		t.Fatalf("merge: %+v", tickets[0])
	}

	if got := phone.send(companionOp{ID: "4", Type: "updateTicket", BoardID: defaultBoardID, TicketID: id,
		Fields: map[string]string{"name": " "}, Base: map[string]string{"name": "Oat milk"}})[0]; got.Status != opRejected {
		t.Fatalf("empty name: %+v", got)
	}

	// Moved to another board on the computer: the change follows it.
	board, _ := store.CreateBoard("Work")
	if _, err := store.MoveTicketToBoard(defaultBoardID, id, board.ID); err != nil {
		t.Fatal(err)
	}
	got := phone.send(companionOp{ID: "5", Type: "moveTicket", BoardID: defaultBoardID, TicketID: id, Status: "done"})[0]
	if got.Status != opApplied || got.BoardID != board.ID {
		t.Fatalf("moved ticket: %+v", got)
	}

	// Deleted on the computer: an edit is reported, not applied.
	if err := store.DeleteTicket(board.ID, id); err != nil {
		t.Fatal(err)
	}
	got = phone.send(companionOp{ID: "6", Type: "addComment", BoardID: board.ID, TicketID: id, Text: "late"})[0]
	if got.Status != opConflict || got.Conflicts[0].Field != "deleted" {
		t.Fatalf("deleted ticket: %+v", got)
	}
}

// Changes from a phone must not throw away what is being typed on the computer.
func TestCompanionKeepsDesktopDrafts(t *testing.T) {
	c, store := startCompanion(t)
	phone, _ := pairPhone(t, c)
	ticket, _ := store.CreateTicket(defaultBoardID, TicketFields{Name: "A"})
	keys := []string{draftKey("new", defaultBoardID, 0), draftKey("comment", defaultBoardID, ticket.ID), draftKey("edit", defaultBoardID, ticket.ID)}
	for _, key := range keys {
		if err := store.SaveDraft(key, map[string]string{"text": "unsaved"}); err != nil {
			t.Fatal(err)
		}
	}
	phone.send(
		companionOp{ID: "1", Type: "createTicket", BoardID: defaultBoardID, Fields: map[string]string{"name": "B"}},
		companionOp{ID: "2", Type: "addComment", BoardID: defaultBoardID, TicketID: ticket.ID, Text: "hi"},
		companionOp{ID: "3", Type: "deleteTicket", BoardID: defaultBoardID, TicketID: ticket.ID},
	)
	if left, _ := store.DraftKeys(); len(left) != len(keys) {
		t.Fatalf("drafts left: %v", left)
	}
}

func TestNearbyAddress(t *testing.T) {
	for address, want := range map[string]bool{
		"192.168.1.5": true, "10.0.0.2": true, "100.101.1.1": true, "127.0.0.1": true,
		"8.8.8.8": false, "100.128.0.1": false,
	} {
		if got := nearbyAddress(netip.MustParseAddr(address)); got != want {
			t.Errorf("%s: %v", address, got)
		}
	}
}

// A throwaway server for working on the iOS app, with sample data, that allows
// every pairing request:
//
//	TT_DEV_SERVER=/tmp/link.txt go test -run TestCompanionDevServer -timeout 0
func TestCompanionDevServer(t *testing.T) {
	linkFile := os.Getenv("TT_DEV_SERVER")
	if linkFile == "" {
		t.Skip("set TT_DEV_SERVER to a file for the pairing link")
	}
	c, store := startCompanion(t)
	for _, fields := range []TicketFields{
		{Name: "Book flights", Project: "Travel", Deadline: time.Now().Format("2006-01-02"), Description: "**Window** seat"},
		{Name: "Draft the proposal", Project: "Work", Status: "inprogress"},
		{Name: "Water the plants", Project: "Home", Status: "done"},
	} {
		if _, err := store.CreateTicket("", fields); err != nil {
			t.Fatal(err)
		}
	}
	for {
		c.mu.Lock()
		idle := c.secret == "" || time.Now().After(c.secretExpires)
		pending := c.pending
		c.mu.Unlock()
		if pending != nil {
			c.answerPairing(pending.ID, true)
		} else if idle {
			link, _, err := c.pairingLink("Dev computer", []string{"127.0.0.1"})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(linkFile, []byte(link), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func TestCompanionSendsCurrentAddresses(t *testing.T) {
	c, _ := startCompanion(t)
	hosts := []string{"192.168.1.2"}
	c.hosts = func() []string { return hosts }
	phone, _ := pairPhone(t, c)
	var before, after companionSnapshot
	phone.do("GET", "/v1/snapshot", nil, &before)
	hosts = append(hosts, "100.101.1.1") // a VPN was turned on
	phone.do("GET", "/v1/snapshot", nil, &after, "If-None-Match", `"`+before.Revision+`"`)
	if len(after.Hosts) != 2 || !hasVPNAddress(after.Hosts) {
		t.Fatalf("addresses: %v", after.Hosts)
	}
}

func TestCompanionImportsAPhoneBoard(t *testing.T) {
	c, store := startCompanion(t)
	phone, _ := pairPhone(t, c)
	board := &companionBoard{
		Board:   Board{ID: "x", Name: "Default", Columns: []Column{{ID: "a", Name: "Now"}, {ID: "b", Name: "Later"}}},
		Tickets: []Ticket{{ID: -1, Name: "Eggs", Status: "b", Link: "not a link", Comments: []Comment{{ID: 1, Text: "six"}}}},
	}
	op := companionOp{ID: "1", Type: "importBoard", Board: board}
	result := phone.send(op)[0]
	phone.send(op)
	if result.Status != opApplied {
		t.Fatalf("import: %+v", result)
	}
	state, _ := store.Boards()
	if len(state.Boards) != 2 || state.Boards[1].Name != "Default 2" {
		t.Fatalf("boards: %+v", state.Boards)
	}
	tickets, _ := store.Tickets(result.BoardID)
	if len(tickets) != 1 || tickets[0].Status != state.Boards[1].Columns[1].ID || tickets[0].ID <= 0 ||
		len(tickets[0].Comments) != 1 || tickets[0].Description != "not a link" {
		t.Fatalf("tickets: %+v", tickets)
	}
}

func TestCompanionPairingExpires(t *testing.T) {
	c, _ := startCompanion(t)
	phone, _ := pairPhone(t, c)
	for _, age := range []struct{ created, seen time.Duration }{
		{31 * 24 * time.Hour, 31 * 24 * time.Hour}, // unused
		{181 * 24 * time.Hour, time.Hour},          // old, though in use
	} {
		c.mu.Lock()
		c.devices[0].CreatedAt = time.Now().Add(-age.created).UTC().Format(time.RFC3339)
		c.devices[0].LastSeen = time.Now().Add(-age.seen).UTC().Format(time.RFC3339)
		c.mu.Unlock()
		if code := phone.do("GET", "/v1/snapshot", nil, nil); code != 401 {
			t.Fatalf("%+v: %d", age, code)
		}
	}
}

func TestCompanionRefusesWhatItCannotHandle(t *testing.T) {
	c, store := startCompanion(t)
	link, _, _ := c.pairingLink("Test", nil)
	stranger := newPhone(t, readLink(t, link))
	big := map[string]string{"secret": strings.Repeat("x", 8<<10)}
	if code := stranger.do("POST", "/v1/pair", big, nil); code != 400 {
		t.Fatalf("large pairing request: %d", code)
	}
	phone, _ := pairPhone(t, c)
	if code := phone.do("GET", "/v1/snapshot", nil, nil, "X-Tinier-Protocol", "2"); code != 426 {
		t.Fatalf("newer phone: %d", code)
	}
	ops := []companionOp{
		{ID: "1", Type: "createTicket", BoardID: defaultBoardID, Fields: map[string]string{"name": "A"}},
		{ID: "2", Type: "somethingNew"},
	}
	if code := phone.do("POST", "/v1/ops", map[string]any{"ops": ops}, nil); code != 426 {
		t.Fatalf("unknown change: %d", code)
	}
	if tickets, _ := store.Tickets(""); len(tickets) != 0 {
		t.Fatal("part of a refused request was applied")
	}
}

// The computer stops after saving a change but before recording it.
func TestCompanionReplayAfterLostRecord(t *testing.T) {
	c, store := startCompanion(t)
	phone, id := pairPhone(t, c)
	ticket, _ := store.CreateTicket("", TicketFields{Name: "A"})
	ops := []companionOp{
		{ID: "n1", Type: "createTicket", BoardID: defaultBoardID, Fields: map[string]string{"name": "B"}},
		{ID: "n2", Type: "addComment", BoardID: defaultBoardID, TicketID: ticket.ID, Text: "hi"},
		{ID: "n3", Type: "createBoard", Name: "Work"},
		{ID: "n4", Type: "importBoard", Board: &companionBoard{
			Board:   Board{Name: "Trip", Columns: []Column{{ID: "a", Name: "Now"}}},
			Tickets: []Ticket{{Name: "C", Status: "a"}},
		}},
	}
	phone.send(ops...)
	if err := os.Remove(c.resultsPath(id)); err != nil {
		t.Fatal(err)
	}
	for _, result := range phone.send(ops...) {
		if result.Status != opApplied {
			t.Fatalf("replay: %+v", result)
		}
	}
	state, _ := store.Boards()
	tickets, _ := store.Tickets(defaultBoardID)
	trip, _ := store.Tickets("Trip")
	if len(state.Boards) != 3 || len(tickets) != 2 || len(tickets[0].Comments) != 1 || len(trip) != 1 {
		t.Fatalf("duplicated: %d boards, %+v", len(state.Boards), tickets)
	}
}

// A later change is compared with what the computer stored, not the raw text.
func TestCompanionComparesAsStored(t *testing.T) {
	c, store := startCompanion(t)
	phone, _ := pairPhone(t, c)
	results := phone.send(
		companionOp{ID: "1", Type: "createTicket", BoardID: defaultBoardID, Fields: map[string]string{"name": "Call mom ", "link": "example.com"}},
		companionOp{ID: "2", Type: "updateTicket", BoardID: defaultBoardID, CreatedBy: "1",
			Fields: map[string]string{"name": "Call dad", "link": "example.org"},
			Base:   map[string]string{"name": "Call mom ", "link": "example.com"}},
	)
	tickets, _ := store.Tickets(defaultBoardID)
	if results[1].Status != opApplied || tickets[0].Name != "Call dad" || !strings.Contains(tickets[0].Link, "example.org") {
		t.Fatalf("results: %+v, ticket: %+v", results, tickets[0])
	}
}

// A column removed on the computer must not take the rest of a change with it.
func TestCompanionColumnRemoved(t *testing.T) {
	c, store := startCompanion(t)
	phone, _ := pairPhone(t, c)
	created := phone.send(companionOp{ID: "1", Type: "createTicket", BoardID: defaultBoardID,
		Fields: map[string]string{"name": "A", "status": "gone"}})[0]
	if created.Status != opApplied {
		t.Fatalf("create: %+v", created)
	}
	updated := phone.send(companionOp{ID: "2", Type: "updateTicket", BoardID: defaultBoardID, TicketID: created.TicketID,
		Fields: map[string]string{"name": "B", "status": "gone"}, Base: map[string]string{"name": "A", "status": "todo"}})[0]
	tickets, _ := store.Tickets(defaultBoardID)
	if updated.Status != opConflict || len(updated.Conflicts) != 1 || updated.Conflicts[0].Field != "status" || tickets[0].Name != "B" {
		t.Fatalf("update: %+v, ticket: %+v", updated, tickets[0])
	}
}

// Changes queued on the phone while its board is being copied still find it.
func TestCompanionImportKeepsIDsAndLongNames(t *testing.T) {
	c, store := startCompanion(t)
	phone, _ := pairPhone(t, c)
	long := strings.Repeat("n", 60)
	if _, err := store.CreateBoard(long); err != nil {
		t.Fatal(err)
	}
	result := phone.send(companionOp{ID: "1", Type: "importBoard", Board: &companionBoard{
		Board:   Board{ID: "x", Name: long, Columns: []Column{{ID: "a", Name: "Now"}}},
		Tickets: []Ticket{{ID: 1700000000000, Name: "Eggs", Status: "a"}},
	}})[0]
	if result.Status != opApplied {
		t.Fatalf("import: %+v", result)
	}
	comment := phone.send(companionOp{ID: "2", Type: "addComment", BoardID: result.BoardID, TicketID: 1700000000000, Text: "six"})[0]
	if comment.Status != opApplied {
		t.Fatalf("queued change: %+v", comment)
	}
}

func TestCompanionMoveKeepsDesktopDrafts(t *testing.T) {
	c, store := startCompanion(t)
	phone, _ := pairPhone(t, c)
	ticket, _ := store.CreateTicket(defaultBoardID, TicketFields{Name: "A"})
	board, _ := store.CreateBoard("Work")
	if err := store.SaveDraft(draftKey("comment", defaultBoardID, ticket.ID), map[string]string{"text": "unsaved"}); err != nil {
		t.Fatal(err)
	}
	phone.send(companionOp{ID: "1", Type: "moveToBoard", BoardID: defaultBoardID, TicketID: ticket.ID, ToBoardID: board.ID})
	draft, err := store.GetDraft(draftKey("comment", board.ID, ticket.ID))
	if err != nil || draft == nil || draft.Fields["text"] != "unsaved" {
		t.Fatalf("draft: %+v %v", draft, err)
	}
}

func TestCompanionReportsStartFailure(t *testing.T) {
	c, _ := startCompanion(t)
	other, _ := startCompanion(t)
	port := other.listenAddr.(*net.TCPAddr).Port
	c.stop()
	if err := c.start(port); err == nil || c.startErr == "" {
		t.Fatalf("start on a used port: %v %q", err, c.startErr)
	}
}

func TestLocalName(t *testing.T) {
	for name, want := range map[string]string{"MBP.local": "mbp.local", "mbp.lan": "mbp.local", "mbp": "mbp.local"} {
		if got := localName(name); got != want {
			t.Errorf("localName(%q) = %q, want %q", name, got, want)
		}
	}
}
