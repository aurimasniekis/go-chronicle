package httpapi

import (
	"net/http"
	"reflect"

	"github.com/danielgtaylor/huma/v2"

	"github.com/aurimasniekis/go-x/auth/webapi"
)

// SSOLinkStart is the answer to starting a link flow.
type SSOLinkStart struct {
	// URL is the provider's authorization URL; the browser navigates to it.
	URL string `json:"url"`
}

// IdentityList lists the signed-in user's linked single sign-on identities.
type IdentityList struct {
	Identities []webapi.IdentityInfo `json:"identities"`
}

// AddSSODocs describes the single sign-on endpoints of the sign-in API (go-x
// auth/webapi, mounted at /auth) in the OpenAPI document. They are served by
// the sign-in API, not by huma: these entries only document them, for the
// web interface's generated types. Without auth.oidc every one answers 404.
func AddSSODocs(ops *Operations) {
	ops.docs = append(ops.docs, func(api huma.API) {
		doc := api.OpenAPI()
		schema := func(t reflect.Type) *huma.Schema { return doc.Components.Schemas.Schema(t, true, "") }
		problem := &huma.Response{Description: "Error", Content: map[string]*huma.MediaType{
			"application/problem+json": {Schema: &huma.Schema{Ref: "#/components/schemas/ProblemError"}},
		}}
		redirect := func(desc string) *huma.Response {
			return &huma.Response{Description: desc, Headers: map[string]*huma.Param{"Location": {Schema: &huma.Schema{Type: "string"}}}}
		}
		str := &huma.Schema{Type: "string"}
		provider := &huma.Param{Name: "provider", In: "path", Required: true, Description: "Provider ID from auth.oidc.id (porch by default), as GET /auth/me lists it.",
			Schema: &huma.Schema{Type: "string", Pattern: "^[a-z0-9][a-z0-9_-]{0,31}$"}}
		query := func(name, desc string) *huma.Param {
			return &huma.Param{Name: name, In: "query", Description: desc, Schema: str}
		}
		session := []map[string][]string{{"session": {}}}
		tags := []string{"Single sign-on"}
		ext := func(class string) map[string]any { return map[string]any{"x-mcp-class": class} }

		doc.AddOperation(&huma.Operation{
			OperationID: "start-sso", Method: http.MethodGet, Path: "/auth/sso/{provider}/start", Tags: tags, Extensions: ext("read"),
			Summary: "Sign in with single sign-on",
			Description: "A browser navigation, not a fetch: it redirects to the identity provider, whose answer comes back to the callback. " +
				"With reauth=1 and a session it reauthenticates the signed-in user instead, which satisfies a reauth_required problem.",
			Parameters: []*huma.Param{provider, query("next", "Local path to open after signing in."), query("reauth", "1 to reauthenticate the signed-in user.")},
			Responses: map[string]*huma.Response{
				"303": redirect("To the identity provider, or to /sign-in?sso_error=<unavailable|rate_limited> when it cannot be reached."),
				"404": problem,
			},
		})
		doc.AddOperation(&huma.Operation{
			OperationID: "finish-sso", Method: http.MethodGet, Path: "/auth/sso/{provider}/callback", Tags: tags, Extensions: ext("write"),
			Summary: "Single sign-on callback",
			Description: "The redirect URI registered at the identity provider: <external_url>/api/v1/auth/sso/<provider>/callback. " +
				"It checks the state, the browser binding and the ID token, then signs in, reauthenticates or links, as the flow started. " +
				"Errors land on /sign-in?sso_error=<failed|denied|unavailable|not_allowed|linked_elsewhere>; the reason is in the audit log.",
			Parameters: []*huma.Param{provider, query("state", ""), query("code", ""), query("iss", ""), query("error", ""), query("error_description", "")},
			Responses:  map[string]*huma.Response{"303": redirect("To the next path, or to /sign-in with sso_error."), "404": problem},
		})
		doc.AddOperation(&huma.Operation{
			OperationID: "link-sso", Method: http.MethodPost, Path: "/auth/sso/{provider}/link", Tags: tags, Extensions: ext("write"), Security: session,
			Summary: "Link a single sign-on identity",
			Description: "Starts a flow that links the identity the provider vouches for to the signed-in user; the browser then navigates to url. " +
				"Needs X-CSRF-Token and a recent sign-in (reauth_required, or mfa_required with two-factor on, otherwise). " +
				"The identity is matched by issuer and subject, never by e-mail address; one linked to another user is refused (sso_error=linked_elsewhere).",
			Parameters: []*huma.Param{provider, query("next", "Local path to open after linking.")},
			Responses: map[string]*huma.Response{
				"200":     {Description: "OK", Content: map[string]*huma.MediaType{"application/json": {Schema: schema(reflect.TypeFor[SSOLinkStart]())}}},
				"default": problem,
			},
		})
		doc.AddOperation(&huma.Operation{
			OperationID: "list-identities", Method: http.MethodGet, Path: "/auth/identities", Tags: tags, Extensions: ext("read"), Security: session,
			Summary: "List my linked single sign-on identities",
			Responses: map[string]*huma.Response{
				"200":     {Description: "OK", Content: map[string]*huma.MediaType{"application/json": {Schema: schema(reflect.TypeFor[IdentityList]())}}},
				"default": problem,
			},
		})
		doc.AddOperation(&huma.Operation{
			OperationID: "unlink-identity", Method: http.MethodDelete, Path: "/auth/identities/{id}", Tags: tags, Extensions: ext("destructive"), Security: session,
			Summary: "Unlink a single sign-on identity",
			Description: "Needs X-CSRF-Token and a recent sign-in. Ends the user's other sessions that signed in through the identity's issuer. " +
				"The only way to sign in to an account without a password cannot be removed (409).",
			Parameters: []*huma.Param{{Name: "id", In: "path", Required: true, Description: "ID from the identity list.", Schema: str}},
			Responses:  map[string]*huma.Response{"204": {Description: "No Content"}, "default": problem},
		})
	})
}
