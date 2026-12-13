package app

import (
	"context"
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession"
)

// ai usage (ADR "Phase 10B usage"): how long the AI sessions of this App's
// repository ran and what their harnesses reported, from the usage ledger.
// It only reads, so there is no gate and no event, and nothing is created.

const (
	// DefaultAIUsageDays is how far back ai usage looks without --days.
	DefaultAIUsageDays = 30
	// MaxAIUsageDays is as far back as the ledger keeps records.
	MaxAIUsageDays = int(aisession.UsageKeep / (24 * time.Hour))
)

// aiUsageNote is AIUsageResult.Note: the labels of the figures.
const aiUsageNote = "Cost is what the harness reported, if anything: as reported, may count resumed sessions twice. " +
	"Agentflow does not check it, adds no currencies together and never stops a session over cost. " + aisession.UsageFailedRule

// AIUsageResult is ai usage.
type AIUsageResult struct {
	Note     string               `json:"note"`
	Since    time.Time            `json:"since"`
	Rows     []aisession.UsageRow `json:"rows"` // per feature and harness, or per one of the two
	Sessions int                  `json:"sessions"`
}

// AIUsage totals the sessions of this repository that ended in the last
// days (0 means DefaultAIUsageDays) by feature and harness, or by one of
// aisession.UsageByFeature and UsageByHarness. A session never reads it.
func (a *App) AIUsage(ctx context.Context, o aisession.Options, days int, by string) (AIUsageResult, error) {
	if a.inSession(ctx) {
		return AIUsageResult{}, &AIRefusal{Refusal: &aisession.Refusal{Code: aisession.RefuseNested,
			Message: "an AI session cannot read the usage of sessions"}}
	}
	ctx, err := a.aiScope(ctx)
	if err != nil {
		return AIUsageResult{}, err
	}
	common, _ := aisession.ScopeFrom(ctx)
	if days <= 0 {
		days = DefaultAIUsageDays
	}
	since := time.Now().Add(-time.Duration(min(days, MaxAIUsageDays)) * 24 * time.Hour).UTC().Truncate(time.Second)
	records, err := aisession.ReadUsage(o.Home, common, since)
	if err != nil {
		return AIUsageResult{}, err
	}
	return AIUsageResult{Note: aiUsageNote, Since: since, Rows: aisession.SumUsage(records, by), Sessions: len(records)}, nil
}
