// Package terralink is Chronicle's TerraLink Link: Terraform manages calendar
// policies, MCP clients, webhooks and settings through the same services as
// the API, with the caller's API token and permissions.
//
// Accounts (the OAuth or CalDAV connections calendars come from) are not
// managed here: connecting one needs a person at a consent screen. Calendars
// are discovered from accounts, so Terraform adopts and configures them; it
// never creates or removes one.
package terralink

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/auth/webapi"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"

	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/clients"
	"github.com/aurimasniekis/go-chronicle/internal/identity"
	"github.com/aurimasniekis/go-chronicle/internal/publish"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// Prefix is where the gateway is served.
const Prefix = "/terralink"

// Discovery is where the gateway describes the Links it serves.
const Discovery = protocol.WellKnownPath

// Version is the contract's version. Any change to the definitions,
// including their documentation, is a new contract: raise it then.
const Version = "1.1.0"

// Hooks run after a change, as the API's do.
type Hooks struct {
	// Calendars runs after a calendar's configuration changed (the
	// syncer's wake-up).
	Calendars func()
	// Providers runs after the Google or CalDAV settings changed.
	Providers func()
	// Pulse runs after the Pulse settings changed.
	Pulse func()
	// Sync runs after the synchronization settings changed.
	Sync func()
}

// Services are what the Link's handlers call.
type Services struct {
	Store *store.Store
	// Access confirms the caller of an operation once its request has arrived.
	Access    *identity.Store
	Catalog   *catalog.Catalog
	Clients   *clients.Service
	Webhooks  *publish.Webhooks
	Publisher *publish.Publisher
	Hooks     Hooks
	Log       *slog.Logger
	// Allow checks the caller's permission and returns the context of the
	// operation's writes; nil: the signed-in principal's, who also needs
	// terralink:manage, both confirmed by Access before the operation answers
	// and again by each write (store.Store.Tx).
	Allow func(ctx context.Context, perm rbac.Permission) (context.Context, error)
}

// New defines and freezes the Link.
func New(s Services) (*link.Frozen, error) {
	if s.Log == nil {
		s.Log = slog.New(slog.DiscardHandler)
	}
	l := link.New(link.Info{
		ID:      "chronicle",
		Name:    "Chronicle",
		Version: Version,
		Summary: "Manages Chronicle's calendar policies, MCP clients, webhooks and settings.",
		DescriptionMD: "Chronicle connects calendar accounts and lets AI agents reach them through MCP, within the policies its owner sets. " +
			"This Link manages what the web app's Calendars, MCP Clients, Webhooks and Settings pages manage, with the same checks, " +
			"permissions and audit log. Accounts are connected in the web app: Terraform configures the calendars they bring.",
		AuthNotesMD: "Create an API token in Chronicle under Settings → API Tokens and send it as " +
			"`Authorization: Bearer <token>` in the provider block's `headers`. The token needs `terralink:manage`, and the " +
			"permission of what it changes: calendars `calendars:manage`, MCP clients `clients:manage`, webhooks and the Pulse " +
			"settings `publishing:manage`, other settings `settings:manage` (and the matching `:read` permissions to refresh).",
	})
	h := &handlers{s: s}
	for _, r := range []struct {
		name string
		def  schema.Resource
		impl resource
	}{
		{"account", accountSchema(), &accountHandler{h}},
		{"calendar", calendarSchema(), &calendarHandler{h}},
		{"mcp_client", clientSchema(), &clientHandler{h}},
		{"webhook", webhookSchema(), &webhookHandler{h}},
		{"settings", settingsSchema(), &settingsHandler{h}},
		{"google_client", googleClientSchema(), &googleClientHandler{h}},
	} {
		if err := l.Resource(r.name, r.def, r.impl); err != nil {
			return nil, err
		}
	}
	for _, d := range []struct {
		name string
		def  schema.DataSource
		impl link.DataSourceHandler
	}{
		{"calendars", calendarsSchema(), &calendarsSource{h}},
		{"accounts", accountsSchema(), &accountsSource{h}},
	} {
		if err := l.DataSource(d.name, d.def, d.impl); err != nil {
			return nil, err
		}
	}
	return l.Freeze()
}

// public says whether a request is for discovery or the schema, which
// describe the API, hold no data, and Terraform fetches before it has a token.
func public(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	p := r.URL.Path
	return p == Discovery || strings.HasPrefix(p, Prefix+"/v1/links/") && (strings.HasSuffix(p, "/schema") || strings.Contains(p, "/schemas/"))
}

// Handler serves the gateway under Prefix and its discovery document. Put it
// behind Chronicle's authentication: discovery and the schema are open, and
// everything else needs a signed-in caller, whose permissions each operation
// checks.
func Handler(frozen *link.Frozen, log *slog.Logger) (http.Handler, error) {
	g, err := gateway.New([]*link.Frozen{frozen}, gateway.WithLogger(log))
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !public(r) {
			if _, ok := webapi.PrincipalFrom(r.Context()); !ok {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("WWW-Authenticate", "Bearer")
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(protocol.ErrorResponse{Diagnostics: []protocol.Diagnostic{{
					Severity: "error", Code: protocol.CodeUnauthenticated,
					Summary: "Send a Chronicle API token",
					Detail:  "Create one with terralink:manage under Settings → API Tokens and put Authorization = \"Bearer <token>\" in the provider's headers.",
				}}})
				return
			}
		}
		g.ServeHTTP(w, r)
	}), nil
}

