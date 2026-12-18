package settings

import (
	"context"
	"fmt"
	"strings"

	"github.com/aurimasniekis/go-x/apperr"

	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// Overrides are the values the bootstrap configuration fixes. A field set
// there wins over the stored setting: the effective section shows it, lists
// it in its managed_fields and refuses to change it.
//
// To make another section configurable, add its override type here, one case
// to Apply, one to EffectiveSecret (when it has a secret) and one to Guard,
// and its names to the config; no reader changes: they all use Effective and
// EffectiveSecret.
type Overrides struct {
	Google GoogleOverrides
	// GoogleClients are the clients of google.clients: whole clients that
	// are managed, never stored. Names are unique, "default" excluded.
	GoogleClients []GoogleClientOverride
	Pulse         PulseOverrides
}

// GoogleOverrides are the Google OAuth client fields set by configuration;
// an empty one is not managed. Env names are for messages only.
type GoogleOverrides struct {
	ClientID     string
	ClientSecret string
}

// PulseOverrides are the Pulse connection fields set by configuration; an
// empty one is not managed. A URL also turns publishing on. Credentials are
// the decoded .creds file and CA the PEM, both already read.
type PulseOverrides struct {
	URL, Credentials, CA, Prefix string
}

// NewPulseOverrides checks what the configuration gives for Pulse with the
// rules of the stored settings. Errors never contain the credentials.
func NewPulseOverrides(url, creds, ca, prefix string) (PulseOverrides, error) {
	o := PulseOverrides{URL: strings.TrimSpace(url), Credentials: creds, CA: strings.TrimSpace(ca), Prefix: strings.TrimSpace(prefix)}
	chk := Default[Pulse]()
	chk.Enabled, chk.Credentials, chk.CA = true, o.Credentials, o.CA
	if o.URL != "" {
		chk.URL = o.URL
	}
	if o.Prefix != "" {
		chk.Prefix = o.Prefix
	}
	if err := validate(chk); err != nil {
		return PulseOverrides{}, fmt.Errorf("pulse configuration: %w", err)
	}
	return o, nil
}

// Managed field names, as they appear in managed_fields.
const (
	FieldClientID     = "client_id"
	FieldClientSecret = "client_secret"

	FieldEnabled     = "enabled"
	FieldURL         = "url"
	FieldPrefix      = "prefix"
	FieldCA          = "ca"
	FieldCredentials = "credentials"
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
	return Apply(st, v), nil
}

// Apply puts the configuration's overrides on a section already read, for
// readers inside a transaction.
func Apply[T Section](st *store.Store, v T) T {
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
	case *Pulse:
		if ov.Pulse.URL != "" {
			p.URL, p.Enabled = ov.Pulse.URL, true
			p.Managed = append(p.Managed, FieldEnabled, FieldURL)
		}
		if ov.Pulse.Prefix != "" {
			p.Prefix = ov.Pulse.Prefix
			p.Managed = append(p.Managed, FieldPrefix)
		}
		if ov.Pulse.CA != "" {
			p.CA = ov.Pulse.CA
			p.Managed = append(p.Managed, FieldCA)
		}
		if ov.Pulse.Credentials != "" {
			p.HasCredentials = true
			p.Managed = append(p.Managed, FieldCredentials)
		}
	}
	return v
}

// EffectiveSecret is Secret with the configuration's overrides applied.
func EffectiveSecret[T Section](ctx context.Context, st *store.Store) (string, error) {
	ov := overridesOf(st)
	switch any(*new(T)).(type) {
	case Google:
		if ov.Google.ClientSecret != "" {
			return ov.Google.ClientSecret, nil
		}
	case Pulse:
		if ov.Pulse.Credentials != "" {
			return ov.Pulse.Credentials, nil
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
				refused = append(refused, "client_id is set by google.client_id (CHRONICLE_GOOGLE_CLIENT_ID)")
			}
			p.ClientID = stored.ClientID
		}
		if ov.Google.ClientSecret != "" {
			if strings.TrimSpace(p.ClientSecret) != "" || p.ClearClientSecret {
				refused = append(refused, "client_secret is set by google.client_secret (CHRONICLE_GOOGLE_CLIENT_SECRET or CHRONICLE_GOOGLE_CLIENT_SECRET_FILE)")
			}
		}
		p.Managed = nil
		return refusal(refused)
	case *Pulse:
		stored, err := Get[Pulse](ctx, st.Read())
		if err != nil {
			return err
		}
		o := ov.Pulse
		var refused []string
		if o.URL != "" {
			if u := strings.TrimSpace(p.URL); u != o.URL && u != stored.URL {
				refused = append(refused, "url is set by pulse.url (CHRONICLE_PULSE_URL)")
			}
			if !p.Enabled && p.Enabled != stored.Enabled {
				refused = append(refused, "enabled is on because pulse.url (CHRONICLE_PULSE_URL) is set")
			}
			p.URL, p.Enabled = stored.URL, stored.Enabled
		}
		if o.Prefix != "" {
			if v := strings.TrimSpace(p.Prefix); v != o.Prefix && v != stored.Prefix {
				refused = append(refused, "prefix is set by pulse.prefix (CHRONICLE_PULSE_PREFIX)")
			}
			p.Prefix = stored.Prefix
		}
		if o.CA != "" {
			if v := strings.TrimSpace(p.CA); v != o.CA && v != stored.CA {
				refused = append(refused, "ca is set by pulse.ca_file (CHRONICLE_PULSE_CA_FILE)")
			}
			p.CA = stored.CA
		}
		if o.Credentials != "" && (strings.TrimSpace(p.Credentials) != "" || p.ClearCredentials) {
			refused = append(refused, "credentials are set by pulse.credentials (CHRONICLE_PULSE_CREDENTIALS or CHRONICLE_PULSE_CREDENTIALS_FILE)")
		}
		p.Managed = nil
		return refusal(refused)
	}
	return nil
}

func refusal(refused []string) error {
	if len(refused) == 0 {
		return nil
	}
	return apperr.New(apperr.CodeInvalid, "managed by configuration, not changeable here: %s", strings.Join(refused, "; "))
}
