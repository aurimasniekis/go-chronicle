package policy_test

import (
	"testing"

	"github.com/aurimasniekis/go-chronicle/internal/policy"
)

func grant(g policy.Grant) *policy.Grant { return &g }

func TestEffectiveIntersection(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		cal      policy.Access
		grant    *policy.Grant
		writable bool
		active   bool
		want     policy.Access
	}{
		{"auto with read grant", policy.AutoApprove, grant(policy.GrantRead), true, true, policy.ReadOnly},
		{"approval with write grant", policy.ApprovalRequired, grant(policy.GrantWrite), true, true, policy.ApprovalRequired},
		{"read-only with write grant", policy.ReadOnly, grant(policy.GrantWrite), true, true, policy.ReadOnly},
		{"hidden with write grant", policy.Hidden, grant(policy.GrantWrite), true, true, policy.Hidden},
		{"availability with read grant", policy.AvailabilityOnly, grant(policy.GrantRead), true, true, policy.AvailabilityOnly},
		{"auto with propose grant", policy.AutoApprove, grant(policy.GrantPropose), true, true, policy.ApprovalRequired},
		{"auto with write grant", policy.AutoApprove, grant(policy.GrantWrite), true, true, policy.AutoApprove},
		{"no grant", policy.AutoApprove, nil, true, true, policy.Hidden},
		{"provider read-only", policy.AutoApprove, grant(policy.GrantWrite), false, true, policy.ReadOnly},
		{"inactive calendar", policy.AutoApprove, grant(policy.GrantWrite), true, false, policy.Hidden},
		{"unknown policy", policy.Access("bogus"), grant(policy.GrantWrite), true, true, policy.Hidden},
		{"unknown grant", policy.AutoApprove, grant(policy.Grant("root")), true, true, policy.Hidden},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := policy.Effective(policy.Calendar{Policy: c.cal, Active: c.active, Writable: c.writable, Restrictions: policy.DefaultRestrictions()}, c.grant)
			if got != c.want {
				t.Errorf("got %s, want %s", got, c.want)
			}
		})
	}
}

func TestDecide(t *testing.T) {
	t.Parallel()
	def := policy.DefaultRestrictions()
	noDel := def
	noDel.AllowDelete = false
	own := def
	own.OwnEventsOnly = true
	reject := def
	reject.Conflicts = policy.ConflictsReject
	reviewConflicts := def
	reviewConflicts.Conflicts = policy.ConflictsRequireApproval
	noSeries := def
	noSeries.AllowSeriesChanges = false
	destructiveOK := def
	destructiveOK.ApproveDestructive = false

	cases := []struct {
		name     string
		eff      policy.Access
		r        policy.Restrictions
		ch       policy.Change
		want     policy.Outcome
		notFound bool
	}{
		{"hidden is not found", policy.Hidden, def, policy.Change{Op: policy.OpCreate}, policy.Refused, true},
		{"availability is not found", policy.AvailabilityOnly, def, policy.Change{Op: policy.OpCreate}, policy.Refused, true},
		{"read-only refuses without proposal", policy.ReadOnly, def, policy.Change{Op: policy.OpCreate}, policy.Refused, false},
		{"approval proposes", policy.ApprovalRequired, def, policy.Change{Op: policy.OpUpdate}, policy.Propose, false},
		{"auto applies", policy.AutoApprove, def, policy.Change{Op: policy.OpCreate}, policy.Apply, false},
		{"auto delete reviewed by default", policy.AutoApprove, def, policy.Change{Op: policy.OpDelete}, policy.Propose, false},
		{"auto delete applies when allowed", policy.AutoApprove, destructiveOK, policy.Change{Op: policy.OpDelete}, policy.Apply, false},
		{"delete disabled", policy.AutoApprove, noDel, policy.Change{Op: policy.OpDelete}, policy.Refused, false},
		{"delete disabled even with approval", policy.ApprovalRequired, noDel, policy.Change{Op: policy.OpDelete}, policy.Refused, false},
		{"own events only", policy.AutoApprove, own, policy.Change{Op: policy.OpUpdate}, policy.Refused, false},
		{"own events by owner", policy.AutoApprove, own, policy.Change{Op: policy.OpUpdate, ByOwner: true}, policy.Apply, false},
		{"conflict rejected", policy.AutoApprove, reject, policy.Change{Op: policy.OpCreate, Conflicts: true}, policy.Refused, false},
		{"conflict reviewed", policy.AutoApprove, reviewConflicts, policy.Change{Op: policy.OpCreate, Conflicts: true}, policy.Propose, false},
		{"conflict warned", policy.AutoApprove, def, policy.Change{Op: policy.OpCreate, Conflicts: true}, policy.Apply, false},
		{"series refused", policy.AutoApprove, noSeries, policy.Change{Op: policy.OpUpdate, Series: true}, policy.Refused, false},
		{"invitations off by default", policy.AutoApprove, def, policy.Change{Op: policy.OpCreate, NotifyAttendees: true}, policy.Refused, false},
		{"showing a private event reviewed", policy.AutoApprove, def, policy.Change{Op: policy.OpUpdate, Reveals: policy.RevealPrivate}, policy.Propose, false},
		{"showing more by a move reviewed", policy.AutoApprove, destructiveOK, policy.Change{Op: policy.OpMoveOut, Reveals: policy.RevealTarget}, policy.Propose, false},
		{"refused stays refused", policy.AutoApprove, own, policy.Change{Op: policy.OpUpdate, Reveals: policy.RevealPrivate}, policy.Refused, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := policy.Decide(c.eff, c.r, c.ch)
			if d.Outcome != c.want || d.NotFound != c.notFound {
				t.Errorf("got %+v, want %s notFound=%v", d, c.want, c.notFound)
			}
		})
	}
}

func TestParseRestrictionsKeepsDefaults(t *testing.T) {
	t.Parallel()
	r, err := policy.ParseRestrictions(`{"allow_delete": false}`)
	if err != nil {
		t.Fatal(err)
	}
	if r.AllowDelete || !r.AllowCreate || r.Conflicts != policy.ConflictsWarn || !r.ApproveDestructive {
		t.Errorf("%+v", r)
	}
	if err := (policy.Restrictions{Conflicts: "maybe"}).Validate(); err == nil {
		t.Error("invalid conflicts accepted")
	}
}

func TestCombine(t *testing.T) {
	t.Parallel()
	apply := policy.Decision{Outcome: policy.Apply}
	prop := policy.Decision{Outcome: policy.Propose}
	ref := policy.Decision{Outcome: policy.Refused}
	if policy.Combine(apply, prop).Outcome != policy.Propose || policy.Combine(prop, ref).Outcome != policy.Refused || policy.Combine(apply, apply).Outcome != policy.Apply {
		t.Error("combine")
	}
}
