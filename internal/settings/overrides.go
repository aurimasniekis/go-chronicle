package settings

import (
	"context"
	"strings"

	"github.com/aurimasniekis/go-x/apperr"

	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// Overrides are the values the bootstrap configuration fixes. A field set
// there wins over the stored setting: the effective section shows it, lists
// it in its managed_fields and refuses to change it.
//
// To make another section configurable (Pulse, say), add its override type
// here, one case to apply, one to guard, and its names to the config; no
// reader changes: they all use Effective and EffectiveSecret.
type Overrides struct {
	Google GoogleOverrides
}

// GoogleOverrides are the Google OAuth client fields set by configuration;
// an empty one is not managed. Env names are for messages only.
type GoogleOverrides struct {
	ClientID     string
	ClientSecret string
}

// Managed field names, as they appear in managed_fields.
const (
	FieldClientID     = "client_id"
	FieldClientSecret = "client_secret"
)

// SetOverrides installs the configuration's overrides on the store. Call it
// once, before the store is used by readers.
func SetOverrides(st *store.Store, o Overrides) { st.Overrides = &o }

func overridesOf(st *store.Store) Overrides {
	if o, ok := st.Overrides.(*Overrides); ok && o != nil {
		return *o
	}
	return Overrides{}
}

// Effective reads a section with the configuration's overrides applied.
// The stored value is untouched. Use it wherever a section is acted on or
// shown; Get is the stored value only.
func Effective[T Section](ctx context.Context, st *store.Store) (T, error) {
	v, err := Get[T](ctx, st.Read())
	if err != nil {
		return v, err
	}
	ov := overridesOf(st)
	switch p := any(&v).(type) {
	case *Google:
		if ov.Google.ClientID != "" {
			p.ClientID = ov.Google.ClientID
			p.Managed = append(p.Managed, FieldClientID)
		}
		if ov.Google.ClientSecret != "" {
			p.HasClientSecret = true
			p.Managed = append(p.Managed, FieldClientSecret)
		}
	}
	return v, nil
}

// EffectiveSecret is Secret with the configuration's overrides applied.
func EffectiveSecret[T Section](ctx context.Context, st *store.Store) (string, error) {
	ov := overridesOf(st)
	switch any(*new(T)).(type) {
	case Google:
		if ov.Google.ClientSecret != "" {
			return ov.Google.ClientSecret, nil
		}
	}
	return Secret[T](ctx, st)
}

// Guard refuses a change to a field the configuration manages and puts the
// stored values back in those fields, so a round trip of the effective
// section does not copy the override into the database. The error names the
// field and says where it is set; it never contains a value.
func Guard[T Section](ctx context.Context, st *store.Store, v *T) error {
	ov := overridesOf(st)
	switch p := any(v).(type) {
	case *Google:
		stored, err := Get[Google](ctx, st.Read())
		if err != nil {
			return err
		}
		var refused []string
		if ov.Google.ClientID != "" {
			if id := strings.TrimSpace(p.ClientID); id != "" && id != ov.Google.ClientID && id != stored.ClientID {
				refused = append(refused, "client_id is set by CHRONICLE_GOOGLE_CLIENT_ID")
			}
			p.ClientID = stored.ClientID
		}
		if ov.Google.ClientSecret != "" {
			if strings.TrimSpace(p.ClientSecret) != "" || p.ClearClientSecret {
				refused = append(refused, "client_secret is set by CHRONICLE_GOOGLE_CLIENT_SECRET or CHRONICLE_GOOGLE_CLIENT_SECRET_FILE")
			}
		}
		p.Managed = nil
		if len(refused) > 0 {
			return apperr.New(apperr.CodeInvalid, "managed by configuration, not changeable here: %s", strings.Join(refused, "; "))
		}
	}
	return nil
}
