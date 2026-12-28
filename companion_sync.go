package main

// Reading and writing for the iPhone and iPad app. See
// docs/companion-protocol.md.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const companionProtocol = 1

type companionBoard struct {
	Board
	Tickets []Ticket `json:"tickets"`
	Deleted []Ticket `json:"deleted"`
}

type companionSnapshot struct {
	Protocol      int              `json:"protocol"`
	Revision      string           `json:"revision"`
	ActiveBoardID string           `json:"activeBoardId"`
	Boards        []companionBoard `json:"boards"`
	// Hosts are the addresses the computer has now, so a phone learns of a
	// VPN set up after pairing.
	Hosts []string `json:"hosts,omitempty"`
}

// setRevision names the snapshot's contents, for "has anything changed?".
func (s *companionSnapshot) setRevision() error {
	s.Revision = ""
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	s.Revision = hex.EncodeToString(sum[:16])
	return nil
}

// Snapshot reads every board at one moment.
func (s *Store) Snapshot() (companionSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	snapshot := companionSnapshot{Protocol: companionProtocol, Boards: []companionBoard{}}
	state, err := s.readBoards()
	if err != nil {
		return snapshot, err
	}
	snapshot.ActiveBoardID = state.ActiveBoardID
	for _, board := range state.Boards {
		tickets, _, err := s.readBoardTickets(board.ID, s.ticketsPath(board.ID))
		if err != nil {
			return snapshot, err
		}
		deleted, _, err := s.readBoardTickets(board.ID, s.deletedPath(board.ID))
		if err != nil {
			return snapshot, err
		}
		snapshot.Boards = append(snapshot.Boards, companionBoard{Board: board, Tickets: tickets, Deleted: deleted})
	}
	return snapshot, snapshot.setRevision()
}

// companionOp is one change made on a phone.
type companionOp struct {
	ID        string            `json:"id"`
	Type      string            `json:"type"`
	BoardID   string            `json:"boardId,omitempty"`
	TicketID  int64             `json:"ticketId,omitempty"`
	CreatedBy string            `json:"createdBy,omitempty"`
	Fields    map[string]string `json:"fields,omitempty"`
	Base      map[string]string `json:"base,omitempty"`
	Status    string            `json:"status,omitempty"`
	BeforeID  int64             `json:"beforeId,omitempty"`
	ToBoardID string            `json:"toBoardId,omitempty"`
	CommentID int64             `json:"commentId,omitempty"`
	Text      string            `json:"text,omitempty"`
	BaseText  string            `json:"baseText,omitempty"`
	CreatedAt string            `json:"createdAt,omitempty"`
	Name      string            `json:"name,omitempty"`
	Columns   []Column          `json:"columns,omitempty"`
	Board     *companionBoard   `json:"board,omitempty"`
}

type companionConflict struct {
	Field  string `json:"field"`
	Mine   string `json:"mine"`
	Theirs string `json:"theirs"`
}

const (
	opApplied  = "applied"
	opConflict = "conflict"
	opRejected = "rejected"
)

type companionResult struct {
	ID        string              `json:"id"`
	Status    string              `json:"status"`
	BoardID   string              `json:"boardId,omitempty"`
	TicketID  int64               `json:"ticketId,omitempty"`
	Conflicts []companionConflict `json:"conflicts,omitempty"`
	Error     string              `json:"error,omitempty"`
}

var errTicketDeleted = errors.New("the ticket was deleted on the computer")

// locate finds the board that holds a ticket, starting with the one the phone
// named, since it may have been moved on the computer. deleted says the
// ticket is in that board's deleted list.
func (s *Store) locate(boardID string, id int64) (board string, deleted bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.readBoards()
	if err != nil {
		return "", false, err
	}
	ids := []string{}
	if _, ok := findBoard(state, boardID); ok {
		ids = append(ids, boardID)
	}
	for _, b := range state.Boards {
		if b.ID != boardID {
			ids = append(ids, b.ID)
		}
	}
	for _, inDeleted := range []bool{false, true} {
		for _, b := range ids {
			path := s.ticketsPath(b)
			if inDeleted {
				path = s.deletedPath(b)
			}
			tickets, err := readTickets(path)
			if err != nil {
				return "", false, err
			}
			if findTicket(tickets, id) != -1 {
				return b, inDeleted, nil
			}
		}
	}
	return "", false, fmt.Errorf("ticket %d not found", id)
}

