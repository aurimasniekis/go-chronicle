package publish

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/humakit"
	"github.com/aurimasniekis/go-x/netpolicy"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/settings"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// Webhook is an outbound HTTP destination for events.
type Webhook struct {
	ID            string    `json:"id"`
	Slug          string    `json:"slug"`
	Name          string    `json:"name"`
	URL           string    `json:"url" doc:"Without publishing:manage: the scheme and host only"`
	Enabled       bool      `json:"enabled"`
	Calendars     []string  `json:"calendars" doc:"Calendar IDs; empty: every calendar that publishes"`
	EventTypes    []string  `json:"event_types" doc:"Event names or patterns such as event.* or proposal.applied; empty: all"`
	Privacy       string    `json:"privacy" enum:"busy,basic,full" doc:"Most a delivery reveals; the calendar's own level still applies"`
	SecretHint    string    `json:"secret_hint"`
	TimeoutS      int       `json:"timeout_s"`
	MaxAttempts   int       `json:"max_attempts"`
	LastStatus    string    `json:"last_status"`
	LastAt        time.Time `json:"last_delivery_at"`
	CreatedBy     string    `json:"created_by" doc:"ID of the user who created it, an API token's owner included; empty when unknown. It is turned off when that account is disabled or deleted."`
	CreatedByName string    `json:"created_by_name" doc:"Username of the creator; empty when unknown or the account is deleted"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
	Version       int64     `json:"version"`
	// ETag is the tag to send as If-Match when changing this version.
	humakit.ETagField
}

// VersionOf is the ETag source.
func (w Webhook) VersionOf() any { return w.Version }

// WithoutAddress is h as told to those who may not manage webhooks: of the
// address, which may hold a token, they get the scheme and host.
func (h Webhook) WithoutAddress() Webhook {
	h.URL = OriginOf(h.URL)
	return h
}

// WebhookInput creates or changes a webhook.
type WebhookInput struct {
	Name        string   `json:"name" minLength:"1" maxLength:"100"`
	Slug        string   `json:"slug,omitempty" maxLength:"63" doc:"Default: from the name"`
	URL         string   `json:"url" maxLength:"2000"`
	Enabled     bool     `json:"enabled"`
	Calendars   []string `json:"calendars"`
	EventTypes  []string `json:"event_types"`
	Privacy     string   `json:"privacy" enum:"busy,basic,full"`
	TimeoutS    int      `json:"timeout_s,omitempty" minimum:"1" maximum:"60" doc:"Default 10"`
	MaxAttempts int      `json:"max_attempts,omitempty" minimum:"1" maximum:"20" doc:"Default 8"`
}

// Delivery is one attempt series of one event to one webhook.
type Delivery struct {
	ID             string    `json:"id"`
	WebhookID      string    `json:"webhook_id"`
	EventID        string    `json:"event_id"`
	EventType      string    `json:"event_type"`
	Status         string    `json:"status" enum:"pending,succeeded,failed,dead"`
	Attempts       int       `json:"attempts"`
	NextAttemptAt  time.Time `json:"next_attempt_at"`
	ResponseStatus int       `json:"response_status"`
	DurationMS     int64     `json:"duration_ms"`
	LastError      string    `json:"last_error" doc:"Without publishing:manage: names the address by scheme and host only"`
	CreatedAt      time.Time `json:"created_at"`
	DeliveredAt    time.Time `json:"delivered_at"`
}

// WithoutAddress is d as told to those who may not manage webhooks: an error
// that quotes more of the address than its scheme and host names only those.
func (d Delivery) WithoutAddress() Delivery {
	op, rest, _ := strings.Cut(d.LastError, " ")
	if (op != "Post" && op != "parse") || !strings.HasPrefix(rest, `"`) {
		return d
	}
	var addr string
	if q, err := strconv.QuotedPrefix(rest); err == nil {
		addr, _ = strconv.Unquote(q)
	}
	switch origin := OriginOf(addr); {
	case op == "Post" && origin != "" && origin == addr:
	case op == "Post" && origin != "":
		// What follows the address may repeat it.
		d.LastError = fmt.Sprintf("%s %q: the delivery failed", op, origin)
	default:
		d.LastError = "the delivery failed"
	}
	return d
}

