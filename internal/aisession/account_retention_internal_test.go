package aisession

import (
	"maps"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/config"
)

// P5.10 (owner answer Q6): with an account home stricter than the session
// home, the effective keep_days, keep_transcripts, approval_window and
// sessions.modes are the account's; a looser account changes nothing the
// session home made stricter.
func TestStrictestRetentionAndApprovals(t *testing.T) {
	on, off := true, false
	days := func(n int) *int { return &n }
	window := func(d time.Duration) *time.Duration { return &d }
	cases := []struct {
		name        string
		home, acct  config.User
		check       func(*config.User) bool
		description string
	}{
		{"keep_days: the account's shorter", user(func(u *config.User) { u.AI.Sessions.KeepDays = days(30) }), user(func(u *config.User) { u.AI.Sessions.KeepDays = days(2) }),
			func(u *config.User) bool { return u.AI.Sessions.EffectiveKeepDays() == 2 }, "2"},
		{"keep_days: the session home's shorter", user(func(u *config.User) { u.AI.Sessions.KeepDays = days(1) }), user(func(u *config.User) { u.AI.Sessions.KeepDays = days(20) }),
			func(u *config.User) bool { return u.AI.Sessions.EffectiveKeepDays() == 1 }, "1"},
		{"keep_days: the account's below the default", config.User{}, user(func(u *config.User) { u.AI.Sessions.KeepDays = days(3) }),
			func(u *config.User) bool { return u.AI.Sessions.EffectiveKeepDays() == 3 }, "3"},
		{"keep_transcripts: off in the account", user(func(u *config.User) { u.AI.Sessions.KeepTranscripts = &on }), user(func(u *config.User) { u.AI.Sessions.KeepTranscripts = &off }),
			func(u *config.User) bool { return !u.AI.Sessions.KeepTranscriptsOn() }, "off"},
		{"keep_transcripts: off in the session home", user(func(u *config.User) { u.AI.Sessions.KeepTranscripts = &off }), config.User{},
			func(u *config.User) bool { return !u.AI.Sessions.KeepTranscriptsOn() }, "off"},
		{"keep_transcripts: on in both", config.User{}, config.User{},
			func(u *config.User) bool { return u.AI.Sessions.KeepTranscriptsOn() }, "on"},
		{"approval_window: the account's shorter", user(func(u *config.User) { u.ApprovalWindow = window(time.Hour) }), user(func(u *config.User) { u.ApprovalWindow = window(time.Minute) }),
			func(u *config.User) bool { return u.ApprovalWindow != nil && *u.ApprovalWindow == time.Minute }, "1m"},
		{"approval_window: the account's below the default", config.User{}, user(func(u *config.User) { u.ApprovalWindow = window(time.Second) }),
			func(u *config.User) bool { return u.ApprovalWindow != nil && *u.ApprovalWindow == time.Second }, "1s"},
		{"approval_window: a longer account keeps the default", config.User{}, user(func(u *config.User) { u.ApprovalWindow = window(1000 * time.Hour) }),
			func(u *config.User) bool {
				return u.ApprovalWindow != nil && *u.ApprovalWindow == config.DefaultApprovalWindow
			}, "the default"},
		{"sessions.modes: the account's", user(func(u *config.User) { u.AI.Sessions.Modes = map[string]string{"x": "yolo", "y": "free"} }),
			user(func(u *config.User) { u.AI.Sessions.Modes = map[string]string{"x": "ask"} }),
			func(u *config.User) bool { return maps.Equal(u.AI.Sessions.Modes, map[string]string{"x": "ask"}) }, "{x: ask}"},
		{"sessions.modes: none in the account", user(func(u *config.User) { u.AI.Sessions.Modes = map[string]string{"x": "yolo"} }), config.User{},
			func(u *config.User) bool { return len(u.AI.Sessions.Modes) == 0 }, "none"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home, acct := c.home, c.acct
			if got := strictest(&home, &acct); !c.check(got) {
				t.Errorf("want %s, got keep_days %d, keep_transcripts %v, approval_window %v, modes %v", c.description,
					got.AI.Sessions.EffectiveKeepDays(), got.AI.Sessions.KeepTranscriptsOn(), got.ApprovalWindow, got.AI.Sessions.Modes)
			}
		})
	}
}

func user(set func(*config.User)) config.User {
	var u config.User
	set(&u)
	return u
}

// With an account layer a resume sets only the account's configured mode,
// never the mode the original session started in (which may come from the
// session home's settings).
func TestResumeModesWithAnAccountLayer(t *testing.T) {
	if got := resumeModes("code", "ask", true); len(got) != 1 || got[0] != "code" {
		t.Errorf("account: %v", got)
	}
	if got := resumeModes("", "ask", true); len(got) != 1 || got[0] != "" {
		t.Errorf("account, nothing configured: %v", got)
	}
	if got := resumeModes("code", "ask", false); len(got) != 2 || got[1] != "ask" {
		t.Errorf("no account: %v", got)
	}
}
