// Package proposals holds Chronicle's changes of calendars: what an MCP
// client (or a person) asked for, whether a person must approve it, and how
// it reached the provider.
//
// Every change is a proposal, also the ones a calendar's policy applies at
// once: the queue then doubles as the history of what agents did. A proposal
// keeps a snapshot of the event it changes (Original), the wanted state
// (Proposed) and a hash of the stored state it was made against (BaseHash):
// when the event changes before the proposal is applied, applying refuses and
// the proposal becomes stale instead of overwriting someone else's change.
//
// The states:
//
//	pending ──approve──▶ approved ──▶ applying ──▶ applied
//	   │                                  │  └─────▶ failed ──retry──▶ approved
//	   ├──reject──▶ rejected               └────────▶ stale
//	   ├──withdraw▶ withdrawn ◀──stop── approved (by the policy alone)
//	   ├──expire──▶ expired
//	   └──(event changed)──▶ stale
//
// applying survives a crash or a timeout of the provider: the execution row
// then is "uncertain", and the reconciler asks the provider what happened
// before anything is tried again.
//
// Changes of one event are applied one at a time: while one is applying, the
// others stay approved and wait.
//
// Right before the provider is called, a change that only the policy approved
// is decided again: when the client or its token does not work, or the policy
// would not approve the change, it is stopped and becomes withdrawn. What a
// person approved is written.
package proposals

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/humakit"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-chronicle/internal/agenda"
	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/clients"
	"github.com/aurimasniekis/go-chronicle/internal/connector"
	"github.com/aurimasniekis/go-chronicle/internal/eventstore"
	"github.com/aurimasniekis/go-chronicle/internal/publish"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// Status is the state of a proposal.
type Status string

// States.
const (
	Pending   Status = "pending"
	Approved  Status = "approved"
	Applying  Status = "applying"
	Applied   Status = "applied"
	Rejected  Status = "rejected"
	Withdrawn Status = "withdrawn"
	Expired   Status = "expired"
	Stale     Status = "stale"
	Failed    Status = "failed"
)

// Statuses lists every state.
var Statuses = []Status{Pending, Approved, Applying, Applied, Rejected, Withdrawn, Expired, Stale, Failed}

// Final reports whether nothing more happens to a proposal in this state.
func (s Status) Final() bool {
	switch s {
	case Applied, Rejected, Withdrawn, Expired, Stale:
		return true
	}
	return false
}

// Operations.
const (
	OpCreate  = "create"
	OpUpdate  = "update"
	OpDelete  = "delete"
	OpMove    = "move"
	OpRespond = "respond"
)

// toolFor is the MCP tool that asks for an operation.
var toolFor = map[string]string{OpCreate: "create_event", OpUpdate: "update_event", OpDelete: "delete_event",
	OpMove: "move_event", OpRespond: "respond_to_event"}