// Webhooks manages webhooks and delivers to them.
type Webhooks struct {
	st   *store.Store
	pub  *Publisher
	wake chan struct{}
	// Client overrides the delivery client (tests).
	Client *http.Client
}

// NewWebhooks returns the webhook service and connects it to pub.
func NewWebhooks(st *store.Store, pub *Publisher) *Webhooks {
	w := &Webhooks{st: st, pub: pub, wake: make(chan struct{}, 1)}
	pub.wakeWebhooks = w.Wake
	return w
}

// Wake makes the deliverer look for due deliveries now.
func (w *Webhooks) Wake() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

const webhookCols = `id, slug, name, url, enabled, calendars, event_types, privacy, secret_hint, timeout_s, max_attempts, last_status,
	last_delivery_at, created_at, updated_at, version, created_by, coalesce((SELECT username FROM users WHERE users.id = created_by), '')`

func scanWebhook(r interface{ Scan(...any) error }) (Webhook, error) {
	var h Webhook
	var cals, types string
	var last, created, updated int64
	err := r.Scan(&h.ID, &h.Slug, &h.Name, &h.URL, &h.Enabled, &cals, &types, &h.Privacy, &h.SecretHint, &h.TimeoutS, &h.MaxAttempts, &h.LastStatus,
		&last, &created, &updated, &h.Version, &h.CreatedBy, &h.CreatedByName)
	if err != nil {
		return h, err
	}
	_ = json.Unmarshal([]byte(cals), &h.Calendars)
	_ = json.Unmarshal([]byte(types), &h.EventTypes)
	if h.Calendars == nil {
		h.Calendars = []string{}
	}
	if h.EventTypes == nil {
		h.EventTypes = []string{}
	}
	if last > 0 {
		h.LastAt = sqlitedb.FromMillis(last)
	}
	h.CreatedAt, h.UpdatedAt = sqlitedb.FromMillis(created), sqlitedb.FromMillis(updated)
	return h, nil
}

// List returns every webhook.
func (w *Webhooks) List(ctx context.Context) ([]Webhook, error) {
	rows, err := w.st.Read().QueryContext(ctx, `SELECT `+webhookCols+` FROM webhooks ORDER BY name`)
	return store.Collect(rows, err, func(r *sql.Rows) (Webhook, error) { return scanWebhook(r) })
}

// Get reads a webhook by ID or slug.
func (w *Webhooks) Get(ctx context.Context, ref string) (Webhook, error) {
	h, err := scanWebhook(w.st.Read().QueryRowContext(ctx, `SELECT `+webhookCols+` FROM webhooks WHERE id = ? OR slug = ?`, ref, ref))
	if errors.Is(err, sql.ErrNoRows) {
		return h, apperr.New(apperr.CodeNotFound, "webhook %q not found", ref)
	}
	return h, err
}

// policy is the outbound network policy of webhooks.
func (w *Webhooks) policy(ctx context.Context) (netpolicy.Policy, error) {
	s, err := settings.Get[settings.Webhooks](ctx, w.st.Read())
	if err != nil {
		return netpolicy.Policy{}, err
	}
	var p netpolicy.Policy
	for _, n := range s.AllowedNetworks {
		if pre, err := netip.ParsePrefix(n); err == nil {
			p.AllowPrefixes = append(p.AllowPrefixes, pre)
		}
	}
	if s.AllowHTTP {
		p.AllowHTTP = func(string) bool { return true }
	}
	return p, nil
}

func (w *Webhooks) validate(ctx context.Context, in *WebhookInput) error {
	var v apperr.Validation
	in.Name = strings.TrimSpace(in.Name)
	v.Check(in.Name != "", "name", "must not be empty")
	if in.Slug == "" {
		in.Slug = catalog.Slugify(in.Name)
	}
	v.Check(catalog.ValidSlug(in.Slug), "slug", "must be lowercase letters, digits, - or _")
	u, err := url.Parse(in.URL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
		v.Check(false, "url", "must be an http(s) URL without credentials")
	} else if pol, err := w.policy(ctx); err == nil {
		if err := pol.CheckURL(u); err != nil {
			v.Check(false, "url", "is not allowed: %v (private networks must be listed in Settings → Webhooks)", err)
		}
	}
	if in.Privacy == "" {
		in.Privacy = catalog.PrivacyBasic
	}
	v.Check(catalog.PrivacyRank(in.Privacy) >= 0, "privacy", "must be busy, basic or full")
	for _, t := range in.EventTypes {
		known := false
		for _, ti := range Types {
			if ok, _ := matchName(t, ti.Name); ok {
				known = true
			}
		}
		v.Check(known, "event_types", "%q matches no event type", t)
	}
	if in.TimeoutS == 0 {
		in.TimeoutS = 10
	}
	if in.MaxAttempts == 0 {
		in.MaxAttempts = 8
	}
	if in.Calendars == nil {
		in.Calendars = []string{}
	}
	if in.EventTypes == nil {
		in.EventTypes = []string{}
	}
	return v.Err()
}

