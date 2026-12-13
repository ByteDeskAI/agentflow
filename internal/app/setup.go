package app

import (
	"context"
	"fmt"

	"github.com/Helms-AI/agentflow/internal/gitx"
	"github.com/Helms-AI/agentflow/internal/setup"
)

// InitResult is what `agentflow init` wrote: repo files, then the release setup.
type InitResult struct {
	Files   *setup.Result      `json:"files"`
	Release *ReleaseInitResult `json:"release,omitempty"`
}

// InitRepo runs `agentflow init` for the repository containing dir: it writes the repo
// templates, then detects deployable units and writes the release-please files.
func InitRepo(ctx context.Context, dir, client string, force bool) (*InitResult, error) {
	return InitRepoWith(ctx, dir, client, setup.InitOptions{Force: force})
}

// InitRepoWith is InitRepo with a provider selection. The selection is saved
// with the repo files, before release setup, so a release setup failure
// leaves the chosen providers in place.
func InitRepoWith(ctx context.Context, dir, client string, opt setup.InitOptions) (*InitResult, error) {
	repo, err := gitx.Open(ctx, dir)
	if err != nil {
		return nil, err
	}
	res := &InitResult{}
	if res.Files, err = setup.InitWith(ctx, repo.Dir, opt); err != nil {
		return res, err
	}
	a, err := Open(ctx, repo.Dir, client)
	if err != nil {
		return res, err
	}
	if res.Release, err = a.releaseInit(ctx, "", false, true); err != nil {
		return res, fmt.Errorf("release setup: %w (fix it, then run agentflow release init)", err)
	}
	return res, nil
}

// RemoveRepo runs `agentflow remove` for the repository containing dir.
func RemoveRepo(ctx context.Context, dir string, opt setup.RemoveOptions) (*setup.Result, error) {
	repo, err := gitx.Open(ctx, dir)
	if err != nil {
		return nil, err
	}
	return setup.Remove(ctx, repo.Dir, opt)
}
