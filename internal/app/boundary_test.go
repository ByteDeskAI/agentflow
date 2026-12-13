package app

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/boundary"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/gitx"
)

func TestSessionScopeAndBoundaryExplain(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	t.Setenv(boundary.SessionEnv, "")
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "https://github.com/o/home.git"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	future := time.Now().AddDate(0, 1, 0).Format(time.DateOnly)
	u := &config.User{}
	u.Boundary.Allow = []config.BoundaryAllow{
		{From: "o/home", To: "o/target", Actions: []string{"local", "remote"}, Expires: future},
		{From: "o/home", To: "o/old", Actions: []string{"local"}, Expires: "2020-01-01"},
		{From: "o/elsewhere", To: "o/target", Actions: []string{"local"}},
	}
	old := AccountUser
	AccountUser = func() *config.User { return u }
	t.Cleanup(func() { AccountUser = old })
	a := &App{Repo: &gitx.Repo{Dir: dir}}

	home, allow := a.SessionScope(t.Context())
	if home.Slug != "o/home" || len(allow) != 1 || allow[0].To != "o/target" {
		t.Fatalf("scope: %+v %+v", home, allow)
	}
	text := ScopeText(home, allow)
	if !strings.Contains(text, "home is o/home") || !strings.Contains(text, "o/target (local, remote, until "+future+")") {
		t.Errorf("scope text: %s", text)
	}
	res, err := a.PolicyExplainAction(t.Context(), "boundary")
	if err != nil {
		t.Fatal(err)
	}
	p, ok := res.(*BoundaryPolicy)
	if !ok || p.Home != "o/home" || len(p.Allowances) != 3 {
		t.Fatalf("explain: %+v", res)
	}
	if !p.Allowances[0].AppliesHere || p.Allowances[1].Active || !p.Allowances[1].Expired || p.Allowances[2].AppliesHere {
		t.Errorf("allowances: %+v", p.Allowances)
	}
}
