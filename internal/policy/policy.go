// Package policy decides what an MCP client may do with a calendar. It is the
// one place where calendar policies, client grants, the provider's
// permissions and operation restrictions meet; every access path (the agent
// API and so MCP, availability, conflicts, proposals and their execution)
// asks it.
//
// Effective access is the lowest of what each layer allows: a client grant
// can lower a calendar's policy but never raise it, and a calendar the
// provider lets Chronicle only read stays read-only whatever is configured.
package policy

import (
	"encoding/json"
	"fmt"
	"slices"
)

// Access is a calendar's policy, and the effective access of a client.
type Access string

// Access levels, from least to most.
const (
	Hidden           Access = "hidden"
	AvailabilityOnly Access = "availability_only"
	ReadOnly         Access = "read_only"
	ApprovalRequired Access = "approval_required"
	AutoApprove      Access = "auto_approve"
)

// Levels lists the access levels in order.
//
//nolint:gochecknoglobals // read-only table
var Levels = []Access{Hidden, AvailabilityOnly, ReadOnly, ApprovalRequired, AutoApprove}

func (a Access) rank() int { return slices.Index(Levels, a) }

// Valid reports whether a is a known level.
func (a Access) Valid() bool { return a.rank() >= 0 }

// Min returns the lower of two levels; an unknown level counts as hidden.
func Min(a, b Access) Access {
	if a.rank() < 0 || b.rank() < 0 {
		return Hidden
	}
	if a.rank() < b.rank() {
		return a
	}
	return b
}

// CanRead reports whether events may be read (titles, times, details).
func (a Access) CanRead() bool { return a.rank() >= ReadOnly.rank() }

// CanSeeBusy reports whether busy time may be learned.
func (a Access) CanSeeBusy() bool { return a.rank() >= AvailabilityOnly.rank() }

// CanPropose reports whether changes may be submitted.
func (a Access) CanPropose() bool { return a.rank() >= ApprovalRequired.rank() }

// Grant is what a client is given for one calendar.
type Grant string

// Grants, from least to most.
const (
	GrantAvailability Grant = "availability"
	GrantRead         Grant = "read"
	GrantPropose      Grant = "propose"
	GrantWrite        Grant = "write"
)

// Grants lists the grants in order.
//
//nolint:gochecknoglobals // read-only table
var Grants = []Grant{GrantAvailability, GrantRead, GrantPropose, GrantWrite}

// Valid reports whether g is a known grant.
func (g Grant) Valid() bool { return slices.Contains(Grants, g) }

// GrantNone is a calendar grant that keeps one calendar of a granted
// account from the client.
const GrantNone Grant = "none"

// ValidForCalendar reports whether g can be granted for one calendar: any
// grant, or none.
func (g Grant) ValidForCalendar() bool { return g == GrantNone || g.Valid() }

// Ceiling is the most access the grant allows.
func (g Grant) Ceiling() Access {
	switch g {
	case GrantAvailability:
		return AvailabilityOnly
	case GrantRead:
		return ReadOnly
	case GrantPropose:
		return ApprovalRequired
	case GrantWrite:
		return AutoApprove
	}
	return Hidden
}

// Conflict behaviours of a calendar.
const (
	ConflictsWarn            = "warn"
	ConflictsRequireApproval = "require_approval"
	ConflictsReject          = "reject"
)

// Restrictions narrow what a calendar allows beyond its policy. The zero
// value is not the default; use [DefaultRestrictions].
type Restrictions struct {
	AllowCreate          bool `json:"allow_create"`
	AllowUpdate          bool `json:"allow_update"`
	AllowDelete          bool `json:"allow_delete"`
	AllowAttendeeChanges bool `json:"allow_attendee_changes"`
	AllowSeriesChanges   bool `json:"allow_series_changes"`
	AllowInvitations     bool `json:"allow_invitations" doc:"Lets changes e-mail attendees (Google sendUpdates)"`
	AllowResponses       bool `json:"allow_responses" doc:"Lets clients answer invitations"`
	AllowMoveOut         bool `json:"allow_move_out" doc:"Lets events move to another calendar"`
	// OwnEventsOnly limits updates and deletes to events the client created
	// through Chronicle.
	OwnEventsOnly bool `json:"own_events_only"`
	// ApproveDestructive sends deletes to approval even when the calendar
	// applies other changes at once.
	ApproveDestructive bool   `json:"approve_destructive"`
	Conflicts          string `json:"conflicts" enum:"warn,require_approval,reject"`
	// HiddenFields are left out of what clients read: description,
	// location, attendees, conference.
	HiddenFields []string `json:"hidden_fields"`
}

