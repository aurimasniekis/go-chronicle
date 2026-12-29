package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/audit"
	"github.com/aurimasniekis/go-x/auditchain"
	"github.com/aurimasniekis/go-x/buildinfo"
	"github.com/aurimasniekis/go-x/health"
	"github.com/aurimasniekis/go-x/humakit"

	"github.com/aurimasniekis/go-chronicle/internal/identity"
	"github.com/aurimasniekis/go-chronicle/internal/proposals"
	"github.com/aurimasniekis/go-chronicle/internal/publish"
)

// AuditEvent is an entry of the audit log.
type AuditEvent struct {
	Seq int64 `json:"seq"`
	audit.Event
}

type auditQuery struct {
	humakit.PageParams
	Action     string    `query:"action" doc:"Exact action, such as user.update"`
	ActorID    string    `query:"actor_id"`
	TargetKind string    `query:"target_kind"`
	TargetID   string    `query:"target_id"`
	Outcome    string    `query:"outcome" enum:"success,failure,denied"`
	Since      time.Time `query:"since"`
	Until      time.Time `query:"until"`
}

// auditPage returns the newest events before the cursor. The log pages by time
// only, so the query includes the cursor's own microsecond and what was
// already shown is dropped by sequence number.
func auditPage(ctx context.Context, log *auditchain.Store, in *auditQuery) (humakit.Page[AuditEvent], error) {
	var page humakit.Page[AuditEvent]
	key, id, err := in.After()
	if err != nil {
		return page, err
	}
	f := auditchain.Filter{
		Action: in.Action, ActorID: in.ActorID, TargetKind: in.TargetKind, TargetID: in.TargetID,
		Outcome: audit.Outcome(in.Outcome), Since: in.Since, Until: in.Until, Newest: true,
	}
	before := int64(0)
	if id != "" {
		us, err1 := strconv.ParseInt(key, 10, 64)
		seq, err2 := strconv.ParseInt(id, 10, 64)
		if err1 != nil || err2 != nil {
			return page, apperr.New(apperr.CodeInvalid, "the cursor is not valid")
		}
		before, f.Until = seq, time.UnixMicro(us+1)
	}
	rows := []AuditEvent{}
	for f.Limit = 2*in.Size() + 2; ; f.Limit *= 2 {
		recs, err := log.Query(ctx, f)
		if err != nil {
			return page, err
		}
		rows = rows[:0]
		for _, r := range recs {
			if before == 0 || r.Seq < before {
				rows = append(rows, AuditEvent{Seq: r.Seq, Event: r.Event})
			}
		}
		if len(rows) > in.Size() || len(recs) < f.Limit || f.Limit >= auditchain.MaxQueryLimit {
			break
		}
	}
	if len(rows) > in.Size()+1 {
		rows = rows[:in.Size()+1]
	}
	return humakit.Paginate(rows, in.Size(), func(e AuditEvent) (string, string) {
		return strconv.FormatInt(e.Time.UnixMicro(), 10), strconv.FormatInt(e.Seq, 10)
	}), nil
}

// maskAddresses names webhook addresses by scheme and host for those who may
// not manage webhooks.
func maskAddresses(ctx context.Context, items []AuditEvent) {
	if managesWebhooks(ctx) {
		return
	}
	for _, e := range items {
		if addr, ok := e.Details["url"].(string); ok && e.Target.Kind == "webhook" {
			e.Details["url"] = publish.OriginOf(addr)
		}
	}
}

// AddSystem declares version, health and audit log.
func AddSystem(ops *Operations, info buildinfo.Info, checker *health.Checker, log *auditchain.Store, props *proposals.Service) {
	tags := []string{"System"}
	Add(ops, huma.Operation{OperationID: "get-version", Method: http.MethodGet, Path: "/version", Summary: "Server version", Tags: tags}, SignedIn(),
		func(context.Context, *struct{}) (*struct{ Body buildinfo.Info }, error) {
			return &struct{ Body buildinfo.Info }{info}, nil
		})
	Add(ops, huma.Operation{OperationID: "get-health", Method: http.MethodGet, Path: "/health", Summary: "Health checks with details", Tags: tags}, Can(identity.SettingsRead),
		func(ctx context.Context, _ *struct{}) (*struct{ Body health.Report }, error) {
			return &struct{ Body health.Report }{checker.Evaluate(ctx)}, nil
		})
	Add(ops, huma.Operation{OperationID: "list-audit-events", Method: http.MethodGet, Path: "/audit-events", Summary: "List audit events, newest first",
		Description: "Without `events:private`, entries about a proposal for a private event, or about a proposal that no longer exists, are named `Busy`. " +
			"Without `publishing:manage`, entries about a webhook give its address as scheme and host.", Tags: tags}, Can(identity.AuditRead),
		func(ctx context.Context, in *auditQuery) (*struct{ Body humakit.Page[AuditEvent] }, error) {
			page, err := auditPage(ctx, log, in)
			if err == nil {
				err = maskAudit(ctx, props, page.Items)
			}
			maskAddresses(ctx, page.Items)
			return &struct{ Body humakit.Page[AuditEvent] }{page}, err
		})
	Add(ops, huma.Operation{OperationID: "verify-audit-log", Method: http.MethodPost, Path: "/audit-events/verify", Summary: "Check the audit log for tampering", Tags: tags}, Can(identity.AuditRead),
		func(ctx context.Context, _ *struct{}) (*struct{ Body auditchain.Result }, error) {
			res, err := log.Verify(ctx)
			return &struct{ Body auditchain.Result }{res}, err
		})
}
