package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/auth/webapi"
	"github.com/aurimasniekis/go-x/humakit"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/clients"
	"github.com/aurimasniekis/go-chronicle/internal/identity"
	"github.com/aurimasniekis/go-chronicle/internal/proposals"
)

// Proposals is what the approval operations need.
type Proposals struct {
	Proposals *proposals.Service
	Clients   *clients.Service
}

type proposalListInput struct {
	Status   []string  `query:"status" doc:"States to list; empty: all"`
	Calendar string    `query:"calendar" doc:"Calendar ID"`
	Client   string    `query:"client" doc:"MCP client ID"`
	From     time.Time `query:"from" doc:"Only proposals whose event ends after this"`
	To       time.Time `query:"to" doc:"Only proposals whose event starts before this"`
	Q        string    `query:"q" maxLength:"200" doc:"Text in the title or justification"`
	Before   int64     `query:"before" doc:"Page: only proposals numbered below this"`
	Limit    int       `query:"limit" minimum:"1" maximum:"500" default:"100"`
}

type proposalCounts struct {
	Body map[proposals.Status]int
}

type decisionBody struct {
	Note string `json:"note,omitempty" maxLength:"2000" doc:"Shown in the history and sent with the event"`
}

type rejectBody struct {
	Reason string `json:"reason,omitempty" maxLength:"2000"`
}

type editApproveBody struct {
	Patch proposals.Patch `json:"patch"`
	Note  string          `json:"note,omitempty" maxLength:"2000"`
}

// DecisionInput names a proposal and the version the reviewer saw.
type DecisionInput struct {
	ByID
	humakit.IfMatchInput
}

func reviewer(ctx context.Context) proposals.Reviewer {
	p, _ := webapi.PrincipalFrom(ctx)
	name := p.Username
	if name == "" {
		name = p.UserID
	}
	return proposals.Reviewer{UserID: p.UserID, Name: name}
}

// withheld stands for what was recorded about a private event, which can quote
// it, for those who may not see such events.
const withheld = "details are withheld: the event is private"

// masked reports whether the caller reads p as about busy time only.
func masked(ctx context.Context, p proposals.Proposal) bool {
	return Can(identity.EventsPrivate).Check(ctx) != nil && (p.Original.Private() || p.Proposed.Private() || p.ClientProposed.Private())
}

// mayShow refuses to approve or retry p, with the reviewer's patch, when the
// result would show the caller what it reads as busy time, or would change who
// the guests of such an event are, as a guest reads it.
func mayShow(ctx context.Context, p proposals.Proposal, patch proposals.Patch) error {
	verb := "approving"
	switch p.Status {
	case proposals.Pending:
	case proposals.Failed:
		verb = "retrying"
	default:
		return nil
	}
	if p.Proposed == nil || !masked(ctx, p) {
		return nil
	}
	if patch.Attendees != nil || changesGuests(p) {
		return apperr.New(apperr.CodeForbidden, "the change is to the guests of a private event: %s it needs %s", verb, identity.EventsPrivate)
	}
	result := *p.Proposed
	if patch.Visibility != nil {
		result.Visibility = *patch.Visibility
	}
	if result.Private() {
		return nil
	}
	return apperr.New(apperr.CodeForbidden, "the change would show a private event: %s it needs %s", verb, identity.EventsPrivate)
}

// changesGuests reports whether p adds or removes a guest.
func changesGuests(p proposals.Proposal) bool {
	var was []calendar.Attendee
	if p.Original != nil {
		was = p.Original.Attendees
	}
	return calendar.Lacks(was, p.Proposed.Attendees) || calendar.Lacks(p.Proposed.Attendees, was)
}