// applyOp makes one change. It never touches the drafts of the desktop app.
// createdTicket looks up the ticket an earlier createTicket op made.
func (s *Store) applyOp(op companionOp, createdTicket func(string) (int64, bool)) companionResult {
	result := companionResult{ID: op.ID, Status: opApplied, BoardID: op.BoardID, TicketID: op.TicketID}
	reject := func(err error) companionResult {
		result.Status, result.Error = opRejected, err.Error()
		return result
	}
	conflict := func(c ...companionConflict) companionResult {
		result.Status, result.Conflicts = opConflict, c
		return result
	}
	done := func(err error) companionResult {
		if err != nil {
			return reject(err)
		}
		return result
	}

	switch op.Type {
	case "createBoard":
		if board, ok := s.boardFrom(op.ID); ok {
			result.BoardID = board.ID
			return result
		}
		board, err := s.CreateBoardWithColumns(op.Name, op.Columns)
		result.BoardID = board.ID
		if err == nil {
			err = s.markBoard(board.ID, op.ID)
		}
		return done(err)
	case "importBoard":
		if op.Board == nil {
			return reject(errors.New("there is no board to copy"))
		}
		id, err := s.importPhoneBoard(*op.Board, op.ID)
		result.BoardID = id
		return done(err)
	case "renameBoard":
		return done(s.RenameBoard(op.BoardID, op.Name))
	case "deleteBoard":
		return done(s.DeleteBoard(op.BoardID))
	case "setColumns":
		_, err := s.SetBoardColumns(op.BoardID, op.Columns)
		return done(err)
	case "createTicket":
		fields, err := validateFields(TicketFields{
			Name: op.Fields["name"], Description: op.Fields["description"], Project: op.Fields["project"],
			Link: op.Fields["link"], Deadline: op.Fields["deadline"], Status: op.Fields["status"],
		})
		if err != nil {
			return reject(err)
		}
		// Made already, if the computer stopped before recording it.
		if board, id, ok := s.ticketFrom(op.ID); ok {
			result.BoardID, result.TicketID = board, id
			return result
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if result.BoardID, err = s.resolveBoard(op.BoardID); err != nil {
			return reject(err)
		}
		// Its column may have been removed here since: use the first one.
		columns, err := s.columnsFor(result.BoardID)
		if err != nil {
			return reject(err)
		}
		if _, found := resolveStatus(columns, fields.Status); !found {
			fields.Status = ""
		}
		ticket, err := s.createTicket(result.BoardID, fields, op.ID)
		result.TicketID = ticket.ID
		return done(err)
	}

	// Everything else changes an existing ticket.
	if op.CreatedBy != "" {
		id, ok := createdTicket(op.CreatedBy)
		if !ok {
			return reject(errors.New("the ticket this change belongs to was never created"))
		}
		result.TicketID = id
	}
	id := result.TicketID
	board, deleted, err := s.locate(op.BoardID, id)
	if err != nil {
		return reject(err)
	}
	result.BoardID = board

	switch op.Type {
	case "deleteTicket":
		if deleted {
			return result
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		return done(s.deleteTicket(board, id))
	case "restoreTicket":
		if !deleted {
			return result
		}
		ticket, err := s.RestoreTicket(board, id)
		result.TicketID = ticket.ID
		return done(err)
	}
	if deleted {
		return conflict(companionConflict{Field: "deleted", Theirs: errTicketDeleted.Error()})
	}

	switch op.Type {
	case "moveTicket":
		_, err := s.PlaceTicket(board, id, op.Status, op.BeforeID)
		if err != nil && op.BeforeID != 0 {
			// The neighbour has moved or gone: put it at the bottom.
			_, err = s.PlaceTicket(board, id, op.Status, 0)
		}
		return done(err)
	case "moveToBoard":
		if board == op.ToBoardID {
			return result
		}
		ticket, err := s.moveKeepingDrafts(board, id, op.ToBoardID)
		result.BoardID, result.TicketID = op.ToBoardID, ticket.ID
		return done(err)
	}

	var conflicts []companionConflict
	_, err = s.patchTicket(board, id, func(ticket *Ticket, columns []Column) error {
		switch op.Type {
		case "updateTicket":
			var err error
			conflicts, err = mergeFields(ticket, columns, op.Fields, op.Base)
			return err
		case "addComment":
			if strings.TrimSpace(op.Text) == "" {
				return errors.New("comment cannot be empty")
			}
			// When it was written on the phone, not when it arrived.
			written, err := time.Parse(time.RFC3339, op.CreatedAt)
			if err != nil {
				written = time.Now()
			}
			if slices.ContainsFunc(ticket.Comments, func(c Comment) bool { return c.Origin == op.ID }) {
				return nil
			}
			ticket.Comments = append(ticket.Comments, Comment{
				Origin:    op.ID,
				ID:        nextCommentID(ticket.Comments),
				Text:      op.Text,
				Timestamp: written.Local().Format("Jan 2, 2006, 3:04 PM"),
			})
			return nil
		case "editComment", "deleteComment":
			if op.Type == "editComment" && strings.TrimSpace(op.Text) == "" {
				return errors.New("comment cannot be empty")
			}
			for i, comment := range ticket.Comments {
				if comment.ID != op.CommentID {
					continue
				}
				if op.Type == "editComment" && comment.Text == op.Text {
					return nil
				}
				if comment.Text != op.BaseText {
					conflicts = []companionConflict{{Field: "comment", Mine: op.Text, Theirs: comment.Text}}
					return nil
				}
				if op.Type == "deleteComment" {
					ticket.Comments = append(ticket.Comments[:i], ticket.Comments[i+1:]...)
				} else {
					ticket.Comments[i].Text = op.Text
					ticket.Comments[i].EditedAt = nowRFC3339()
				}
				return nil
			}
			if op.Type == "editComment" {
				conflicts = []companionConflict{{Field: "comment", Mine: op.Text}}
			}
			return nil
		}
		return fmt.Errorf("unknown change %q", op.Type)
	})
	if err != nil {
		return reject(err)
	}
	if len(conflicts) > 0 {
		return conflict(conflicts...)
	}
	return result
}

// mergeFields applies each changed field whose value on the computer is still
// the one the phone started from, and reports the others.
func mergeFields(ticket *Ticket, columns []Column, changes, base map[string]string) ([]companionConflict, error) {
	fields := fieldsOf(*ticket)
	targets := []struct {
		name   string
		target *string
	}{
		{"name", &fields.Name}, {"description", &fields.Description}, {"project", &fields.Project},
		{"link", &fields.Link}, {"deadline", &fields.Deadline}, {"status", &fields.Status},
	}
	var conflicts []companionConflict
	for _, t := range targets {
		value, changed := changes[t.name]
		if !changed {
			continue
		}
		// Compare as stored: the phone's text may not be trimmed or completed yet.
		value = normalizeField(t.name, value)
		if value == *t.target {
			continue
		}
		missingColumn := false
		if t.name == "status" && value != "" {
			_, found := resolveStatus(columns, value)
			missingColumn = !found
		}
		if missingColumn || *t.target != normalizeField(t.name, base[t.name]) {
			conflicts = append(conflicts, companionConflict{Field: t.name, Mine: value, Theirs: *t.target})
			continue
		}
		*t.target = value
	}
	fields, err := validateFields(fields)
	if err != nil {
		return nil, err
	}
	if err := resolveFieldStatus(&fields, columns); err != nil {
		return nil, err
	}
	applyFields(ticket, fields)
	return conflicts, nil
}

// normalizeField changes a value the way validateFields does before storing it.
func normalizeField(name, value string) string {
	switch name {
	case "name", "project", "deadline":
		return strings.TrimSpace(value)
	case "link":
		if link, err := cleanLink(strings.TrimSpace(value)); err == nil {
			return link
		}
	}
	return value
}

// importPhoneBoard copies a board made on a phone before it was connected. A
// name already in use gets a number.
func (s *Store) importPhoneBoard(board companionBoard, origin string) (string, error) {
	created, found := s.boardFrom(origin)
	var err error
	for n := 1; !found && n <= 20; n++ {
		name := board.Name
		if n > 1 {
			suffix := fmt.Sprintf(" %d", n)
			base := []rune(strings.TrimSpace(board.Name))
			name = strings.TrimSpace(string(base[:min(len(base), 60-len(suffix))])) + suffix
		}
		created, err = s.CreateBoardWithColumns(name, board.Columns)
		if err == nil || !strings.Contains(err.Error(), "already exists") {
			break
		}
	}
	if err == nil && !found {
		err = s.markBoard(created.ID, origin)
	}
	if err != nil {
		return "", err
	}

	// The new board has new column ids, in the same order.
	status := map[string]string{}
	for i, column := range board.Columns {
		if i < len(created.Columns) {
			status[column.ID] = created.Columns[i].ID
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	// A replay must not overwrite what has since happened to the board.
	if tickets, err := readTickets(s.ticketsPath(created.ID)); found && (err != nil || len(tickets) > 0) {
		return created.ID, err
	}
	used := map[int64]bool{}
	convert := func(tickets []Ticket, deleted bool) []Ticket {
		out := []Ticket{}
		for _, t := range tickets {
			link, err := cleanLink(t.Link)
			if err != nil {
				// Keep what was typed, somewhere it can't be opened.
				t.Description = strings.TrimSpace(t.Description + "\n\n" + t.Link)
				link = ""
			}
			t.Link = link
			if _, err := time.Parse("2006-01-02", t.Deadline); err != nil {
				t.Deadline = ""
			}
			if strings.TrimSpace(t.Name) == "" {
				t.Name = "Untitled"
			}
			// The phone's ids are kept: changes still queued there use them.
			// The board is new, so they only have to differ from each other.
			if t.ID <= 0 || t.ID >= 1<<52 || used[t.ID] {
				t.ID = s.nextID()
			}
			used[t.ID] = true
			s.lastID = max(s.lastID, t.ID)
			t.Status = status[t.Status]
			if t.Status == "" {
				t.Status = created.Columns[0].ID
			}
			if t.Comments == nil {
				t.Comments = []Comment{}
			}
			if deleted && t.DeletedAt == "" {
				t.DeletedAt = nowRFC3339()
			}
			out = append(out, t)
		}
		return out
	}
	if err := writeTickets(s.ticketsPath(created.ID), convert(board.Tickets, false)); err != nil {
		return "", err
	}
	return created.ID, writeTickets(s.deletedPath(created.ID), convert(board.Deleted, true))
}

// knownOps are the changes this version understands.
var knownOps = []string{
	"createTicket", "updateTicket", "moveTicket", "moveToBoard", "deleteTicket", "restoreTicket",
	"addComment", "editComment", "deleteComment",
	"createBoard", "renameBoard", "deleteBoard", "setColumns", "importBoard",
}

// ticketFrom finds the ticket an earlier attempt at a change created.
func (s *Store) ticketFrom(origin string) (string, int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.readBoards()
	if err != nil || origin == "" {
		return "", 0, false
	}
	for _, board := range state.Boards {
		for _, path := range []string{s.ticketsPath(board.ID), s.deletedPath(board.ID)} {
			tickets, err := readTickets(path)
			if err != nil {
				continue
			}
			for _, ticket := range tickets {
				if ticket.Origin == origin {
					return board.ID, ticket.ID, true
				}
			}
		}
	}
	return "", 0, false
}

func (s *Store) boardFrom(origin string) (Board, bool) {
	state, err := s.Boards()
	if err != nil || origin == "" {
		return Board{}, false
	}
	for _, board := range state.Boards {
		if board.Origin == origin {
			return board, true
		}
	}
	return Board{}, false
}

func (s *Store) markBoard(id, origin string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.readBoards()
	if err != nil {
		return err
	}
	if i, ok := findBoard(state, id); ok {
		state.Boards[i].Origin = origin
		return writeJSONAtomic(s.boardsPath(), state, false)
	}
	return nil
}
