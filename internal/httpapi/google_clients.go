package httpapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/humakit"

	"github.com/aurimasniekis/go-chronicle/internal/identity"
	"github.com/aurimasniekis/go-chronicle/internal/settings"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// googleClientBody is a stored Google client to create or replace; the
// name is in the path.
type googleClientBody struct {
	Label             string `json:"label,omitempty" maxLength:"100" doc:"Shown when connecting an account; default: the name"`
	ClientID          string `json:"client_id" maxLength:"512"`
	ClientSecret      string `json:"client_secret,omitempty" writeOnly:"true" maxLength:"512" doc:"Required for a new client; leave out to keep the stored one"`
	ClearClientSecret bool   `json:"clear_client_secret,omitempty" writeOnly:"true" doc:"Refused while accounts use the client"`
}

// GoogleClientName is the path parameter of one Google client.
type GoogleClientName struct {
	Name string `path:"name" maxLength:"32" doc:"The client's name: default, one of google.clients in the configuration, or a stored one"`
}

// GoogleClientChoice is a Google client someone connecting an account may
// pick: no client ID, no secret.
type GoogleClientChoice struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Ready bool   `json:"ready" doc:"It has a client ID and a secret, so it can be used to connect"`
}

// addGoogleClientChoices declares the list of clients to connect with, for
// whoever may connect accounts.
func addGoogleClientChoices(ops *Operations, st *store.Store) {
	Add(ops, huma.Operation{OperationID: "list-google-connection-clients", Method: http.MethodGet, Path: "/accounts/google/clients",
		Summary: "List the Google clients to connect with", Description: "Name, label and readiness of every Google OAuth client; " +
			"pass a ready one's name to start-google-connection.", Tags: []string{"Accounts"}}, Can(identity.AccountsManage),
		func(ctx context.Context, _ *struct{}) (*List[GoogleClientChoice], error) {
			all, err := settings.EffectiveGoogleClients(ctx, st)
			if err != nil {
				return nil, err
			}
			out := make([]GoogleClientChoice, 0, len(all))
			for _, c := range all {
				out = append(out, GoogleClientChoice{Name: c.Name, Label: c.Label, Ready: c.Ready()})
			}
			return listOf(out), nil
		})
}

// addGoogleClients declares the Google OAuth clients of Settings → Google;
// changed runs after a client is stored or removed (the connector's cached
// clients are dropped).
func addGoogleClients(ops *Operations, st *store.Store, changed func()) {
	read, manage, tags := Can(identity.SettingsRead), Can(identity.SettingsManage), []string{"Settings"}
	Add(ops, huma.Operation{OperationID: "list-google-clients", Method: http.MethodGet, Path: "/settings/google/clients", Summary: "List the Google OAuth clients",
		Description: "The default client (the google section), the configuration's google.clients and the stored ones, with the number of accounts each connected.",
		Tags:        tags}, read,
		func(ctx context.Context, _ *struct{}) (*List[settings.GoogleClientView], error) {
			all, err := settings.EffectiveGoogleClients(ctx, st)
			return listOf(all), err
		})
	Add(ops, huma.Operation{OperationID: "get-google-client", Method: http.MethodGet, Path: "/settings/google/clients/{name}", Summary: "Get a Google OAuth client", Tags: tags}, read,
		func(ctx context.Context, in *GoogleClientName) (*Versioned[settings.GoogleClientView], error) {
			v, ok, err := settings.GoogleClientByName(ctx, st, in.Name)
			if err == nil && !ok {
				err = apperr.New(apperr.CodeNotFound, "Google client %q not found", in.Name)
			}
			return versioned(v, err)
		})
	Add(ops, huma.Operation{OperationID: "put-google-client", Method: http.MethodPut, Path: "/settings/google/clients/{name}", Summary: "Create or replace a stored Google OAuth client",
		Description: "The name is fixed for good. Replacing an existing client needs If-Match. Its client_id cannot change while accounts use it; " +
			"a new secret can. The default client and the configuration's clients are refused (422).", Tags: tags}, manage,
		func(ctx context.Context, in *struct {
			GoogleClientName
			humakit.IfMatchInput
			Body googleClientBody
		}) (*Versioned[settings.GoogleClientView], error) {
			b := in.Body
			v, err := settings.PutGoogleClient(ctx, st, settings.GoogleClientInput{Name: strings.TrimSpace(in.Name), Label: b.Label, ClientID: b.ClientID,
				ClientSecret: b.ClientSecret, ClearClientSecret: b.ClearClientSecret},
				func(cur *settings.GoogleClientView) error {
					if cur == nil {
						// A create has nothing to match; an If-Match means the caller
						// expects a client that is not there.
						if strings.TrimSpace(in.IfMatch) != "" {
							return apperr.New(apperr.CodePrecondition, "Google client %q does not exist: If-Match cannot match", in.Name)
						}
						return nil
					}
					return matches[settings.GoogleClientView](in.IfMatchInput)(*cur)
				})
			if err == nil && changed != nil {
				changed()
			}
			return versioned(v, err)
		})
	Add(ops, huma.Operation{OperationID: "delete-google-client", Method: http.MethodDelete, Path: "/settings/google/clients/{name}", Summary: "Remove a stored Google OAuth client",
		Description: "Refused (409) while accounts use it: reconnect them with another client or remove them first.", Tags: tags}, manage,
		func(ctx context.Context, in *GoogleClientName) (*struct{}, error) {
			if err := settings.DeleteGoogleClient(ctx, st, in.Name, nil); err != nil {
				return nil, err
			}
			if changed != nil {
				changed()
			}
			return nil, nil
		})
}