// Actor is who did something to a proposal.
type Actor struct {
	Kind string `json:"kind" enum:"client,user,system,policy"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
}

// System is Chronicle itself (expiry, staleness, the executor).
var System = Actor{Kind: "system", Name: "Chronicle"}

// Request is what was asked for, as received (after resolving references).
type Request struct {
	Operation string `json:"operation"`
	// Calendar is the ID of the calendar changed.
	Calendar string `json:"calendar"`
	// Target is the destination calendar of a move.
	Target string `json:"target,omitempty"`
	// Ref is the occurrence reference (event ID, or event ID ":" recurrence
	// ID) of the event changed; empty for create.
	Ref   string `json:"ref,omitempty"`
	Scope string `json:"scope,omitempty"`
	// Event is the event to create.
	Event *calendar.Event `json:"event,omitempty"`
	// Patch is the change of an update.
	Patch *Patch `json:"patch,omitempty"`
	// Response answers an invitation: accepted, declined or tentative.
	Response    string `json:"response,omitempty"`
	SendUpdates string `json:"send_updates,omitempty"`
}

// Conflict is an event the proposed one overlaps.
type Conflict struct {
	Ref        string    `json:"ref"`
	CalendarID string    `json:"calendar_id"`
	Title      string    `json:"title"`
	Private    bool      `json:"private,omitempty"`
	StartAt    time.Time `json:"start_at"`
	EndAt      time.Time `json:"end_at"`
}

// Proposal is a requested change.
type Proposal struct {
	ID         string    `json:"id"`
	Number     int64     `json:"number"`
	Operation  string    `json:"operation" enum:"create,update,delete,move,respond"`
	CalendarID string    `json:"calendar_id"`
	Calendar   string    `json:"calendar" doc:"Alias of the calendar"`
	TargetID   string    `json:"target_calendar_id,omitempty"`
	Target     string    `json:"target_calendar,omitempty"`
	EventID    string    `json:"event_id,omitempty" doc:"Stored event changed; for create, the event made once applied"`
	Ref        string    `json:"ref,omitempty" doc:"Occurrence reference of the changed event"`
	Scope      string    `json:"scope,omitempty" enum:",this_occurrence,this_and_future,entire_series"`
	ClientID   string    `json:"client_id,omitempty"`
	Requester  Actor     `json:"requester"`
	Status     Status    `json:"status" enum:"pending,approved,applying,applied,rejected,withdrawn,expired,stale,failed"`
	Title      string    `json:"title"`
	StartAt    time.Time `json:"start_at,omitzero"`
	EndAt      time.Time `json:"end_at,omitzero"`
	AllDay     bool      `json:"all_day"`

	// Original is the event as it was when the change was asked for; nil
	// for create.
	Original *calendar.Event `json:"original,omitempty"`
	// Proposed is the wanted event; nil for delete.
	Proposed *calendar.Event        `json:"proposed,omitempty"`
	Changes  []calendar.FieldChange `json:"changes"`
	// ClientProposed is what the client asked for when a reviewer edited
	// the proposal before approving it.
	ClientProposed *calendar.Event `json:"client_proposed,omitempty"`
	Conflicts      []Conflict      `json:"conflicts"`
	Request        Request         `json:"request"`

	EffectiveAccess string    `json:"effective_access"`
	SendUpdates     string    `json:"send_updates" enum:"none,all,external"`
	Justification   string    `json:"justification"`
	CorrelationID   string    `json:"correlation_id,omitempty"`
	Edited          bool      `json:"edited"`
	DecidedBy       string    `json:"decided_by,omitempty"`
	DecidedAt       time.Time `json:"decided_at,omitzero"`
	DecisionReason  string    `json:"decision_reason,omitempty"`
	ResultEventID   string    `json:"result_event_id,omitempty"`
	LastError       string    `json:"last_error,omitempty"`
	Waiting         bool      `json:"waiting,omitempty" doc:"Approved, and not written yet: last_error says what it waits for. A person can withdraw it."`
	ExpiresAt       time.Time `json:"expires_at,omitzero"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	Version         int64     `json:"version"`
	// ETag is the tag to send as If-Match when changing this version.
	humakit.ETagField

	// Private: an event that the change is about or writes is private, or, as
	// it was stored without a note of that, may be.
	Private bool `json:"-"`
	// unveils: Proposed is open but made from what was private when the change
	// was asked for or edited.
	unveils bool

	baseHash string
	baseETag string
	idemKey  string
	// tokenID is the client token the change was asked for with.
	tokenID string
	// warning is what LastError says of a change that is being marked applied.
	warning string
}

// policyApproval is DecidedBy of a change the calendar's policy approved.
const policyApproval = "policy:auto_approve"

// requester is the JSON of the requester column.
type requester struct {
	Actor
	TokenID string `json:"token_id,omitempty"`
}

// VersionOf is the ETag source.
func (p Proposal) VersionOf() any { return p.Version }

// HistoryEntry is one thing that happened to a proposal.
type HistoryEntry struct {
	At      time.Time      `json:"at"`
	Action  string         `json:"action"`
	Actor   Actor          `json:"actor"`
	Details map[string]any `json:"details,omitempty"`
}

// Service manages proposals.
type Service struct {
	st        *store.Store
	cat       *catalog.Catalog
	clients   *clients.Service
	conn      *connector.Connector
	events    *eventstore.Store
	agenda    *agenda.Agenda
	publisher *publish.Publisher
	log       *slog.Logger
	// URL builds the link of a proposal for published events.
	URL func(id string) string
	// Window is the materialized window of occurrences.
	Window func() eventstore.Window
	// Now is the clock (tests).
	Now  func() time.Time
	wake chan struct{}
}

// New returns the service.
func New(st *store.Store, cat *catalog.Catalog, cls *clients.Service, conn *connector.Connector, events *eventstore.Store, ag *agenda.Agenda,
	pub *publish.Publisher, log *slog.Logger) *Service {
	return &Service{st: st, cat: cat, clients: cls, conn: conn, events: events, agenda: ag, publisher: pub, log: log, Now: time.Now, wake: make(chan struct{}, 1),
		URL: func(string) string { return "" }, Window: func() eventstore.Window { return eventstore.Window{} }}
}

