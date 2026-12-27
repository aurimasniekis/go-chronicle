package httpapi

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/humakit"

	"github.com/aurimasniekis/go-chronicle/internal/identity"
)

// List is a complete, unpaged collection.
type List[T any] struct {
	Body struct {
		Items []T `json:"items"`
	}
}

func listOf[T any](items []T) *List[T] {
	out := &List[T]{}
	for i := range items {
		tag(&items[i])
	}
	out.Body.Items = items
	return out
}

// tag fills the etag field of a resource that has one (humakit.ETagField),
// so a client can send it as If-Match without fetching the item again.
func tag[T any](v *T) {
	if t, ok := any(v).(interface{ SetETag(string) }); ok {
		t.SetETag(etagOf(*v))
	}
}

// Versioned is a resource with the entity tag a later update must name.
type Versioned[T any] struct {
	ETag string `header:"ETag"`
	Body T
}

func versioned[T any](v T, err error) (*Versioned[T], error) {
	if err != nil {
		return nil, err
	}
	tag(&v)
	return &Versioned[T]{ETag: etagOf(v), Body: v}, nil
}

// versionOf is a resource whose version covers less than all of it, such as
// a trigger, whose firing does not change what an edit is based on.
type versionOf interface{ VersionOf() any }

func etagOf(v any) string {
	if o, ok := v.(versionOf); ok {
		return humakit.ETag(o.VersionOf())
	}
	return humakit.ETag(v)
}

// matches returns the check that the stored resource is the one the caller
// based its update on.
func matches[T any](in humakit.IfMatchInput) func(T) error {
	return func(cur T) error { return humakit.IfMatch(in.IfMatch, etagOf(cur)) }
}

type ByID struct {
	ID string `path:"id"`
}

type userBody struct {
	Username    string      `json:"username" maxLength:"64"`
	DisplayName string      `json:"display_name,omitempty" maxLength:"200"`
	Roles       []rbac.Role `json:"roles" doc:"viewer, operator, editor or admin"`
	Disabled    bool        `json:"disabled,omitempty"`
	Password    string      `json:"password,omitempty" writeOnly:"true" doc:"Sets a new password. Leave out to keep it, or for an account that signs in with SSO only."`
}

func (b userBody) input() identity.UserInput {
	return identity.UserInput{Username: b.Username, DisplayName: b.DisplayName, Roles: b.Roles, Disabled: b.Disabled, Password: b.Password}
}

// AddUsers declares account administration.
func AddUsers(ops *Operations, users *identity.Users) {
	manage, tags := Can(identity.UsersManage), []string{"Users"}
	Add(ops, huma.Operation{OperationID: "list-users", Method: http.MethodGet, Path: "/users", Summary: "List users", Tags: tags}, manage,
		func(ctx context.Context, _ *struct{}) (*List[identity.User], error) {
			items, err := users.List(ctx)
			return listOf(items), err
		})
	Add(ops, huma.Operation{OperationID: "get-user", Method: http.MethodGet, Path: "/users/{id}", Summary: "Get a user", Tags: tags}, manage,
		func(ctx context.Context, in *ByID) (*Versioned[identity.User], error) {
			return versioned(users.Get(ctx, in.ID))
		})
	Add(ops, huma.Operation{OperationID: "create-user", Method: http.MethodPost, Path: "/users", Summary: "Create a user", Tags: tags, DefaultStatus: http.StatusCreated}, manage,
		func(ctx context.Context, in *struct{ Body userBody }) (*Versioned[identity.User], error) {
			return versioned(users.Create(ctx, in.Body.input()))
		})
	Add(ops, huma.Operation{OperationID: "update-user", Method: http.MethodPut, Path: "/users/{id}", Summary: "Update a user",
		Description: "A new password or disabling the account ends its sessions and revokes its API tokens for good. " +
			"Disabling it also turns off the MCP clients and webhooks it created (`created_by`); enabling it again leaves them off.", Tags: tags}, manage,
		func(ctx context.Context, in *struct {
			ByID
			humakit.IfMatchInput
			Body userBody
		}) (*Versioned[identity.User], error) {
			return versioned(users.Update(ctx, in.ID, in.Body.input(), matches[identity.User](in.IfMatchInput)))
		})
	Add(ops, huma.Operation{OperationID: "delete-user", Method: http.MethodDelete, Path: "/users/{id}", Summary: "Delete a user",
		Description: "Ends its sessions, revokes its API tokens and turns off the MCP clients and webhooks it created (`created_by`).", Tags: tags}, manage,
		func(ctx context.Context, in *ByID) (*struct{}, error) { return nil, users.Delete(ctx, in.ID) })
	Add(ops, huma.Operation{OperationID: "reset-user-two-factor", Method: http.MethodPost, Path: "/users/{id}/reset-two-factor",
		Summary: "Turn a user's second factor off", Description: "Ends the user's sessions and revokes their API tokens for good.", Tags: tags}, manage,
		func(ctx context.Context, in *ByID) (*struct{}, error) { return nil, users.ResetTwoFactor(ctx, in.ID) })
}