func matchName(pattern, name string) (bool, error) { return pathMatch(pattern, name) }

func newSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "whsec_" + base64.RawURLEncoding.EncodeToString(b), nil
}

func secretContext(id string) []byte { return []byte("webhook:" + id) }

// Create adds a webhook and returns its signing secret, shown only now.
func (w *Webhooks) Create(ctx context.Context, in WebhookInput) (Webhook, string, error) {
	if err := w.validate(ctx, &in); err != nil {
		return Webhook{}, "", err
	}
	id, err := ulid.NewPrefixed("whk")
	if err != nil {
		return Webhook{}, "", err
	}
	secret, err := newSecret()
	if err != nil {
		return Webhook{}, "", err
	}
	sealed, err := w.st.Keys.Seal(store.KeySecret, secretContext(id), []byte(secret))
	if err != nil {
		return Webhook{}, "", err
	}
	cals, _ := json.Marshal(in.Calendars)
	types, _ := json.Marshal(in.EventTypes)
	var h Webhook
	err = w.st.Tx(ctx, "webhook.create", func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO webhooks (id, slug, name, url, enabled, calendars, event_types, privacy, secret, secret_hint, timeout_s,
			max_attempts, created_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, in.Slug, in.Name, in.URL, in.Enabled, string(cals), string(types), in.Privacy, sealed, secret[len(secret)-4:], in.TimeoutS, in.MaxAttempts,
			store.CreatorID(ctx), tx.NowMillis(), tx.NowMillis())
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return apperr.New(apperr.CodeConflict, "the slug %q is taken", in.Slug)
			}
			return err
		}
		if err := w.st.Record(ctx, tx, store.Change{Kind: "webhook", Action: "create", ID: id, Name: in.Name, Version: 1,
			Details: map[string]any{"url": OriginOf(in.URL), "event_types": in.EventTypes, "privacy": in.Privacy}}); err != nil {
			return err
		}
		h, err = readWebhookTx(ctx, tx, id)
		return err
	})
	if err != nil {
		return Webhook{}, "", err
	}
	return h, secret, nil
}

// readWebhookTx reads a webhook as tx stores it. A write answers with it, so
// that no read after the commit can turn a stored change into an error.
func readWebhookTx(ctx context.Context, tx *sqlitedb.Tx, id string) (Webhook, error) {
	return scanWebhook(tx.QueryRowContext(ctx, `SELECT `+webhookCols+` FROM webhooks WHERE id = ?`, id))
}

// sealedSecret is a new signing secret of a webhook: raw, and as stored.
type sealedSecret struct {
	raw    string
	sealed []byte
}

func (w *Webhooks) sealSecret(id string) (sealedSecret, error) {
	raw, err := newSecret()
	if err != nil {
		return sealedSecret{}, err
	}
	sealed, err := w.st.Keys.Seal(store.KeySecret, secretContext(id), []byte(raw))
	return sealedSecret{raw, sealed}, err
}

// rotateTx stores a new signing secret with its audit entry.
func (w *Webhooks) rotateTx(ctx context.Context, tx *sqlitedb.Tx, id, name string, s sealedSecret) error {
	if _, err := tx.ExecContext(ctx, `UPDATE webhooks SET secret = ?, secret_hint = ?, updated_at = ?, version = version + 1 WHERE id = ?`,
		s.sealed, s.raw[len(s.raw)-4:], tx.NowMillis(), id); err != nil {
		return err
	}
	return w.st.Record(ctx, tx, store.Change{Kind: "webhook", Action: "rotate_secret", ID: id, Name: name})
}

