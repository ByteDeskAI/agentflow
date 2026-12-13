package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/gh"
	"github.com/Helms-AI/agentflow/internal/policy"
)

// PromotionPlan is the exact release PR a developer reviews. GitHub identifies
// the branches by name, so the plan also binds both revisions at review time.
type PromotionPlan struct {
	Repository string `json:"repository"`
	PromoteResult
	HeadSHA   string `json:"head_sha"`
	BaseSHA   string `json:"base_sha"`
	Body      string `json:"body"`
	Bootstrap bool   `json:"bootstrap,omitempty"`
}

type PromotionRequest struct {
	Status string        `json:"status"`
	Plan   PromotionPlan `json:"summary"`
	RunID  int64         `json:"run_id"`
	URL    string        `json:"url"`
}

const promotionWorkflow = "agentflow-promotion.yml"

const agentPromotionBody = "Promotes the approved integration commit. A developer must merge this PR with a merge commit."

var promotionBranch = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

func (a *App) promotionPlan(ctx context.Context, res PromoteResult) (PromotionPlan, *gh.Client, *policy.Gate, error) {
	plan := PromotionPlan{PromoteResult: res, Body: agentPromotionBody}
	local, _, err := config.LoadRepoCore(a.Repo.Dir)
	if err != nil {
		return plan, nil, nil, err
	}
	if !local.Policy.AllowAgentPromotion {
		return plan, nil, nil, errors.New("policy.allow_agent_promotion is disabled in this checkout")
	}
	if res.Base != "main" && res.Base != "master" {
		return plan, nil, nil, errors.New("agent promotion must target main or master, where only a person can merge")
	}
	for _, branch := range []string{res.Head, res.Base} {
		if strings.HasPrefix(branch, "refs/heads/") || !promotionBranch.MatchString(branch) {
			return plan, nil, nil, fmt.Errorf("invalid promotion branch %q", branch)
		}
		if _, err := a.Repo.Git(ctx, "check-ref-format", "refs/heads/"+branch); err != nil {
			return plan, nil, nil, fmt.Errorf("invalid promotion branch %q", branch)
		}
		if !policy.IsProtected(branch, local.Policy.ProtectedBranches) {
			return plan, nil, nil, fmt.Errorf("agent promotion branch %q is not protected in this checkout", branch)
		}
	}
	plan.Repository, err = a.GitHubRepo(ctx)
	if err != nil {
		return plan, nil, nil, err
	}
	client, err := a.GitHub(ctx)
	if err != nil {
		return plan, nil, nil, err
	}
	plan.BaseSHA, err = client.BranchSHA(ctx, plan.Repository, res.Base)
	if err != nil {
		return plan, nil, nil, err
	}
	plan.HeadSHA, err = client.BranchSHA(ctx, plan.Repository, res.Head)
	if err != nil {
		return plan, nil, nil, err
	}
	reviewed, err := plan.reviewedPolicy(ctx, client)
	if err != nil {
		return plan, nil, nil, err
	}
	for _, branch := range []string{res.Head, res.Base} {
		if !policy.IsProtected(branch, reviewed.Policy.ProtectedBranches) {
			return plan, nil, nil, fmt.Errorf("agent promotion branch %q is not protected by the reviewed remote policy", branch)
		}
	}
	local.Policy.MaxAutonomy.Remote = config.Min(local.Policy.MaxAutonomy.Remote, reviewed.Policy.MaxAutonomy.Remote)
	if level := reviewed.Policy.MaxAutonomy.Actions["promote"]; level != "" {
		if local.Policy.MaxAutonomy.Actions == nil {
			local.Policy.MaxAutonomy.Actions = make(map[string]config.Level)
		}
		caps := local.Policy.MaxAutonomy.Actions
		caps["promote"] = config.Min(caps["promote"], level)
	}
	if window := reviewed.Policy.MaxApprovalWindow; window != nil && (local.Policy.MaxApprovalWindow == nil || *window < *local.Policy.MaxApprovalWindow) {
		local.Policy.MaxApprovalWindow = window
	}
	return plan, client, a.Gate.WithConfiguration(a.Repo.GitDir(ctx), a.User, local), nil
}