const cols = `p.id, p.number, p.operation, p.calendar_id, COALESCE(c.alias, ''), COALESCE(p.target_calendar_id, ''), COALESCE(t.alias, ''),
	COALESCE(p.event_id, ''), p.recurrence_id, p.scope, COALESCE(p.client_id, ''), p.requester, p.status, p.title, p.start_at, p.end_at,
	p.original, p.proposed, p.request, p.changes, p.conflicts, p.base_etag, p.base_hash, p.effective_access, p.send_updates, p.justification,
	p.correlation_id, p.idempotency_key, p.edited, p.decided_by, p.decided_at, p.decision_reason, p.result_event_id, p.last_error, p.expires_at,
	p.created_at, p.updated_at, p.version, ` + isPrivate

const from = ` FROM proposals p LEFT JOIN calendars c ON c.id = p.calendar_id LEFT JOIN calendars t ON t.id = p.target_calendar_id`

// isPrivate tells whether an event that a proposal is about or writes is private.
// A proposal without the note in its proposed column holds one event: for a
// change of a series or an occurrence nothing tells of the others, so it counts
// as private.
const isPrivate = `(COALESCE(json_extract(p.proposed, '$.private'), p.scope != '')
	OR COALESCE(json_extract(p.original, '$.visibility'), '') IN (` + hidden + `)
	OR COALESCE(json_extract(p.proposed, '$.event.visibility'), '') IN (` + hidden + `)
	OR COALESCE(json_extract(p.proposed, '$.client.visibility'), '') IN (` + hidden + `))`

const hidden = `'` + calendar.VisibilityPrivate + `', '` + calendar.VisibilityConfidential + `'`

// stored is the JSON of the proposed column: the event, what the client asked
// for when a reviewer edited it, whether an event that the proposal is about or
// writes is private, and whether the event is open but made from what is
// private (nil as stored without a note of that).
type stored struct {
	Event   *calendar.Event `json:"event,omitempty"`
	Client  *calendar.Event `json:"client,omitempty"`
	Private bool            `json:"private"`
	Unveils *bool           `json:"unveils,omitempty"`
}

func scan(r interface{ Scan(...any) error }) (Proposal, error) {
	var p Proposal
	var by requester
	var asked, request, changes, conflicts string
	var original, proposed sql.NullString
	var rid string
	var start, end, decided, expires, created, updated int64
	err := r.Scan(&p.ID, &p.Number, &p.Operation, &p.CalendarID, &p.Calendar, &p.TargetID, &p.Target, &p.EventID, &rid, &p.Scope, &p.ClientID,
		&asked, &p.Status, &p.Title, &start, &end, &original, &proposed, &request, &changes, &conflicts, &p.baseETag, &p.baseHash,
		&p.EffectiveAccess, &p.SendUpdates, &p.Justification, &p.CorrelationID, &p.idemKey, &p.Edited, &p.DecidedBy, &decided, &p.DecisionReason,
		&p.ResultEventID, &p.LastError, &expires, &created, &updated, &p.Version, &p.Private)
	if err != nil {
		return p, err
	}
	_ = json.Unmarshal([]byte(asked), &by)
	p.Requester, p.tokenID = by.Actor, by.TokenID
	_ = json.Unmarshal([]byte(request), &p.Request)
	_ = json.Unmarshal([]byte(changes), &p.Changes)
	_ = json.Unmarshal([]byte(conflicts), &p.Conflicts)
	if p.Changes == nil {
		p.Changes = []calendar.FieldChange{}
	}
	if p.Conflicts == nil {
		p.Conflicts = []Conflict{}
	}
	// An earlier version stored what a move asked for. One that is still to be
	// written notifies nobody, and is shown so.
	if p.Operation == OpMove && (p.Status == Pending || p.Status == Approved) {
		p.SendUpdates = "none"
	}
	p.Waiting = waiting(p)
	if original.Valid {
		_ = json.Unmarshal([]byte(original.String), &p.Original)
	}
	if proposed.Valid {
		var s stored
		_ = json.Unmarshal([]byte(proposed.String), &s)
		p.Proposed, p.ClientProposed = s.Event, s.Client
		// Without the note the original tells.
		p.unveils = p.Original.Private()
		if s.Unveils != nil {
			p.unveils = *s.Unveils
		}
	}
	p.Ref = p.Request.Ref
	if p.Ref == "" && p.EventID != "" {
		p.Ref = agenda.Ref(p.EventID, rid)
	}
	p.StartAt, p.EndAt = millis(start), millis(end)
	if ev := p.Proposed; ev != nil {
		p.AllDay = ev.AllDay()
	} else if ev := p.Original; ev != nil {
		p.AllDay = ev.AllDay()
	}
	p.DecidedAt, p.ExpiresAt = millis(decided), millis(expires)
	p.CreatedAt, p.UpdatedAt = sqlitedb.FromMillis(created), sqlitedb.FromMillis(updated)
	return p, nil
}

