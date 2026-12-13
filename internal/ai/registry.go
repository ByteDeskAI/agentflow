package ai

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
)

// The feature registry (Registry with per-file registration): each file in
// internal/ai/features registers its feature in init.

var (
	regMu    sync.RWMutex
	registry = map[FeatureID]Feature{}
)

// order is every feature ID, in the fixed order Features and the console
// list them.
var order = []FeatureID{FeatureCommit, FeaturePR, FeatureTicket, FeatureAC, FeatureReply, FeatureStandup, FeatureEOD, FeatureCI}

// labels are agentflow's words for each feature.
var labels = map[FeatureID]string{
	FeatureCommit: "Commit message",
	FeaturePR:     "PR title and body",
	FeatureTicket: "Ticket",
	FeatureAC:     "Acceptance-criteria check",
	FeatureReply:  "Review replies",
	FeatureReview: "Second opinion",
	// Phase 10B.
	FeatureStandup: "Standup summary",
	FeatureEOD:     "End-of-day notes",
	FeatureCI:      "CI failure triage",
}

// IDs lists every feature ID in the fixed order, registered or not.
func IDs() []FeatureID { return slices.Clone(order) }

// Label is agentflow's name for a feature.
func Label(id FeatureID) string {
	if l, ok := labels[id]; ok {
		return l
	}
	return string(id)
}

// Known reports whether id is one of the FeatureID constants: the draft
// features and review, which Register takes but IDs, Features and Route
// leave out.
func Known(id FeatureID) bool { return slices.Contains(order, id) || id == FeatureReview }

// Register adds f. It is called from init; a second feature with the same
// ID, or an ID that is not a FeatureID constant, is a programming error.
func Register(f Feature) {
	regMu.Lock()
	defer regMu.Unlock()
	id := f.ID()
	if !Known(id) {
		panic(fmt.Sprintf("ai: register: %q is not a feature ID", id))
	}
	if _, dup := registry[id]; dup {
		panic(fmt.Sprintf("ai: register: feature %q registered twice", id))
	}
	registry[id] = f
}

// Replace sets the feature for f.ID() and returns the function that puts
// the previous one back. Only tests use it (aitest.Use).
func Replace(f Feature) (restore func()) {
	regMu.Lock()
	defer regMu.Unlock()
	id := f.ID()
	old, had := registry[id]
	registry[id] = f
	return func() {
		regMu.Lock()
		defer regMu.Unlock()
		if had {
			registry[id] = old
		} else {
			delete(registry, id)
		}
	}
}

// Lookup finds a registered feature.
func Lookup(id FeatureID) (Feature, bool) {
	regMu.RLock()
	defer regMu.RUnlock()
	f, ok := registry[id]
	return f, ok
}

// Features lists the registered features in the fixed order.
func Features() []Feature {
	regMu.RLock()
	defer regMu.RUnlock()
	var out []Feature
	for _, id := range order {
		if f, ok := registry[id]; ok {
			out = append(out, f)
		}
	}
	return out
}

// Route is the Content-Based Router from a feature to its harness: the
// person's ai.features.<id>.harness. A feature with none is off and sends
// nothing (feature_off). The repository layer has no such key, so only the
// person's own layer can turn a feature on or redirect it.
func Route(user *config.User, id FeatureID) (string, error) {
	h := ""
	if user != nil {
		h = user.AI.Features.Harness(string(id))
	}
	if h == "" {
		return "", &aisession.Refusal{Code: CodeFeatureOff,
			Message: Label(id) + " drafts are off: no harness is set for them.",
			Fix:     "Choose a harness for this feature in Settings (ai.features." + string(id) + ".harness), or carry on without AI."}
	}
	return h, nil
}

// Refusal codes of ai.draft that internal/ai decides itself ("Phase 8
// commands"); the others are aisession's and the features'.
const (
	CodeUnknownFeature  = "unknown_feature"
	CodeUsage           = "usage"
	CodeFeatureOff      = "feature_off"
	CodeNeedsPerson     = "needs_person"
	CodeSecretInContext = "secret_in_context"
	CodeTooLarge        = aisession.RefuseTooLarge
	// Review (phase 9): the person's list is empty, or does not name the
	// harness; with an account layer, that list does not name it either.
	CodeReviewOff         = "review_off"
	CodeReviewHarnessOff  = "review_harness_off"
	CodeFeatureOffAccount = aisession.RefuseFeatureOffAccount
)

// reviewFix points at the one setting that turns a second opinion on.
const reviewFix = "Add the harness to Harnesses for second opinions in Settings (ai.features.review.harnesses), or carry on without a second opinion."

// RouteReview is the review router ("Phase 9 second opinion"): the harness
// from --with, when the person's own ai.features.review.harnesses lists
// it. An empty list is off (review_off); a harness not in it is
// review_harness_off. The repository layer has no such key. The refusal
// never quotes with: it is the caller's text.
func RouteReview(user *config.User, with string) (string, error) {
	var list []string
	if user != nil {
		list = user.AI.Features.Review.Harnesses
	}
	if len(list) == 0 {
		return "", refuse(CodeReviewOff, "Second opinions are off: you listed no harness for them.", reviewFix)
	}
	if with == "" || harnessdef.SafeID(with) != with || !slices.Contains(list, with) {
		return "", refuse(CodeReviewHarnessOff, "That harness is not in your list of harnesses for second opinions.", reviewFix)
	}
	return with, nil
}

// RouteReviewAccount is RouteReview's account rule (R2): when the session
// home is not the OS account's own agentflow home, that home's list must
// name the harness too. A home that does not load lists nothing.
func RouteReviewAccount(o aisession.Options, with string) error {
	acct := reviewAccountLayer(o)
	if acct == nil {
		return nil
	}
	if !slices.Contains(acct.AI.Features.Review.Harnesses, with) {
		return refuse(CodeFeatureOffAccount, "Your own agentflow home does not list this harness for second opinions, so agentflow does not ask it.",
			"Add the same harness to ai.features.review.harnesses in your own agentflow home.")
	}
	return nil
}

// reviewAccountLayer is the account home's configuration when
// Options.AccountHome is set, absolute and another folder than Home, or
// nil. An account home folder that is absent, or a configuration that does
// not load, is an empty configuration: it lists no harness, so a review
// under another home is refused (coordinator ruling on R2).
func reviewAccountLayer(o aisession.Options) *config.User {
	acct := o.AccountHome
	if acct == "" || !filepath.IsAbs(acct) || sameFolder(acct, o.Home) {
		return nil
	}
	if fi, err := os.Stat(acct); err != nil || !fi.IsDir() {
		return &config.User{}
	}
	u, err := config.LoadUserAt(acct)
	if err != nil || u == nil {
		return &config.User{}
	}
	return u
}

func sameFolder(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ra, rb := resolved(a), resolved(b)
	return ra != "" && ra == rb || filepath.Clean(a) == filepath.Clean(b)
}

func refuse(code, msg, fix string) error {
	return &aisession.Refusal{Code: code, Message: msg, Fix: fix}
}