// HideableFields lists the fields HiddenFields may name.
//
//nolint:gochecknoglobals // read-only table
var HideableFields = []string{"description", "location", "attendees", "conference", "organizer"}

// DefaultRestrictions are the restrictions of a new calendar: everything the
// policy allows, deletes of protected calendars reviewed, no e-mails to
// attendees, conflicts only warned about.
func DefaultRestrictions() Restrictions {
	return Restrictions{
		AllowCreate: true, AllowUpdate: true, AllowDelete: true, AllowAttendeeChanges: true,
		AllowSeriesChanges: true, AllowInvitations: false, AllowResponses: true, AllowMoveOut: true,
		ApproveDestructive: true, Conflicts: ConflictsWarn, HiddenFields: []string{},
	}
}

// ParseRestrictions reads stored restrictions over the defaults, so fields
// added later keep their default for old rows.
func ParseRestrictions(raw string) (Restrictions, error) {
	r := DefaultRestrictions()
	if raw == "" {
		return r, nil
	}
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return r, fmt.Errorf("policy: restrictions: %w", err)
	}
	if r.HiddenFields == nil {
		r.HiddenFields = []string{}
	}
	if r.Conflicts == "" {
		r.Conflicts = ConflictsWarn
	}
	return r, nil
}

// Validate checks restrictions an administrator sets.
func (r Restrictions) Validate() error {
	switch r.Conflicts {
	case ConflictsWarn, ConflictsRequireApproval, ConflictsReject:
	default:
		return fmt.Errorf("conflicts must be warn, require_approval or reject")
	}
	for _, f := range r.HiddenFields {
		if !slices.Contains(HideableFields, f) {
			return fmt.Errorf("hidden_fields: %q is not one of %v", f, HideableFields)
		}
	}
	return nil
}

// Hides reports whether a field is hidden from clients.
func (r Restrictions) Hides(field string) bool { return slices.Contains(r.HiddenFields, field) }

// Calendar is what the evaluator needs to know about one calendar.
type Calendar struct {
	Policy       Access
	Restrictions Restrictions
	// Active is false when the calendar is not synchronized, its account is
	// disabled or the provider no longer lists it: then nothing is exposed.
	Active bool
	// Writable is the provider's permission for Chronicle's account.
	Writable bool
}

// Effective is a client's access to the calendar with the grant (nil: the
// client has none).
func Effective(c Calendar, grant *Grant) Access {
	if !c.Active || grant == nil || !c.Policy.Valid() {
		return Hidden
	}
	a := Min(c.Policy, grant.Ceiling())
	if !c.Writable {
		a = Min(a, ReadOnly)
	}
	return a
}

// Operation is a change a client asks for.
type Operation string

// Operations.
const (
	OpCreate  Operation = "create"
	OpUpdate  Operation = "update"
	OpDelete  Operation = "delete"
	OpMoveOut Operation = "move_out"
	OpMoveIn  Operation = "move_in"
	OpRespond Operation = "respond"
)

// Change describes the details of a change that matter to the policy.
type Change struct {
	Op Operation
	// Series is a change to more than one occurrence of a series.
	Series bool
	// AttendeesChanged is a change of the guest list.
	AttendeesChanged bool
	// NotifyAttendees asks the provider to e-mail attendees.
	NotifyAttendees bool
	// ByOwner is true when the client created the event through Chronicle.
	ByOwner bool
	// Conflicts is true when the change makes a scheduling conflict.
	Conflicts bool
	// Reveals is set when the change would let the client see something of the
	// event that is hidden from it now. A person decides such a change.
	Reveals Reveal
}

// Reveal is how a change would let a client see more of an event.
type Reveal string