// reviewedPolicy reads the exact release revision. Only verified absence
// permits a bootstrap, and only the remote integration revision can opt in.
func (p *PromotionPlan) reviewedPolicy(ctx context.Context, client *gh.Client) (*config.Repo, error) {
	const path = ".agentflow/config.yml"
	branch := p.Base
	raw, _, err := client.File(ctx, p.Repository, p.BaseSHA, path, "")
	if api, ok := errors.AsType[*gh.APIError](err); ok && api.Status == http.StatusNotFound {
		absent, treeErr := client.PathAbsentAtCommit(ctx, p.Repository, p.BaseSHA, path)
		if treeErr != nil {
			return nil, fmt.Errorf("verify missing promotion policy on %s: %w", p.Base, treeErr)
		}
		if !absent {
			return nil, fmt.Errorf("cannot bootstrap: %s exists on the remote %s branch", path, p.Base)
		}
		p.Bootstrap = true
		branch = p.Head
		raw, _, err = client.File(ctx, p.Repository, p.HeadSHA, path, "")
	}
	if err != nil {
		return nil, fmt.Errorf("read promotion policy on %s: %w", branch, err)
	}
	reviewed, _, err := config.ParseRepoCore(raw)
	if err != nil {
		return nil, fmt.Errorf("read promotion policy on %s: %w", branch, err)
	}
	if !reviewed.Policy.AllowAgentPromotion {
		return nil, fmt.Errorf("policy.allow_agent_promotion is disabled on the remote %s branch", branch)
	}
	return reviewed, nil
}

func (a *App) agentPromotion(ctx context.Context, res PromoteResult, token string) (any, error) {
	if token != "" {
		return nil, errors.New("local approval tokens cannot authorize agent promotions; review the request in GitHub Actions")
	}
	plan, client, gate, err := a.promotionPlan(ctx, res)
	if err != nil {
		return nil, err
	}
	if policy.IsSessionClient(gate.Client) {
		return nil, policy.ErrSessionReadOnly
	}
	rule := gate.Explain(policy.Remote, "promote", nil, true)
	if rule.Level == config.Suggest {
		d := policy.Decision{Outcome: policy.SuggestOnly, Policy: &rule, Reason: "policy limits agent promotion requests to suggestions"}
		return PendingDecision(gate, d, plan, nil), nil
	}
	if gate.PreviewOnly {
		d := policy.Decision{Outcome: policy.Prepared, Policy: &rule, Reason: "informational preview only"}
		return PendingDecision(gate, d, plan, nil), nil
	}
	existing, err := client.PRForBranches(ctx, plan.Repository, plan.Head, plan.Base)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		if existing.HTMLURL == "" || existing.Head.SHA != plan.HeadSHA || existing.Base.SHA != plan.BaseSHA {
			return nil, errors.New("existing promotion pull request does not match the exact candidate")
		}
		res.URL, res.Exists = existing.HTMLURL, true
		return res, nil
	}
	runID, err := client.WorkflowDispatch(ctx, plan.Repository, promotionWorkflow, plan.Base, map[string]string{
		"head_branch": plan.Head,
		"head_sha":    plan.HeadSHA,
		"base_branch": plan.Base,
		"base_sha":    plan.BaseSHA,
		"bootstrap":   strconv.FormatBool(plan.Bootstrap),
		"ttl_seconds": strconv.FormatInt(int64(min(rule.Window, 24*time.Hour)/time.Second), 10),
	})
	a.audit(policy.Remote, "promote", plan, err)
	if err != nil {
		return nil, err
	}
	return PromotionRequest{
		Status: "awaiting_approval",
		Plan:   plan,
		RunID:  runID,
		URL:    fmt.Sprintf("https://github.com/%s/actions/runs/%d", plan.Repository, runID),
	}, nil
}
