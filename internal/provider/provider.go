// Package provider is the boundary between Chronicle and calendar systems.
// An adapter (google, caldav) lists calendars, synchronizes their objects
// and applies changes; everything above it works on the normalized model of
// package calendar.
//
// An object is what the provider stores as one resource: a Google event, or
// a CalDAV calendar object resource holding a series and its overrides. The
// raw form is kept so that a change rewrites only what it changes.
package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
)

// Provider kinds.
const (
	Google = "google"
	CalDAV = "caldav"
)

// Capabilities of a calendar at the provider, for Chronicle's account.
type Capabilities struct {
	Read  bool `json:"read"`
	Write bool `json:"write"`
	// FreeBusyOnly: the provider shows only busy time (Google freeBusyReader).
	FreeBusyOnly bool `json:"free_busy_only,omitempty"`
	// Attendees: invitations can be sent through the provider.
	Attendees bool `json:"attendees"`
	// Recurrence scopes the adapter can apply.
	ThisAndFuture bool `json:"this_and_future"`
	// IncrementalSync: the provider reports changes since a token.
	IncrementalSync bool `json:"incremental_sync"`
	// Move: events can move to another calendar of the same account.
	Move bool `json:"move"`
}

// CalendarInfo is a calendar as the provider lists it.
type CalendarInfo struct {
	ProviderID   string
	Name         string
	Description  string
	Color        string
	Timezone     string
	AccessRole   string
	Primary      bool
	Capabilities Capabilities
}

// Object is one provider resource with its normalized components.
type Object struct {
	Ref  string
	ETag string
	Raw  []byte
	// Events are the components: a single event, or a series master and
	// its overrides, all with the same UID.
	Events []calendar.Event
	// EndedBy is the Mutation.NewID of the last change of Chronicle that ended
	// the series before an occurrence, as the object itself says; "" when it
	// says none. It is known only of an object just read from the provider.
	EndedBy string
	// Series is the ref of the series of an occurrence that the provider names
	// without its UID, "" for any other object. Events then hold a stand-in,
	// which the event store replaces with the series' UID.
	Series string
}

// SyncRequest asks for the changes of one calendar.
type SyncRequest struct {
	CalendarID string
	// Token continues from an earlier sync; "" starts a full listing.
	Token string
	// Since bounds a full listing: events that ended before it are left
	// out (only where the provider supports it).
	Since time.Time
	// Known maps the refs stored locally to their ETags, so a provider
	// without change tokens fetches only what changed.
	Known map[string]string
}

// SyncResult is what changed.
type SyncResult struct {
	// Full is true when the result lists every object (in the Since window
	// where supported): stored objects missing from Seen were deleted.
	Full bool
	// Seen lists every ref of a full listing.
	Seen []string
	// Changed are new or changed objects.
	Changed []Object
	// Deleted are refs the provider reported deleted.
	Deleted []string
	// Token continues the next sync.
	Token string
}

// Mutation is a change to apply to a provider.
type Mutation struct {
	Op string // create, update, delete, respond
	// CalendarID is the provider's calendar ID.
	CalendarID string
	// Target is the object changed (nil for create).
	Target *Object
	// UID is the UID of the component changed (or created).
	UID string
	// RecurrenceID selects one occurrence of a series (canonical key).
	RecurrenceID string
	// Scope is a calendar.Scope* constant for occurrences of a series.
	// this_and_future is a scope of deletes only: it ends the series before
	// the occurrence. To change those occurrences, a create follows it.
	Scope string
	// Before is the current state of what is changed: the series master
	// for entire_series and this_and_future, the occurrence for
	// this_occurrence. Nil for create.
	Before *calendar.Event
	// After is the wanted state. Nil for delete.
	After *calendar.Event
	// NewID is a stable ID for a created object, so a retried create
	// finds what an earlier attempt made instead of making a second one. A
	// series that the change ends is marked with it (Object.EndedBy).
	NewID string
	// SendUpdates is none, all or external: who the provider e-mails.
	SendUpdates string
	// Moved marks the delete of the original of a move: the event lives on in
	// another calendar, so nobody is to get a reply about it.
	Moved bool
	// Response is the self attendee's new response for respond.
	Response string
	// Zone is the calendar's zone, for dates and floating times.
	Zone *time.Location
}

// Result is what a mutation left at the provider.
type Result struct {
	// Objects are created or changed objects, as the provider now has them.
	Objects []Object
	// Deleted are refs of removed objects.
	Deleted []string
	// Missing: the provider answered a delete that it does not find the
	// object, which Deleted then names.
	Missing bool
	// GuestsMissing: the event the provider returned after a response lacks a
	// guest it listed right before.
	GuestsMissing bool
	// UID and RecurrenceID name the component the change produced.
	UID          string
	RecurrenceID string
}

