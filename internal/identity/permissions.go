// Package identity holds people who sign in to Chronicle, their roles and
// what each role may do. MCP clients are not people: they live in package
// clients and never hold these permissions.
package identity

import "github.com/aurimasniekis/go-x/auth/rbac"

// Domain is the only RBAC domain: Chronicle has no tenants.
const Domain = "chronicle"

// Permissions. Every API operation names exactly one.
//
//nolint:gochecknoglobals // read-only definitions
var (
	// CalendarsRead shows calendars, accounts and events (private events
	// as busy blocks).
	CalendarsRead = rbac.Permission{Object: "calendars", Action: "read"}
	// EventsPrivate shows the details of events marked private.
	EventsPrivate = rbac.Permission{Object: "events", Action: "private"}
	// CalendarsManage sets aliases, policies, publishing and sync.
	CalendarsManage = rbac.Permission{Object: "calendars", Action: "manage"}
	// AccountsManage connects, edits and removes provider accounts.
	AccountsManage = rbac.Permission{Object: "accounts", Action: "manage"}
	// ProposalsRead lists proposals and their history.
	ProposalsRead = rbac.Permission{Object: "proposals", Action: "read"}
	// ProposalsReview approves, edits and rejects proposals.
	ProposalsReview = rbac.Permission{Object: "proposals", Action: "review"}
	ClientsRead     = rbac.Permission{Object: "clients", Action: "read"}
	ClientsManage   = rbac.Permission{Object: "clients", Action: "manage"}
	PublishingRead  = rbac.Permission{Object: "publishing", Action: "read"}
	// PublishingManage configures Pulse, webhooks and subscriptions.
	PublishingManage = rbac.Permission{Object: "publishing", Action: "manage"}
	SettingsRead     = rbac.Permission{Object: "settings", Action: "read"}
	SettingsManage   = rbac.Permission{Object: "settings", Action: "manage"}
	UsersManage      = rbac.Permission{Object: "users", Action: "manage"}
	AuditRead        = rbac.Permission{Object: "audit", Action: "read"}
	// Terralink lets an API token manage configuration through TerraLink.
	Terralink = rbac.Permission{Object: "terralink", Action: "manage"}
)

// Roles, from weakest to strongest.
const (
	RoleViewer   rbac.Role = "viewer"
	RoleReviewer rbac.Role = "reviewer"
	RoleManager  rbac.Role = "manager"
	RoleAdmin    rbac.Role = "admin"
)

// Policy returns the permissions of every role.
func Policy() rbac.Policy {
	viewer := []rbac.Permission{CalendarsRead, ProposalsRead}
	reviewer := append([]rbac.Permission{ProposalsReview, EventsPrivate}, viewer...)
	manager := append([]rbac.Permission{
		CalendarsManage, AccountsManage, ClientsRead, ClientsManage, PublishingRead, PublishingManage, SettingsRead, AuditRead,
	}, reviewer...)
	return rbac.Policy{
		Roles: map[rbac.Role][]rbac.Permission{
			RoleViewer:   viewer,
			RoleReviewer: reviewer,
			RoleManager:  manager,
			RoleAdmin:    {{Object: "*", Action: "*"}},
		},
		Order: []rbac.Role{RoleViewer, RoleReviewer, RoleManager, RoleAdmin},
	}
}

// ValidRole reports whether r is a role of the policy.
func ValidRole(r rbac.Role) bool {
	_, ok := Policy().Roles[r]
	return ok
}