func millis(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return sqlitedb.FromMillis(v)
}

// Filter selects proposals.
type Filter struct {
	Statuses   []Status
	CalendarID string
	ClientID   string
	// From and To select proposals whose event overlaps [From, To).
	From, To time.Time
	Search   string
	// NoPrivate keeps proposals about private events from matching Search.
	NoPrivate bool
	// Before pages by number (exclusive).
	Before int64
	Limit  int
}

// List returns proposals, newest first.
func (s *Service) List(ctx context.Context, f Filter) ([]Proposal, error) {
	var where []string
	var args []any
	if len(f.Statuses) > 0 {
		where = append(where, `p.status IN (`+strings.TrimSuffix(strings.Repeat("?,", len(f.Statuses)), ",")+`)`)
		for _, st := range f.Statuses {
			args = append(args, string(st))
		}
	}
	if f.CalendarID != "" {
		where = append(where, `(p.calendar_id = ? OR p.target_calendar_id = ?)`)
		args = append(args, f.CalendarID, f.CalendarID)
	}
	if f.ClientID != "" {
		where = append(where, `p.client_id = ?`)
		args = append(args, f.ClientID)
	}
	if !f.From.IsZero() {
		where = append(where, `p.end_at > ?`)
		args = append(args, f.From.UnixMilli())
	}
	if !f.To.IsZero() {
		where = append(where, `p.start_at < ?`)
		args = append(args, f.To.UnixMilli())
	}
	if f.Search != "" {
		where = append(where, `(p.title LIKE ? ESCAPE '\' OR p.justification LIKE ? ESCAPE '\')`)
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(f.Search) + "%"
		args = append(args, like, like)
		if f.NoPrivate {
			where = append(where, `NOT `+isPrivate)
		}
	}
	if f.Before > 0 {
		where = append(where, `p.number < ?`)
		args = append(args, f.Before)
	}
	q := `SELECT ` + cols + from
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, ` AND `)
	}
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	rows, err := s.st.Read().QueryContext(ctx, q+` ORDER BY p.number DESC LIMIT ?`, append(args, f.Limit)...)
	return store.Collect(rows, err, func(r *sql.Rows) (Proposal, error) { return scan(r) })
}

// ErrNotFound is returned for unknown proposals.
var ErrNotFound = apperr.New(apperr.CodeNotFound, "proposal not found")

// Get reads a proposal by ID or number.
func (s *Service) Get(ctx context.Context, ref string) (Proposal, error) {
	return s.get(ctx, s.st.Read(), ref)
}