// Provider is one account's connection to a calendar system.
type Provider interface {
	// ListCalendars returns the account's calendars.
	ListCalendars(ctx context.Context) ([]CalendarInfo, error)
	// Sync returns the changes of a calendar since req.Token.
	Sync(ctx context.Context, req SyncRequest) (SyncResult, error)
	// Get reads one object, or returns an error of kind NotFound.
	Get(ctx context.Context, calendarID, ref string) (*Object, error)
	// NewRef is the ref of the object a create with this NewID makes: where an
	// uncertain create is looked for.
	NewRef(calendarID, newID string) string
	// OccurrenceRef is the ref of one occurrence of the series at ref, or of
	// the occurrence itself, where an occurrence is an object of its own. ""
	// when it is part of the object of its series.
	OccurrenceRef(ref, recurrenceID string) string
	// Locate reads one object, and returns nil, nil only when it is known not
	// to exist: the calendar can be read at that moment and does not hold it.
	// Any error means that the provider cannot tell. Not finding the object
	// alone proves nothing, as a calendar that is out of reach answers the same.
	Locate(ctx context.Context, calendarID, ref string) (*Object, error)
	// Apply makes the change, conditionally on the target's ETag.
	Apply(ctx context.Context, m Mutation) (Result, error)
}

// ErrorKind classifies provider errors.
type ErrorKind string

// Error kinds.
const (
	// KindAuth: credentials are missing, expired or revoked; a person must
	// reconnect the account.
	KindAuth ErrorKind = "auth"
	// KindNotFound: the calendar or object does not exist.
	KindNotFound ErrorKind = "not_found"
	// KindConflict: the object changed since it was read (ETag mismatch).
	KindConflict ErrorKind = "conflict"
	// KindForbidden: the account may not do this.
	KindForbidden ErrorKind = "forbidden"
	// KindRateLimited: retry after RetryAfter.
	KindRateLimited ErrorKind = "rate_limited"
	// KindTransient: retry later.
	KindTransient ErrorKind = "transient"
	// KindUnsupported: the provider cannot do this (such as a recurrence
	// scope).
	KindUnsupported ErrorKind = "unsupported"
	// KindInvalid: the provider refused the data.
	KindInvalid ErrorKind = "invalid"
	// KindSyncTokenExpired: start again with a full sync.
	KindSyncTokenExpired ErrorKind = "sync_token_expired" //nolint:gosec // G101: an error kind, not a credential
	// KindPermanent: anything else that retrying will not fix.
	KindPermanent ErrorKind = "permanent"
)

// Error is a provider error with a message safe to store and show: no
// credentials, URLs with secrets or response bodies.
type Error struct {
	Kind       ErrorKind
	Status     int
	Msg        string
	RetryAfter time.Duration
	// Uncertain: the request may have reached the provider and taken effect
	// although no answer came back.
	Uncertain bool
	Err       error
}

func (e *Error) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("%s (HTTP %d): %s", e.Kind, e.Status, e.Msg)
	}
	return fmt.Sprintf("%s: %s", e.Kind, e.Msg)
}

func (e *Error) Unwrap() error { return e.Err }

// NotInvited is the message for a response to an event that the calendar's owner
// is not on.
const NotInvited = "the calendar's owner is not invited to this event"

// ErrDeleted is in the chain of a create's conflict when an earlier attempt made
// the object, it was deleted since, and the provider keeps its ID taken.
var ErrDeleted = errors.New("the created object was deleted")

// Errorf returns an Error of kind k.
func Errorf(k ErrorKind, format string, args ...any) *Error {
	return &Error{Kind: k, Msg: fmt.Sprintf(format, args...)}
}

// KindOf returns the kind of err, or KindPermanent for other errors (and
// KindTransient for context deadlines).
func KindOf(err error) ErrorKind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return KindTransient
	}
	return KindPermanent
}

// IsUncertain reports whether err leaves it open if the change happened.
func IsUncertain(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Uncertain
}

// Retryable reports whether trying again later may succeed.
func Retryable(err error) bool {
	switch KindOf(err) {
	case KindTransient, KindRateLimited:
		return true
	}
	return false
}

// RetryAfterOf returns the delay a provider asked for, or 0.
func RetryAfterOf(err error) time.Duration {
	var e *Error
	if errors.As(err, &e) {
		return e.RetryAfter
	}
	return 0
}

// FromStatus classifies an HTTP status.
func FromStatus(status int, msg string, header http.Header) *Error {
	e := &Error{Status: status, Msg: msg}
	switch {
	case status == http.StatusUnauthorized:
		e.Kind = KindAuth
	case status == http.StatusForbidden:
		e.Kind = KindForbidden
	case status == http.StatusNotFound || status == http.StatusGone:
		e.Kind = KindNotFound
	case status == http.StatusPreconditionFailed || status == http.StatusConflict:
		e.Kind = KindConflict
	case status == http.StatusTooManyRequests:
		e.Kind = KindRateLimited
	case status == http.StatusNotImplemented || status == http.StatusMethodNotAllowed:
		e.Kind = KindUnsupported
	case status == http.StatusRequestTimeout || status >= 500:
		e.Kind = KindTransient
	case status == http.StatusBadRequest || status == http.StatusUnprocessableEntity || status == http.StatusRequestEntityTooLarge:
		e.Kind = KindInvalid
	default:
		e.Kind = KindPermanent
	}
	if header != nil {
		if s := header.Get("Retry-After"); s != "" {
			if n, err := strconv.Atoi(s); err == nil && n > 0 {
				e.RetryAfter = time.Duration(min(n, 3600)) * time.Second
			} else if t, err := http.ParseTime(s); err == nil {
				e.RetryAfter = min(time.Until(t), time.Hour)
			}
		}
	}
	return e
}