// Reveals.
const (
	// RevealPrivate: the client sees the event only as busy time, and the change
	// would make it no longer private.
	RevealPrivate Reveal = "private"
	// RevealTarget: the destination of a move hides less than the calendar the
	// event is in.
	RevealTarget Reveal = "target"
)

// Outcome is what happens to a requested change.
type Outcome string

// Outcomes.
const (
	// Refused: the change is not allowed; no proposal is made.
	Refused Outcome = "refused"
	// Propose: the change waits for a person.
	Propose Outcome = "propose"
	// Apply: the change goes to the provider at once.
	Apply Outcome = "apply"
)

// Decision is the evaluator's answer for one change.
type Decision struct {
	Outcome Outcome
	// NotFound means the calendar must not be acknowledged at all (it is
	// hidden from the client or availability-only): callers answer as if it
	// did not exist.
	NotFound bool
	// Reason explains a refusal or why approval is needed, for the client.
	Reason string
}

// Decide applies the effective access and restrictions to a change.
func Decide(eff Access, r Restrictions, ch Change) Decision {
	if !eff.CanRead() {
		return Decision{Outcome: Refused, NotFound: true, Reason: "calendar not found"}
	}
	if !eff.CanPropose() {
		return Decision{Outcome: Refused, Reason: "this calendar is read-only for this client"}
	}
	refuse := func(why string) Decision { return Decision{Outcome: Refused, Reason: why} }
	switch ch.Op {
	case OpCreate, OpMoveIn:
		if !r.AllowCreate {
			return refuse("creating events is not allowed on this calendar")
		}
	case OpUpdate:
		if !r.AllowUpdate {
			return refuse("changing events is not allowed on this calendar")
		}
	case OpDelete:
		if !r.AllowDelete {
			return refuse("deleting events is not allowed on this calendar")
		}
	case OpMoveOut:
		if !r.AllowMoveOut || !r.AllowDelete {
			return refuse("moving events out of this calendar is not allowed")
		}
	case OpRespond:
		if !r.AllowResponses {
			return refuse("answering invitations is not allowed on this calendar")
		}
	default:
		return refuse("unknown operation")
	}
	if ch.Series && !r.AllowSeriesChanges {
		return refuse("changing more than one occurrence of a recurring event is not allowed on this calendar")
	}
	if ch.AttendeesChanged && !r.AllowAttendeeChanges {
		return refuse("changing attendees is not allowed on this calendar")
	}
	if ch.NotifyAttendees && !r.AllowInvitations {
		return refuse("sending invitations or updates to attendees is not allowed on this calendar")
	}
	if r.OwnEventsOnly && !ch.ByOwner && ch.Op != OpCreate && ch.Op != OpMoveIn && ch.Op != OpRespond {
		return refuse("this client may only change events it created")
	}
	if ch.Conflicts && r.Conflicts == ConflictsReject {
		return refuse("the change conflicts with other events, and this calendar refuses conflicting changes")
	}
	// Before the other reasons, so that the person deciding reads this one.
	switch ch.Reveals {
	case RevealPrivate:
		return Decision{Outcome: Propose, Reason: "the client sees this event only as busy time, and the change would show it more: it needs approval"}
	case RevealTarget:
		return Decision{Outcome: Propose, Reason: "the client would see more of this event in the destination calendar: the move needs approval"}
	}
	if eff == ApprovalRequired {
		return Decision{Outcome: Propose, Reason: "this calendar requires approval for changes"}
	}
	switch {
	case (ch.Op == OpDelete || ch.Op == OpMoveOut) && r.ApproveDestructive:
		return Decision{Outcome: Propose, Reason: "deletions on this calendar require approval"}
	case ch.Conflicts && r.Conflicts == ConflictsRequireApproval:
		return Decision{Outcome: Propose, Reason: "the change conflicts with other events and needs approval"}
	}
	return Decision{Outcome: Apply}
}

// Combine joins the decisions for the two calendars of a move: refused if
// either refuses, proposed if either needs approval.
func Combine(a, b Decision) Decision {
	switch {
	case a.Outcome == Refused:
		return a
	case b.Outcome == Refused:
		return b
	case a.Outcome == Propose:
		return a
	}
	return b
}