func (s *Service) get(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, ref string) (Proposal, error) {
	ref = strings.TrimPrefix(ref, "#")
	p, err := scan(q.QueryRowContext(ctx, `SELECT `+cols+from+` WHERE p.id = ? OR CAST(p.number AS TEXT) = ?`, ref, ref))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// Counts returns how many proposals are in each state.
func (s *Service) Counts(ctx context.Context) (map[Status]int, error) {
	rows, err := s.st.Read().QueryContext(ctx, `SELECT status, COUNT(*) FROM proposals GROUP BY status`)
	type kv struct {
		s Status
		n int
	}
	list, err := store.Collect(rows, err, func(r *sql.Rows) (kv, error) {
		var v kv
		return v, r.Scan(&v.s, &v.n)
	})
	if err != nil {
		return nil, err
	}
	out := map[Status]int{}
	for _, st := range Statuses {
		out[st] = 0
	}
	for _, v := range list {
		out[v.s] = v.n
	}
	return out, nil
}

// History returns what happened to a proposal, oldest first.
func (s *Service) History(ctx context.Context, id string) ([]HistoryEntry, error) {
	rows, err := s.st.Read().QueryContext(ctx, `SELECT at, action, actor, details FROM proposal_history WHERE proposal_id = ? ORDER BY id`, id)
	return store.Collect(rows, err, func(r *sql.Rows) (HistoryEntry, error) {
		var h HistoryEntry
		var at int64
		var actor, details string
		if err := r.Scan(&at, &h.Action, &actor, &details); err != nil {
			return h, err
		}
		h.At = sqlitedb.FromMillis(at)
		_ = json.Unmarshal([]byte(actor), &h.Actor)
		_ = json.Unmarshal([]byte(details), &h.Details)
		return h, nil
	})
}

func (s *Service) history(ctx context.Context, tx *sqlitedb.Tx, id, action string, actor Actor, details map[string]any) error {
	a, _ := json.Marshal(actor)
	if details == nil {
		details = map[string]any{}
	}
	d, _ := json.Marshal(details)
	_, err := tx.ExecContext(ctx, `INSERT INTO proposal_history (proposal_id, at, action, actor, details) VALUES (?, ?, ?, ?, ?)`,
		id, tx.NowMillis(), action, string(a), string(d))
	return err
}

// transition moves a proposal from one of the states in from to the state
// to, compare-and-swap on its version, and records it.
func (s *Service) transition(ctx context.Context, tx *sqlitedb.Tx, p Proposal, to Status, set string, args ...any) error {
	q := `UPDATE proposals SET status = ?, updated_at = ?, version = version + 1`
	if set != "" {
		q += `, ` + set
	}
	all := append([]any{string(to), tx.NowMillis()}, args...)
	ok, err := store.Changed(ctx, tx, q+` WHERE id = ? AND version = ?`, append(all, p.ID, p.Version)...)
	if err != nil {
		return err
	}
	if !ok {
		return apperr.New(apperr.CodeConflict, "proposal #%d changed meanwhile; reload it", p.Number)
	}
	return s.st.Notify(ctx, tx, store.Change{Kind: "proposal", Action: string(to), ID: p.ID, Version: p.Version + 1})
}

func (s *Service) ref(p Proposal, status Status) publish.ProposalRef {
	return publish.ProposalRef{ID: p.ID, Number: p.Number, Operation: p.Operation, Scope: p.Scope, Status: string(status), ClientID: p.ClientID,
		Client: p.Requester.Name, Changed: calendar.FieldNames(p.Changes), URL: s.URL(p.ID)}
}

// emit publishes a proposal event.
func (s *Service) emit(ctx context.Context, tx *sqlitedb.Tx, p Proposal, action string, status Status, reason, errMsg, decidedBy string) error {
	cal, err := s.cat.Calendar(ctx, p.CalendarID)
	if apperr.CodeOf(err) == apperr.CodeNotFound {
		return nil // the calendar is gone; nothing to publish for it
	}
	if err != nil {
		return err
	}
	var busy publish.Busy
	if status == Applied {
		// What the change made private is not told as it was before. Of this
		// and future occurrences, the original is not what was changed.
		busy.Original = p.Scope != calendar.ScopeThisAndFuture && p.Proposed.Private()
	} else {
		if busy, err = s.privateNow(ctx, p); err != nil {
			// Nothing waits for this answer. The error may quote the stored event,
			// so it is not logged.
			s.log.Warn("cannot tell whether an event is private; publishing it as busy", "proposal", p.ID)
			busy = publish.Busy{Original: true, Proposed: true}
		}
		// Nor what the change would open, or what the client asked to be private.
		busy.Proposed = busy.Proposed || p.unveils || p.ClientProposed.Private()
	}
	return s.publisher.Proposal(ctx, tx, action, cal, s.ref(p, status), p.Original, p.Proposed, busy, reason, errMsg, decidedBy)
}

// privateNow tells whether what the original of p shows, and what its proposed
// event is made from, is stored as private now, which it may have become since
// the change was asked for. An occurrence that is open keeps its own text.
func (s *Service) privateNow(ctx context.Context, p Proposal) (publish.Busy, error) {
	var busy publish.Busy
	if p.EventID == "" {
		return busy, nil
	}
	rec, err := s.agenda.Event(ctx, p.EventID)
	if err != nil && apperr.CodeOf(err) != apperr.CodeNotFound {
		return busy, err
	}
	event := err == nil && rec.Event.Private()
	// named is the occurrence that p names; one that is gone tells by its event.
	named := event
	if _, rid := agenda.ParseRef(p.Ref); rid != "" {
		o, err := s.agenda.Occurrence(ctx, p.Ref)
		switch {
		case err == nil:
			named = o.Event.Private()
		case apperr.CodeOf(err) != apperr.CodeNotFound:
			return busy, err
		}
	}
	// The original of a change of the entire series is the series, except for a
	// delete, which shows the occurrence named.
	busy.Original, busy.Proposed = named, event
	switch {
	case p.Scope == calendar.ScopeThisOccurrence:
		busy.Proposed = named
	case p.Scope == calendar.ScopeEntireSeries && p.Operation != OpDelete:
		busy.Original = event
	}
	return busy, nil
}

// Wake makes the background loop look for work now.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func describe(p Proposal) string {
	what := p.Title
	if what == "" {
		what = "an event"
	}
	return fmt.Sprintf("#%d %s %s", p.Number, p.Operation, what)
}

func marshal(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

func mustJSON(v any) string {
	s, _ := marshal(v)
	return s
}