// maskAudit withholds the names of private events from those who may not see
// them. An entry about a proposal is named after its event; when the proposal
// is gone, whether the event was private is not known, so the name is withheld.
func maskAudit(ctx context.Context, svc *proposals.Service, items []AuditEvent) error {
	if Can(identity.EventsPrivate).Check(ctx) == nil {
		return nil
	}
	hidden := map[string]bool{}
	for i, e := range items {
		if e.Target.Kind != "proposal" || e.Target.Name == "" {
			continue
		}
		hide, known := hidden[e.Target.ID]
		if !known {
			p, err := svc.Get(ctx, e.Target.ID)
			if err != nil && apperr.CodeOf(err) != apperr.CodeNotFound {
				return err
			}
			hide = err != nil || masked(ctx, p)
			hidden[e.Target.ID] = hide
		}
		if hide {
			items[i].Target.Name = "Busy"
		}
	}
	return nil
}

// maskProposal shows private events as busy time to those who may not see
// them. Every answer with a proposal goes through it.
func maskProposal(ctx context.Context, p proposals.Proposal) proposals.Proposal {
	if Can(identity.EventsPrivate).Check(ctx) == nil {
		return p
	}
	for i, c := range p.Conflicts {
		if c.Private {
			p.Conflicts[i].Title = "Busy"
		}
	}
	if !masked(ctx, p) {
		return p
	}
	mask := func(e *calendar.Event) *calendar.Event {
		if e == nil {
			return nil
		}
		m := *e
		m.Visibility = calendar.VisibilityPrivate
		m = maskPrivate(m)
		return &m
	}
	p.Original, p.Proposed, p.ClientProposed = mask(p.Original), mask(p.Proposed), mask(p.ClientProposed)
	p.Title = "Busy"
	p.Justification = ""
	p.Request.Event, p.Request.Patch = nil, nil
	if p.LastError != "" {
		p.LastError = withheld
	}
	p.Changes = calendar.Diff(p.Original, p.Proposed)
	return p
}

// maskHistory is the history of a proposal that the caller reads as busy time.
// What a person wrote or the policy said on deciding stays, as in the proposal.
func maskHistory(items []proposals.HistoryEntry) []proposals.HistoryEntry {
	for _, h := range items {
		delete(h.Details, "fields")
		for _, key := range []string{"reason", "error", "warning"} {
			if text, ok := h.Details[key].(string); ok && text != "" && h.Action != "approved" && h.Action != "rejected" {
				h.Details[key] = withheld
			}
		}
	}
	return items
}

// decided answers a decision on the proposal that was before it, masked like a
// read. What is wrong with a change can quote the event, so it is withheld too.
func decided(ctx context.Context, before, p proposals.Proposal, err error) (*Versioned[proposals.Proposal], error) {
	if err != nil {
		if apperr.CodeOf(err) == apperr.CodeInvalid && masked(ctx, before) {
			err = apperr.New(apperr.CodeInvalid, "the change was not accepted; the reason is withheld: the event is private")
		}
		return nil, err
	}
	return versioned(maskProposal(ctx, p), nil)
}

// checkVersion checks If-Match against the proposal's current version and
// returns the proposal at that version.
func checkVersion(ctx context.Context, svc *proposals.Service, in DecisionInput) (proposals.Proposal, error) {
	p, err := svc.Get(ctx, in.ID)
	if err != nil {
		return p, err
	}
	return p, humakit.IfMatch(in.IfMatch, etagOf(p))
}

