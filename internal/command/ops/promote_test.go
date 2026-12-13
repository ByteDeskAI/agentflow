package ops_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/gh"
)

func TestAgentPromotionRequestsProtectedGitHubApproval(t *testing.T) {
	const (
		optIn  = "agentflow: 1\npolicy: {allow_agent_promotion: true}\n"
		head   = "1111111111111111111111111111111111111111"
		base   = "2222222222222222222222222222222222222222"
		runURL = "https://github.com/acme/app/actions/runs/761"
	)
	r := newOpsRepo(t, optIn, "autonomy: {remote: auto}\n")
	r.git(t, "remote", "add", "origin", "https://github.com/acme/app.git")
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("PROMOTE_HEAD", head)
	t.Setenv("PROMOTE_BASE", base)
	t.Setenv("PROMOTE_POLICY", base64.StdEncoding.EncodeToString([]byte(optIn)))
	t.Setenv("PROMOTE_HEAD_POLICY", base64.StdEncoding.EncodeToString([]byte(optIn)))
	t.Setenv("PROMOTE_BASE_CONFIG", "present")
	postLog := filepath.Join(t.TempDir(), "post.json")
	t.Setenv("PROMOTE_POST_LOG", postLog)
	r.fakeGH(t, `#!/bin/sh
if [ "$1" = --version ]; then echo "gh version 2.70.0"; exit 0; fi
if [ "$1 $2 $3 $4" != "api --hostname github.com --method" ]; then exit 99; fi
method="$5"
for last; do :; done
case "$method $last" in
  "GET repos/acme/app/contents/.agentflow/config.yml?ref=$PROMOTE_BASE")
    case "$PROMOTE_BASE_CONFIG" in
      missing|hidden|truncated) printf 'HTTP/1.1 404 Not Found\r\n\r\n{}'; exit 1 ;;
      forbidden) printf 'HTTP/1.1 403 Forbidden\r\n\r\n{}'; exit 1 ;;
    esac ;;
esac
printf 'HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n'
case "$method $last" in
  "GET repos/acme/app/git/ref/heads/main")
    printf '{"ref":"refs/heads/main","object":{"type":"commit","sha":"%s"}}' "$PROMOTE_BASE" ;;
  "GET repos/acme/app/git/ref/heads/develop")
    printf '{"ref":"refs/heads/develop","object":{"type":"commit","sha":"%s"}}' "$PROMOTE_HEAD" ;;
  "GET repos/acme/app/contents/.agentflow/config.yml?ref=$PROMOTE_BASE")
    printf '{"encoding":"base64","content":"%s"}' "$PROMOTE_POLICY" ;;
  "GET repos/acme/app/contents/.agentflow/config.yml?ref=$PROMOTE_HEAD")
    printf '{"encoding":"base64","content":"%s"}' "$PROMOTE_HEAD_POLICY" ;;
  "GET repos/acme/app/git/commits/$PROMOTE_BASE")
    printf '{"sha":"%s","tree":{"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}' "$PROMOTE_BASE" ;;
  "GET repos/acme/app/git/trees/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
    if [ "$PROMOTE_BASE_CONFIG" = hidden ]; then
      printf '{"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","truncated":false,"tree":[{"path":".agentflow","type":"tree","sha":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}]}'
    elif [ "$PROMOTE_BASE_CONFIG" = truncated ]; then
      printf '{"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","truncated":true,"tree":[]}'
    else
      printf '{"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","truncated":false,"tree":[]}'
    fi ;;
  "GET repos/acme/app/git/trees/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
    printf '{"sha":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","truncated":false,"tree":[{"path":"config.yml","type":"blob"}]}' ;;
  "GET repos/acme/app/pulls?base=main&head=acme%3Adevelop&state=open")
    printf '[]' ;;
  "POST repos/acme/app/actions/workflows/agentflow-promotion.yml/dispatches")
    cat > "$PROMOTE_POST_LOG"
    printf '{"workflow_run_id":761}' ;;
  *) exit 99 ;;
esac
`)

	request := func(t *testing.T, bootstrap bool) {
		t.Helper()
		_, env, err := r.cli(t, true, "promote", "--from", "develop", "--yes")
		var request app.PromotionRequest
		if err != nil || json.Unmarshal(env.Out.Bytes(), &request) != nil || request.Status != "awaiting_approval" ||
			request.RunID != 761 || request.URL != runURL || len(env.Tokens) != 0 ||
			request.Plan.HeadSHA != head || request.Plan.BaseSHA != base || request.Plan.Bootstrap != bootstrap {
			t.Fatalf("agent request: %v, output %s", err, &env.Out)
		}
		data, err := os.ReadFile(postLog)
		var post struct {
			Ref              string            `json:"ref"`
			Inputs           map[string]string `json:"inputs"`
			ReturnRunDetails bool              `json:"return_run_details"`
		}
		if err != nil || json.Unmarshal(data, &post) != nil || !post.ReturnRunDetails || post.Ref != "main" ||
			post.Inputs["head_branch"] != "develop" || post.Inputs["head_sha"] != head ||
			post.Inputs["base_branch"] != "main" || post.Inputs["base_sha"] != base ||
			post.Inputs["bootstrap"] != fmt.Sprint(bootstrap) {
			t.Fatalf("exact dispatch: %v: %s", err, data)
		}
	}
	t.Run("checkout cannot opt in by itself", func(t *testing.T) {
		t.Setenv("PROMOTE_POLICY", base64.StdEncoding.EncodeToString([]byte("agentflow: 1\n")))
		_, _, err := r.cli(t, true, "promote", "--from", "develop", "--yes")
		if err == nil || !strings.Contains(err.Error(), "disabled on the remote") {
			t.Fatalf("unreviewed setting: %v", err)
		}
	})
	t.Run("suggest ceiling still holds", func(t *testing.T) {
		t.Setenv("PROMOTE_POLICY", base64.StdEncoding.EncodeToString([]byte("policy: {allow_agent_promotion: true, max_autonomy: {remote: suggest}}\n")))
		_, env, err := r.cli(t, true, "promote", "--from", "develop", "--yes")
		if err != nil || !strings.Contains(env.Out.String(), `"status": "suggest"`) {
			t.Fatalf("suggest ceiling: %v, output %s", err, &env.Out)
		}
	})
	t.Run("release merge bases only", func(t *testing.T) {
		_, _, err := r.cli(t, true, "promote", "--from", "main", "--to", "develop")
		if err == nil || !strings.Contains(err.Error(), "must target main or master") {
			t.Fatalf("invalid base: %v", err)
		}
	})

	t.Run("full refs cannot masquerade as protected branch names", func(t *testing.T) {
		_, _, err := r.cli(t, true, "promote", "--from", "refs/heads/develop")
		if err == nil || !strings.Contains(err.Error(), "invalid promotion branch") {
			t.Fatalf("full ref: %v", err)
		}
	})

	t.Run("local approvals cannot authorize an agent promotion", func(t *testing.T) {
		_, _, err := r.cli(t, true, "promote", "--from", "develop", "--confirm-token", "local-approval")
		if err == nil || !strings.Contains(err.Error(), "local approval tokens cannot authorize") {
			t.Fatalf("local approval: %v", err)
		}
		if _, err := os.Stat(postLog); !os.IsNotExist(err) {
			t.Fatalf("local approval dispatched a workflow: %v", err)
		}
	})
	request(t, false)
	t.Run("bootstrap is shown and bound to the exact request", func(t *testing.T) {
		t.Setenv("PROMOTE_BASE_CONFIG", "missing")
		request(t, true)
	})
	t.Run("bootstrap refuses a checkout-only opt-in", func(t *testing.T) {
		t.Setenv("PROMOTE_BASE_CONFIG", "missing")
		t.Setenv("PROMOTE_HEAD_POLICY", base64.StdEncoding.EncodeToString([]byte("agentflow: 1\n")))
		_, _, err := r.cli(t, true, "promote", "--from", "develop", "--yes")
		if err == nil || !strings.Contains(err.Error(), "disabled on the remote develop branch") {
			t.Fatalf("missing remote integration opt-in: %v", err)
		}
	})
	t.Run("bootstrap refuses an explicit release opt-out", func(t *testing.T) {
		t.Setenv("PROMOTE_POLICY", base64.StdEncoding.EncodeToString([]byte("policy: {allow_agent_promotion: false}\n")))
		_, _, err := r.cli(t, true, "promote", "--from", "develop", "--yes")
		if err == nil || !strings.Contains(err.Error(), "disabled on the remote main branch") {
			t.Fatalf("explicitly disabled: %v", err)
		}
	})
	t.Run("bootstrap refuses a contents 404 for an existing config", func(t *testing.T) {
		t.Setenv("PROMOTE_BASE_CONFIG", "hidden")
		_, _, err := r.cli(t, true, "promote", "--from", "develop", "--yes")
		if err == nil || !strings.Contains(err.Error(), "exists on the remote main branch") {
			t.Fatalf("unreadable config: %v", err)
		}
	})
	t.Run("bootstrap refuses an incomplete release tree", func(t *testing.T) {
		t.Setenv("PROMOTE_BASE_CONFIG", "truncated")
		_, _, err := r.cli(t, true, "promote", "--from", "develop", "--yes")
		if err == nil || !strings.Contains(err.Error(), "did not return the complete commit tree") {
			t.Fatalf("incomplete tree: %v", err)
		}
	})
	t.Run("bootstrap refuses a release-config permission error", func(t *testing.T) {
		t.Setenv("PROMOTE_BASE_CONFIG", "forbidden")
		_, _, err := r.cli(t, true, "promote", "--from", "develop", "--yes")
		if !errors.Is(err, gh.ErrPermission) {
			t.Fatalf("permission error: %v", err)
		}
	})
}