// OriginOf is the scheme and host of an address: all that the audit log and a
// delivery's error say of it, as the rest may hold a token. It is "" for an
// address without a host.
func OriginOf(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ""
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host}).String()
}

// deliveryError words why an attempt failed. Go's HTTP errors quote the whole
// address and, for an answer they cannot read, what the receiver sent, which may
// repeat it. So the address is told by its origin, and the cause only when it
// was found on our side.
func deliveryError(err error) string {
	var ue *url.Error
	if !errors.As(err, &ue) {
		return err.Error()
	}
	// Why an address cannot be parsed quotes pieces of it.
	if ue.Op == "parse" {
		return "the webhook's address cannot be read"
	}
	cause := "the endpoint's answer cannot be read"
	if ownCause(ue.Err) {
		cause = ue.Err.Error()
	}
	return fmt.Sprintf("%s %q: %s", ue.Op, OriginOf(ue.URL), cause)
}

// ownCause reports whether an error of the HTTP client holds nothing the
// receiver wrote.
func ownCause(err error) bool {
	var ne net.Error
	var cert *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	return errors.As(err, &ne) || errors.As(err, &cert) || errors.As(err, &record) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, http.ErrSchemeMismatch) || errors.Is(err, context.Canceled)
}

// Update changes a webhook.
func (w *Webhooks) Update(ctx context.Context, ref string, in WebhookInput, check func(Webhook) error) (Webhook, error) {
	h, _, err := w.update(ctx, ref, in, check, false)
	return h, err
}

// UpdateAndRotate is Update that replaces the signing secret in the same
// transaction and returns the new one.
func (w *Webhooks) UpdateAndRotate(ctx context.Context, ref string, in WebhookInput, check func(Webhook) error) (Webhook, string, error) {
	return w.update(ctx, ref, in, check, true)
}

func (w *Webhooks) update(ctx context.Context, ref string, in WebhookInput, check func(Webhook) error, rotate bool) (Webhook, string, error) {
	cur, err := w.Get(ctx, ref)
	if err != nil {
		return cur, "", err
	}
	if check != nil {
		if err := check(cur); err != nil {
			return cur, "", err
		}
	}
	if err := w.validate(ctx, &in); err != nil {
		return cur, "", err
	}
	var secret sealedSecret
	if rotate {
		if secret, err = w.sealSecret(cur.ID); err != nil {
			return cur, "", err
		}
	}
	cals, _ := json.Marshal(in.Calendars)
	types, _ := json.Marshal(in.EventTypes)
	var h Webhook
	err = w.st.Tx(ctx, "webhook.update", func(tx *sqlitedb.Tx) error {
		ok, err := store.Changed(ctx, tx, `UPDATE webhooks SET slug = ?, name = ?, url = ?, enabled = ?, calendars = ?, event_types = ?, privacy = ?,
			timeout_s = ?, max_attempts = ?, updated_at = ?, version = version + 1 WHERE id = ? AND version = ?`,
			in.Slug, in.Name, in.URL, in.Enabled, string(cals), string(types), in.Privacy, in.TimeoutS, in.MaxAttempts, tx.NowMillis(), cur.ID, cur.Version)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return apperr.New(apperr.CodeConflict, "the slug %q is taken", in.Slug)
			}
			return err
		}
		if !ok {
			return apperr.New(apperr.CodeConflict, "the webhook changed meanwhile; reload and try again")
		}
		// Turned off or on: nothing that was waiting before is sent.
		if cur.Enabled != in.Enabled {
			if err := dropQueued(ctx, tx, cur.ID); err != nil {
				return err
			}
		}
		if err := w.st.Record(ctx, tx, store.Change{Kind: "webhook", Action: "update", ID: cur.ID, Name: in.Name, Version: cur.Version + 1,
			Details: map[string]any{"url": OriginOf(in.URL), "enabled": in.Enabled, "event_types": in.EventTypes, "privacy": in.Privacy}}); err != nil {
			return err
		}
		if rotate {
			if err := w.rotateTx(ctx, tx, cur.ID, in.Name, secret); err != nil {
				return err
			}
		}
		h, err = readWebhookTx(ctx, tx, cur.ID)
		return err
	})
	if err != nil {
		return cur, "", err
	}
	return h, secret.raw, nil
}

// errDisabled is the last_error of deliveries dropped because their webhook is
// turned off.
const errDisabled = "the webhook is disabled"