type resource interface {
	link.ResourceHandler
	link.Importer
}

type handlers struct{ s Services }

// allow is Services.Allow. Every handler calls it before it looks anything up,
// and after the gateway has read the request body, which may take long.
func (h *handlers) allow(ctx context.Context, perm rbac.Permission) (context.Context, error) {
	if h.s.Allow != nil {
		return h.s.Allow(ctx, perm)
	}
	if err := allow(ctx, perm); err != nil {
		return ctx, err
	}
	writes := store.ForCaller(ctx, identity.Terralink, perm)
	// The access as stored is confirmed before the operation answers anything:
	// reading has no write transaction, and a write is looked up and checked
	// before it gets to its own, which confirms the caller again.
	if err := h.confirm(ctx, identity.Terralink, perm); err != nil {
		if perm.Action != identity.CalendarsRead.Action {
			h.s.Store.RecordRefusal(writes, "terralink.request", err)
		}
		return ctx, h.fail(ctx, "confirm the caller", err, nil)
	}
	return writes, nil
}

// confirm checks, as stored now, that the caller holds every permission in
// need, deciding as for a write.
func (h *handlers) confirm(ctx context.Context, need ...rbac.Permission) error {
	if h.s.Access == nil {
		return errors.New("terralink: the caller cannot be confirmed: Access is not set")
	}
	return h.s.Store.ReadTx(ctx, "terralink.access", func(tx *sqlitedb.Tx) error {
		return h.s.Access.Authorize(ctx, tx, need)
	})
}

// allow checks the permission of the signed-in principal, who must also hold
// terralink:manage: a token made for scripts does not manage configuration
// through Terraform unless it was given that.
func allow(ctx context.Context, perm rbac.Permission) error {
	p, ok := webapi.PrincipalFrom(ctx)
	switch {
	case !ok:
		return link.Errorf(protocol.CodeUnauthenticated, "send a Chronicle API token as Authorization: Bearer <token>")
	case p.Limited:
		return link.Errorf(protocol.CodeUnauthenticated, "the session's second factor is missing")
	case !p.Can(identity.Terralink):
		return link.Errorf(protocol.CodePermissionDenied, "the API token lacks the permission %s", identity.Terralink)
	case !p.Can(perm):
		return link.Errorf(protocol.CodePermissionDenied, "the API token lacks the permission %s", perm)
	}
	return nil
}

// fail turns a service error into the protocol's: field errors point at the
// attribute they concern, and unexpected errors are logged, not shown.
func (h *handlers) fail(ctx context.Context, what string, err error, attrs map[string]*schema.Attribute) error {
	if err == nil {
		return nil
	}
	var le *link.Error
	if errors.As(err, &le) {
		return err
	}
	var ae *apperr.Error
	if !errors.As(err, &ae) {
		h.s.Log.ErrorContext(ctx, "terralink: "+what, "error", err)
		return err
	}
	switch ae.Code {
	case apperr.CodeNotFound:
		return link.NotFound("%s", ae.Message)
	case apperr.CodeAlreadyExists, apperr.CodeConflict, apperr.CodePrecondition:
		return link.Conflict("%s", ae.Message)
	case apperr.CodeForbidden:
		return link.Errorf(protocol.CodePermissionDenied, "%s", ae.Message)
	case apperr.CodeUnauthenticated:
		return link.Errorf(protocol.CodeUnauthenticated, "%s", ae.Message)
	case apperr.CodeInvalid:
		if len(ae.Fields) > 0 {
			f := ae.Fields[0]
			var more []string
			for _, o := range ae.Fields[1:] {
				more = append(more, o.Field+": "+o.Message)
			}
			return link.InvalidArgument(path(f.Field, attrs), f.Field+": "+f.Message, strings.Join(more, "\n"))
		}
		return link.InvalidArgument("", ae.Message, "")
	}
	h.s.Log.ErrorContext(ctx, "terralink: "+what, "error", err)
	return err
}

// path is the attribute a service's field name concerns, such as
// /publishing for publishing.privacy, or none when the Link has no such
// attribute.
func path(field string, attrs map[string]*schema.Attribute) string {
	top := field
	if i := strings.IndexAny(top, ".["); i >= 0 {
		top = top[:i]
	}
	if _, ok := attrs[top]; ok {
		return "/" + top
	}
	return ""
}

// decodeStrict reads JSON into v, refusing unknown keys, for JSON attributes.
func decodeStrict(raw string, v any) error {
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.More() {
		return errors.New("text after the JSON value")
	}
	return nil
}

// canonical is a value's JSON with sorted keys and no spacing, to compare.
func canonical(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	var any any
	if json.Unmarshal(b, &any) != nil {
		return string(b)
	}
	out, _ := json.Marshal(any) // maps marshal with sorted keys
	return string(out)
}

// str is an optional string attribute: null for an empty value.
func str(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func deref64(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}

func ptr[T any](v T) *T { return &v }

// optionalList is an optional collection attribute: null while the
// configuration has none and the server has none either.
func optionalList[T any](server []T, prior []T) []T {
	if len(server) == 0 && prior == nil {
		return nil
	}
	if server == nil {
		return []T{}
	}
	return server
}

// configDecoder is the configuration of a request, for write-only values.
type configDecoder interface{ Decode(any) error }