// AddProposals declares the approval queue.
func AddProposals(ops *Operations, d Proposals) {
	read, review := Can(identity.ProposalsRead), Can(identity.ProposalsReview)
	tags := []string{"Approvals"}
	Add(ops, huma.Operation{OperationID: "list-proposals", Method: http.MethodGet, Path: "/proposals", Summary: "List proposals",
		Description: "Newest first. Every change of an MCP client is a proposal, also the ones a calendar applies without approval.", Tags: tags}, read,
		func(ctx context.Context, in *proposalListInput) (*List[proposals.Proposal], error) {
			f := proposals.Filter{CalendarID: in.Calendar, ClientID: in.Client, From: in.From, To: in.To, Search: in.Q, Before: in.Before, Limit: in.Limit,
				NoPrivate: Can(identity.EventsPrivate).Check(ctx) != nil}
			for _, s := range in.Status {
				f.Statuses = append(f.Statuses, proposals.Status(s))
			}
			items, err := d.Proposals.List(ctx, f)
			for i := range items {
				items[i] = maskProposal(ctx, items[i])
			}
			return listOf(items), err
		})
	Add(ops, huma.Operation{OperationID: "count-proposals", Method: http.MethodGet, Path: "/proposals/counts", Summary: "Count proposals by state", Tags: tags}, read,
		func(ctx context.Context, _ *struct{}) (*proposalCounts, error) {
			c, err := d.Proposals.Counts(ctx)
			return &proposalCounts{Body: c}, err
		})
	Add(ops, huma.Operation{OperationID: "get-proposal", Method: http.MethodGet, Path: "/proposals/{id}", Summary: "Get a proposal",
		Description: "By ID or number.", Tags: tags}, read,
		func(ctx context.Context, in *ByID) (*Versioned[proposals.Proposal], error) {
			p, err := d.Proposals.Get(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			return versioned(maskProposal(ctx, p), nil)
		})
	Add(ops, huma.Operation{OperationID: "get-proposal-history", Method: http.MethodGet, Path: "/proposals/{id}/history", Summary: "What happened to a proposal", Tags: tags}, read,
		func(ctx context.Context, in *ByID) (*List[proposals.HistoryEntry], error) {
			p, err := d.Proposals.Get(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			items, err := d.Proposals.History(ctx, p.ID)
			if masked(ctx, p) {
				items = maskHistory(items)
			}
			return listOf(items), err
		})
	Add(ops, huma.Operation{OperationID: "approve-proposal", Method: http.MethodPost, Path: "/proposals/{id}/approve", Summary: "Approve and apply a proposal",
		Description: "Applies the change at the provider unless the event changed since the proposal was made (then it becomes stale). " +
			"Answers with the proposal in its new state. Without `events:private`, a change that would show a private event, " +
			"or change the guests of one, answers 403.", Tags: tags}, review,
		func(ctx context.Context, in *struct {
			DecisionInput
			Body decisionBody
		}) (*Versioned[proposals.Proposal], error) {
			before, err := checkVersion(ctx, d.Proposals, in.DecisionInput)
			if err != nil {
				return nil, err
			}
			if err := mayShow(ctx, before, proposals.Patch{}); err != nil {
				return nil, err
			}
			p, err := d.Proposals.Approve(ctx, in.ID, before.Version, reviewer(ctx), in.Body.Note)
			return decided(ctx, before, p, err)
		})
	Add(ops, huma.Operation{OperationID: "edit-and-approve-proposal", Method: http.MethodPost, Path: "/proposals/{id}/edit-approve",
		Summary: "Change a proposal, then approve and apply it",
		Description: "For creates and updates. The client's version is kept beside yours. " +
			"Without `events:private`, a result that would show a private event answers 403, and so does a change to the guests of one, " +
			"also one that the client asked for.",
		Tags: tags}, review,
		func(ctx context.Context, in *struct {
			DecisionInput
			Body editApproveBody
		}) (*Versioned[proposals.Proposal], error) {
			before, err := checkVersion(ctx, d.Proposals, in.DecisionInput)
			if err != nil {
				return nil, err
			}
			if err := mayShow(ctx, before, in.Body.Patch); err != nil {
				return nil, err
			}
			p, err := d.Proposals.EditAndApprove(ctx, in.ID, before.Version, reviewer(ctx), in.Body.Patch, in.Body.Note)
			return decided(ctx, before, p, err)
		})
	Add(ops, huma.Operation{OperationID: "reject-proposal", Method: http.MethodPost, Path: "/proposals/{id}/reject", Summary: "Reject a proposal", Tags: tags}, review,
		func(ctx context.Context, in *struct {
			DecisionInput
			Body rejectBody
		}) (*Versioned[proposals.Proposal], error) {
			before, err := checkVersion(ctx, d.Proposals, in.DecisionInput)
			if err != nil {
				return nil, err
			}
			p, err := d.Proposals.Reject(ctx, in.ID, before.Version, reviewer(ctx), in.Body.Reason)
			return decided(ctx, before, p, err)
		})
	Add(ops, huma.Operation{OperationID: "withdraw-proposal", Method: http.MethodPost, Path: "/proposals/{id}/withdraw", Summary: "Withdraw an approved change that waits",
		Description: "For a proposal with `waiting` true. A change that was never attempted is not written and ends as withdrawn. One with an earlier attempt, which may have reached the calendar, ends as failed, says what may be there and can be retried.",
		Tags:        tags}, review,
		func(ctx context.Context, in *DecisionInput) (*Versioned[proposals.Proposal], error) {
			before, err := checkVersion(ctx, d.Proposals, *in)
			if err != nil {
				return nil, err
			}
			p, err := d.Proposals.WithdrawWaiting(ctx, in.ID, before.Version, reviewer(ctx))
			return decided(ctx, before, p, err)
		})
	Add(ops, huma.Operation{OperationID: "retry-proposal", Method: http.MethodPost, Path: "/proposals/{id}/retry", Summary: "Apply a failed proposal again",
		Description: "Without `events:private`, retrying a change that would show a private event, or change the guests of one, answers 403.", Tags: tags}, review,
		func(ctx context.Context, in *ByID) (*Versioned[proposals.Proposal], error) {
			before, err := d.Proposals.Get(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			if err := mayShow(ctx, before, proposals.Patch{}); err != nil {
				return nil, err
			}
			p, err := d.Proposals.Retry(ctx, in.ID, before.Version, reviewer(ctx))
			return decided(ctx, before, p, err)
		})
}

type clientCreated struct {
	Body clients.Created
}

type tokenBody struct {
	Name    string `json:"name" maxLength:"100"`
	TTLDays int    `json:"ttl_days,omitempty" minimum:"0" maximum:"3650" doc:"0: never expires"`
}

type tokenIssued struct {
	Body struct {
		Token string        `json:"token" doc:"Shown only now"`
		Info  clients.Token `json:"info"`
	}
}

type grantsBody struct {
	Grants []clients.GrantInput `json:"grants"`
	// AccountGrants, when present, replaces the account grants too.
	AccountGrants *[]clients.AccountGrantInput `json:"account_grants,omitempty" doc:"Grants of whole accounts, for their calendars without a grant of their own; left out: kept as they are"`
}

type requestsInput struct {
	Client string `query:"client"`
	Limit  int    `query:"limit" minimum:"1" maximum:"500" default:"100"`
}

// AddClients declares MCP client management.
func AddClients(ops *Operations, d Proposals) {
	read, manage := Can(identity.ClientsRead), Can(identity.ClientsManage)
	tags := []string{"MCP clients"}
	Add(ops, huma.Operation{OperationID: "list-mcp-clients", Method: http.MethodGet, Path: "/mcp-clients", Summary: "List MCP clients", Tags: tags}, read,
		func(ctx context.Context, _ *struct{}) (*List[clients.Client], error) {
			items, err := d.Clients.List(ctx)
			return listOf(items), err
		})
	Add(ops, huma.Operation{OperationID: "list-mcp-tools", Method: http.MethodGet, Path: "/mcp-clients/tools", Summary: "Tools a client can be limited to", Tags: tags}, read,
		func(ctx context.Context, _ *struct{}) (*List[string], error) { return listOf(d.Clients.Tools), nil })
	Add(ops, huma.Operation{OperationID: "create-mcp-client", Method: http.MethodPost, Path: "/mcp-clients", Summary: "Add an MCP client",
		Description: "Returns its first token once. A new client sees no calendar until it is granted some.", Tags: tags, DefaultStatus: http.StatusCreated}, manage,
		func(ctx context.Context, in *struct{ Body clients.Input }) (*clientCreated, error) {
			c, err := d.Clients.Create(ctx, in.Body)
			tag(&c.Client)
			return &clientCreated{Body: c}, err
		})
	Add(ops, huma.Operation{OperationID: "get-mcp-client", Method: http.MethodGet, Path: "/mcp-clients/{id}", Summary: "Get an MCP client", Tags: tags}, read,
		func(ctx context.Context, in *ByID) (*Versioned[clients.Client], error) {
			return versioned(d.Clients.Get(ctx, in.ID))
		})
	Add(ops, huma.Operation{OperationID: "update-mcp-client", Method: http.MethodPut, Path: "/mcp-clients/{id}", Summary: "Change an MCP client", Tags: tags}, manage,
		func(ctx context.Context, in *struct {
			ByID
			humakit.IfMatchInput
			Body clients.Input
		}) (*Versioned[clients.Client], error) {
			return versioned(d.Clients.Update(ctx, in.ID, in.Body, matches[clients.Client](in.IfMatchInput)))
		})
	Add(ops, huma.Operation{OperationID: "delete-mcp-client", Method: http.MethodDelete, Path: "/mcp-clients/{id}", Summary: "Remove an MCP client",
		Description: "Revokes its tokens and withdraws its pending proposals.", Tags: tags}, manage,
		func(ctx context.Context, in *ByID) (*struct{}, error) { return nil, d.Clients.Delete(ctx, in.ID) })
	Add(ops, huma.Operation{OperationID: "set-mcp-client-grants", Method: http.MethodPut, Path: "/mcp-clients/{id}/grants", Summary: "Set the calendars a client may use",
		Description: "Replaces every calendar grant, and the account grants when given. A calendar's own grant wins over its account's; " +
			"none keeps one calendar of a granted account from the client. What the client can do is the lower of the grant and the calendar's policy.", Tags: tags}, manage,
		func(ctx context.Context, in *struct {
			ByID
			humakit.IfMatchInput
			Body grantsBody
		}) (*Versioned[clients.Client], error) {
			return versioned(d.Clients.SetGrants(ctx, in.ID, in.Body.Grants, in.Body.AccountGrants, matches[clients.Client](in.IfMatchInput)))
		})
	Add(ops, huma.Operation{OperationID: "issue-mcp-client-token", Method: http.MethodPost, Path: "/mcp-clients/{id}/tokens", Summary: "Issue a token for a client",
		Tags: tags, DefaultStatus: http.StatusCreated}, manage,
		func(ctx context.Context, in *struct {
			ByID
			Body tokenBody
		}) (*tokenIssued, error) {
			raw, info, err := d.Clients.IssueToken(ctx, in.ID, in.Body.Name, time.Duration(in.Body.TTLDays)*24*time.Hour)
			out := &tokenIssued{}
			out.Body.Token, out.Body.Info = raw, info
			return out, err
		})
	Add(ops, huma.Operation{OperationID: "update-mcp-client-token", Method: http.MethodPatch, Path: "/mcp-clients/{id}/tokens/{token}", Summary: "Rename a client token or change its expiry",
		Description: "The token keeps working unchanged; a new expiry counts from now and can revive an expired token.", Tags: tags}, manage,
		func(ctx context.Context, in *struct {
			ByID
			Token string `path:"token"`
			Body  clients.TokenChange
		}) (*struct{ Body clients.Token }, error) {
			t, err := d.Clients.UpdateToken(ctx, in.ID, in.Token, in.Body)
			return &struct{ Body clients.Token }{Body: t}, err
		})
	Add(ops, huma.Operation{OperationID: "revoke-mcp-client-token", Method: http.MethodDelete, Path: "/mcp-clients/{id}/tokens/{token}", Summary: "Revoke a client token", Tags: tags}, manage,
		func(ctx context.Context, in *struct {
			ByID
			Token string `path:"token"`
		}) (*struct{}, error) {
			return nil, d.Clients.RevokeToken(ctx, in.ID, in.Token)
		})
	Add(ops, huma.Operation{OperationID: "list-mcp-requests", Method: http.MethodGet, Path: "/mcp-requests", Summary: "Latest tool calls of MCP clients",
		Description: "Which tool, when and with what outcome; never arguments or results.", Tags: tags}, read,
		func(ctx context.Context, in *requestsInput) (*List[clients.Request], error) {
			items, err := d.Clients.Requests(ctx, in.Client, in.Limit)
			return listOf(items), err
		})
}