// dropQueued stops the deliveries a webhook has waiting when it is turned off
// or on, so none from before is sent afterwards.
func dropQueued(ctx context.Context, tx *sqlitedb.Tx, webhookID string) error {
	_, err := tx.ExecContext(ctx, `UPDATE webhook_deliveries SET status = 'dead', last_error = ?
		WHERE webhook_id = ? AND status IN ('pending', 'failed')`, errDisabled, webhookID)
	return err
}

// DisableCreatedTx implements identity.Creations: the webhooks a user created
// receive nothing, queued deliveries included, until someone turns them on
// again.
func (w *Webhooks) DisableCreatedTx(ctx context.Context, tx *sqlitedb.Tx, userID, reason string) error {
	rows, err := tx.QueryContext(ctx, `SELECT id, name, version FROM webhooks WHERE created_by = ? AND enabled = 1 ORDER BY id`, userID)
	list, err := store.Collect(rows, err, func(r *sql.Rows) (h Webhook, err error) { return h, r.Scan(&h.ID, &h.Name, &h.Version) })
	if err != nil {
		return err
	}
	for _, h := range list {
		if _, err := tx.ExecContext(ctx, `UPDATE webhooks SET enabled = 0, updated_at = ?, version = version + 1 WHERE id = ?`, tx.NowMillis(), h.ID); err != nil {
			return err
		}
		if err := dropQueued(ctx, tx, h.ID); err != nil {
			return err
		}
		if err := w.st.Record(ctx, tx, store.Change{Kind: "webhook", Action: "disable", ID: h.ID, Name: h.Name, Version: h.Version + 1,
			Details: map[string]any{"reason": reason, "created_by": userID}}); err != nil {
			return err
		}
	}
	return nil
}

// RotateSecret replaces the signing secret and returns the new one.
func (w *Webhooks) RotateSecret(ctx context.Context, ref string) (string, error) {
	cur, err := w.Get(ctx, ref)
	if err != nil {
		return "", err
	}
	secret, err := w.sealSecret(cur.ID)
	if err != nil {
		return "", err
	}
	err = w.st.Tx(ctx, "webhook.rotate", func(tx *sqlitedb.Tx) error {
		return w.rotateTx(ctx, tx, cur.ID, cur.Name, secret)
	})
	if err != nil {
		return "", err
	}
	return secret.raw, nil
}

// Delete removes a webhook and its deliveries.
func (w *Webhooks) Delete(ctx context.Context, ref string) error {
	cur, err := w.Get(ctx, ref)
	if err != nil {
		return err
	}
	return w.st.Tx(ctx, "webhook.delete", func(tx *sqlitedb.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM webhooks WHERE id = ?`, cur.ID); err != nil {
			return err
		}
		return w.st.Record(ctx, tx, store.Change{Kind: "webhook", Action: "delete", ID: cur.ID, Name: cur.Name})
	})
}

// Test queues a webhook.test event for one webhook.
func (w *Webhooks) Test(ctx context.Context, ref string) (Delivery, error) {
	cur, err := w.Get(ctx, ref)
	if err != nil {
		return Delivery{}, err
	}
	id, _ := ulid.NewPrefixed("pev")
	did, _ := ulid.NewPrefixed("whd")
	body, _ := json.Marshal(Envelope{ID: id, Source: "chronicle", Type: "chronicle.webhook.test.v1", Subject: "webhook.test", Time: time.Now().UTC(),
		SpecVersion: "1.0", Data: map[string]any{"webhook": cur.Slug, "message": "This is a test delivery from Chronicle."}})
	err = w.st.Tx(ctx, "webhook.test", func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO webhook_deliveries (id, webhook_id, event_id, event_type, payload, status, next_attempt_at, created_at)
			VALUES (?, ?, ?, 'webhook.test', ?, 'pending', ?, ?)`, did, cur.ID, id, body, tx.NowMillis(), tx.NowMillis())
		return err
	})
	if err != nil {
		return Delivery{}, err
	}
	// Queued: sending it is the server's own work.
	if _, err := w.deliver(store.OwnWork(ctx), did); err != nil {
		return Delivery{}, err
	}
	return w.Delivery(ctx, did)
}

const deliveryCols = `id, webhook_id, event_id, event_type, status, attempts, next_attempt_at, response_status, duration_ms, last_error, created_at, delivered_at`

func scanDelivery(r interface{ Scan(...any) error }) (Delivery, error) {
	var d Delivery
	var next, created, delivered int64
	err := r.Scan(&d.ID, &d.WebhookID, &d.EventID, &d.EventType, &d.Status, &d.Attempts, &next, &d.ResponseStatus, &d.DurationMS, &d.LastError,
		&created, &delivered)
	d.NextAttemptAt, d.CreatedAt = sqlitedb.FromMillis(next), sqlitedb.FromMillis(created)
	if delivered > 0 {
		d.DeliveredAt = sqlitedb.FromMillis(delivered)
	}
	return d, err
}

// Delivery reads one delivery.
func (w *Webhooks) Delivery(ctx context.Context, id string) (Delivery, error) {
	d, err := scanDelivery(w.st.Read().QueryRowContext(ctx, `SELECT `+deliveryCols+` FROM webhook_deliveries WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return d, apperr.New(apperr.CodeNotFound, "delivery %q not found", id)
	}
	return d, err
}

// Deliveries lists the latest deliveries of a webhook ("" for all).
func (w *Webhooks) Deliveries(ctx context.Context, webhookID string, limit int) ([]Delivery, error) {
	q := `SELECT ` + deliveryCols + ` FROM webhook_deliveries`
	var args []any
	if webhookID != "" {
		q += ` WHERE webhook_id = ?`
		args = append(args, webhookID)
	}
	rows, err := w.st.Read().QueryContext(ctx, q+` ORDER BY created_at DESC, id DESC LIMIT ?`, append(args, limit)...)
	return store.Collect(rows, err, func(r *sql.Rows) (Delivery, error) { return scanDelivery(r) })
}

// Redeliver sends a delivery again.
func (w *Webhooks) Redeliver(ctx context.Context, id string) (Delivery, error) {
	if _, err := w.Delivery(ctx, id); err != nil {
		return Delivery{}, err
	}
	err := w.st.Tx(ctx, "webhook.redeliver", func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE webhook_deliveries SET status = 'pending', attempts = 0, next_attempt_at = ? WHERE id = ?`, tx.NowMillis(), id)
		return err
	})
	if err != nil {
		return Delivery{}, err
	}
	if _, err := w.deliver(store.OwnWork(ctx), id); err != nil {
		return Delivery{}, err
	}
	return w.Delivery(ctx, id)
}

// Sign returns the Chronicle-Signature header for a body sent at t:
// t=<unix seconds>,v1=<hex HMAC-SHA256 of "<t>.<body>" with the secret>.
func Sign(secret string, t time.Time, body []byte) string {
	ts := strconv.FormatInt(t.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	return "t=" + ts + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}

// Verify checks a Chronicle-Signature header, accepting timestamps within
// tolerance of now.
func Verify(secret, header string, body []byte, now time.Time, tolerance time.Duration) bool {
	var ts, sig string
	for p := range strings.SplitSeq(header, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(p), "=")
		switch k {
		case "t":
			ts = v
		case "v1":
			sig = v
		}
	}
	n, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || sig == "" {
		return false
	}
	t := time.Unix(n, 0)
	if now.Sub(t) > tolerance || t.Sub(now) > tolerance {
		return false
	}
	want := Sign(secret, t, body)
	return hmac.Equal([]byte(want), []byte("t="+ts+",v1="+sig))
}

// Run delivers due deliveries until ctx ends.
func (w *Webhooks) Run(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		w.round(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-w.wake:
		}
	}
}

func (w *Webhooks) round(ctx context.Context) {
	ctx = store.OwnWork(ctx)
	rows, err := w.st.Read().QueryContext(ctx, `SELECT id FROM webhook_deliveries WHERE status IN ('pending', 'failed') AND next_attempt_at <= ?
		ORDER BY next_attempt_at LIMIT 50`, time.Now().UnixMilli())
	ids, err := store.Collect(rows, err, func(r *sql.Rows) (string, error) {
		var id string
		return id, r.Scan(&id)
	})
	if err != nil {
		return
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		_, _ = w.deliver(ctx, id)
	}
}

// deliver makes one attempt.
func (w *Webhooks) deliver(ctx context.Context, id string) (bool, error) {
	var hookID, eventID, eventType string
	var payload, sealed []byte
	var attempts, timeout, maxAttempts int
	var hookURL string
	var enabled bool
	// Only a delivery still queued is sent: it may have been dropped or sent
	// since the caller picked it.
	err := w.st.Read().QueryRowContext(ctx, `SELECT d.webhook_id, d.event_id, d.event_type, d.payload, d.attempts, h.url, h.secret, h.timeout_s,
		h.max_attempts, h.enabled FROM webhook_deliveries d JOIN webhooks h ON h.id = d.webhook_id
		WHERE d.id = ? AND d.status IN ('pending', 'failed')`, id).
		Scan(&hookID, &eventID, &eventType, &payload, &attempts, &hookURL, &sealed, &timeout, &maxAttempts, &enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !enabled {
		// Turned off after the delivery was queued: nothing is sent, and the
		// delivery stops instead of being retried.
		return false, w.st.Exec(ctx, "webhook.drop", `UPDATE webhook_deliveries SET status = 'dead', last_error = ?
			WHERE id = ? AND status IN ('pending', 'failed')`, errDisabled, id)
	}
	secret, err := w.st.Keys.Open(store.KeySecret, secretContext(hookID), sealed)
	if err != nil {
		return false, err
	}
	pol, err := w.policy(ctx)
	if err != nil {
		return false, err
	}
	client := w.Client
	if client == nil {
		client = pol.Client(time.Duration(timeout) * time.Second)
	}
	start := time.Now()
	status, deliverErr := func() (int, error) {
		u, err := url.Parse(hookURL)
		if err != nil {
			return 0, err
		}
		if w.Client == nil {
			if err := pol.CheckURL(u); err != nil {
				return 0, err
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, hookURL, bytes.NewReader(payload))
		if err != nil {
			return 0, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "Chronicle-Webhooks")
		req.Header.Set("Chronicle-Event-Id", eventID)
		req.Header.Set("Chronicle-Event-Type", eventType)
		req.Header.Set("Chronicle-Delivery-Id", id)
		req.Header.Set("Chronicle-Signature", Sign(string(secret), time.Now(), payload))
		resp, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return resp.StatusCode, fmt.Errorf("the endpoint answered %d", resp.StatusCode)
		}
		return resp.StatusCode, nil
	}()
	dur := time.Since(start).Milliseconds()
	attempts++
	ok := deliverErr == nil
	err = w.st.Tx(ctx, "webhook.delivery", func(tx *sqlitedb.Tx) error {
		now := tx.NowMillis()
		if ok {
			if _, err := tx.ExecContext(ctx, `UPDATE webhook_deliveries SET status = 'succeeded', attempts = ?, response_status = ?, duration_ms = ?,
				last_error = '', delivered_at = ? WHERE id = ?`, attempts, status, dur, now, id); err != nil {
				return err
			}
		} else {
			st := "failed"
			if attempts >= maxAttempts {
				st = "dead"
			}
			backoff := min(time.Duration(1<<min(attempts, 12))*15*time.Second, 6*time.Hour)
			msg := deliveryError(deliverErr)
			if len(msg) > 300 {
				msg = msg[:300]
			}
			// A delivery dropped during the attempt is not queued again.
			if _, err := tx.ExecContext(ctx, `UPDATE webhook_deliveries SET status = ?, attempts = ?, response_status = ?, duration_ms = ?, last_error = ?,
				next_attempt_at = ? WHERE id = ? AND status IN ('pending', 'failed')`, st, attempts, status, dur, msg, now+backoff.Milliseconds(), id); err != nil {
				return err
			}
		}
		last := "ok"
		if !ok {
			last = "failing"
		}
		if _, err := tx.ExecContext(ctx, `UPDATE webhooks SET last_status = ?, last_delivery_at = ? WHERE id = ?`, last, now, hookID); err != nil {
			return err
		}
		return w.st.Notify(ctx, tx, store.Change{Kind: "webhook", Action: "delivery", ID: hookID})
	})
	return ok, err
}

// EventTypeNames lists the names webhooks filter on.
func EventTypeNames() []string {
	out := make([]string, 0, len(Types))
	for _, t := range Types {
		out = append(out, t.Name)
	}
	return slices.Clip(out)
}

func pathMatch(pattern, name string) (bool, error) { return path.Match(pattern, name) }
