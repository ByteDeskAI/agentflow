package app

import (
	"context"
	"errors"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/harness"
)

// Installing a harness for a person who asked (ADR "Harness fixes a person
// runs"). Only a person starts it: at their own terminal, or with Install
// on the Harnesses page. The requester is read from the context
// (WithHarnessRequester), never from an input, and an agent, a session, a
// plugin and the daemon on its own are refused.

// Statuses of a HarnessFixResult.
const (
	HarnessFixInstalled = "installed"
	HarnessFixFailed    = "failed"
	HarnessFixCancelled = "cancelled"
)

// HarnessFixResult is how an install ended.
type HarnessFixResult struct {
	Harness string `json:"harness"`
	// Kind is harness.FixInstall or harness.FixSignIn.
	Kind string `json:"kind,omitempty"`
	// Command is the command that ran, as the person saw it.
	Command string `json:"command"`
	Status  string `json:"status"` // installed (also: signed in), failed, cancelled
	// Code is the harness.Install* code; ExitCode the package manager's.
	Code     string `json:"code"`
	ExitCode int    `json:"exit_code"`
	Message  string `json:"message"`
	// After is the harness as detection sees it once the install ended:
	// its new state and, when something is still missing, the next fix.
	After *harness.Harness `json:"after,omitempty"`
}

type harnessFixOutputKey struct{}

// WithHarnessFixOutput gives HarnessFix a function that receives each line
// the package manager prints. It is never part of an operation's input.
func WithHarnessFixOutput(ctx context.Context, line func(string)) context.Context {
	return context.WithValue(ctx, harnessFixOutputKey{}, line)
}

// HarnessFixOutput is the function WithHarnessFixOutput put on ctx, or nil.
func HarnessFixOutput(ctx context.Context) func(string) {
	line, _ := ctx.Value(harnessFixOutputKey{}).(func(string))
	return line
}

// harnessFixNeedsPerson is the refusal for every requester but a person.
func harnessFixNeedsPerson(id string) error {
	return &AIRefusal{Refusal: &aisession.Refusal{Code: aisession.AnswerNeedsPerson,
		Message: "Only you install a harness.",
		Fix:     "Press Install on the console's Harnesses page, or run agentflow ai harnesses fix " + id + " in your own terminal."}}
}

func (a *App) harnessInstaller(ctx context.Context) (harness.Installer, error) {
	d, _ := ctx.Value(harnessDetectorKey{}).(harness.Detector)
	if d == nil {
		var err error
		if d, err = NewHarnessDetector(a); err != nil {
			return nil, err
		}
	}
	in, ok := d.(harness.Installer)
	if !ok {
		return nil, ErrNoHarnessDetector
	}
	return in, nil
}

// HarnessFixPlan says what installing the harness id would run, for the
// person to read before they agree.
func (a *App) HarnessFixPlan(ctx context.Context, id string) (harness.InstallPlan, error) {
	if harnessRequester(ctx) != harness.RequesterPerson {
		return harness.InstallPlan{}, harnessFixNeedsPerson(id)
	}
	in, err := a.harnessInstaller(ctx)
	if err != nil {
		return harness.InstallPlan{}, err
	}
	plan, err := in.PlanInstall(ctx, id)
	if errors.Is(err, harness.ErrNoInstall) {
		return harness.InstallPlan{}, &AIRefusal{Refusal: &aisession.Refusal{Code: "no_install",
			Message: "agentflow has no install to run for " + id + " right now.",
			Fix:     "Run agentflow ai harnesses --all --id " + id + " to see its state and what it needs."}}
	}
	return plan, err
}

// HarnessFix installs the harness id. seen is the command the person
// agreed to; the install is refused when it is no longer what would run.
// After a successful install the harness is probed, so the result carries
// its new state.
func (a *App) HarnessFix(ctx context.Context, id, seen string) (HarnessFixResult, error) {
	plan, err := a.HarnessFixPlan(ctx, id)
	if err != nil {
		return HarnessFixResult{}, err
	}
	if seen == "" || seen != plan.Display {
		return HarnessFixResult{}, &AIRefusal{Refusal: &aisession.Refusal{Code: "plan_changed",
			Message: "The install for " + id + " is no longer the command you were shown.",
			Fix:     "Look at it again and start the install once more."}}
	}
	in, err := a.harnessInstaller(ctx)
	if err != nil {
		return HarnessFixResult{}, err
	}
	res := in.RunInstall(ctx, plan, HarnessFixOutput(ctx))
	out := HarnessFixResult{Harness: id, Kind: harness.FixInstall, Command: plan.Display, Code: res.Code, ExitCode: res.ExitCode, Status: HarnessFixFailed}
	switch res.Code {
	case harness.InstallOK:
		out.Status = HarnessFixInstalled
	case harness.InstallCancelled:
		out.Status, out.Message = HarnessFixCancelled, "The install was stopped. Part of the package may be left in agentflow's tools folder; installing again replaces it."
		return out, nil
	case harness.InstallNoProgram:
		out.Message = res.Missing + " is not on the PATH agentflow may use, so nothing was installed. Install " + installNeeds(res.Missing) + " first."
		return out, nil
	case harness.InstallBusy:
		out.Message = "Another install is running. Wait for it to end."
		return out, nil
	case harness.InstallTimeout:
		out.Message = "The install did not end within " + harness.DefaultInstallTimeout.String() + " and was stopped."
		return out, nil
	case harness.InstallLaunch:
		out.Message = "agentflow could not start " + plan.Program + "."
		return out, nil
	default:
		out.Message = plan.Program + " ended with an error. Its output says why."
		return out, nil
	}
	// The harness is new: look for it and ask it one question, as a probe does.
	if d, ok := in.(harness.Detector); ok {
		// The install is done even when the person stops waiting here.
		rep, err := d.Detect(context.WithoutCancel(ctx), harness.DetectOptions{All: true, IDs: []string{id}, Probe: true, Requester: harness.RequesterPerson})
		if err == nil && len(rep.Harnesses) == 1 {
			h := rep.Harnesses[0]
			out.After = &h
		}
	}
	out.Message = harnessFixOutcome(out.After)
	return out, nil
}

// installNeeds names what provides a missing program.
func installNeeds(program string) string {
	switch program {
	case "npm", "node":
		return "Node.js"
	case "uv":
		return "uv"
	}
	return program
}

// harnessFixOutcome says where the harness stands after its install.
func harnessFixOutcome(h *harness.Harness) string {
	switch {
	case h == nil:
		return "Installed."
	case h.State == harness.StateNeedsAuth:
		return "Installed. " + h.Name + " now needs you to sign in."
	case h.State == harness.StateNotInstalled || h.State == harness.StateAdapterAvailable:
		return "The package was installed, but agentflow still does not find " + h.Command + "."
	case h.Fix != nil:
		return "Installed. One more step is left: " + h.Fix.Text
	}
	return "Installed. " + h.Name + " answered and is ready."
}

func (a *App) harnessSignInRunner(ctx context.Context) (harness.SignInRunner, error) {
	d, _ := ctx.Value(harnessDetectorKey{}).(harness.Detector)
	if d == nil {
		var err error
		if d, err = NewHarnessDetector(a); err != nil {
			return nil, err
		}
	}
	r, ok := d.(harness.SignInRunner)
	if !ok {
		return nil, ErrNoHarnessDetector
	}
	return r, nil
}

// HarnessSignInPlan says what signing in to id with method runs ("" is
// agentflow's own login command), for the person to read first.
func (a *App) HarnessSignInPlan(ctx context.Context, id, method string) (harness.LoginPlan, error) {
	if harnessRequester(ctx) != harness.RequesterPerson {
		return harness.LoginPlan{}, &AIRefusal{Refusal: &aisession.Refusal{Code: aisession.AnswerNeedsPerson,
			Message: "Only you sign in to a harness.",
			Fix:     "Press Sign in on the console's Harnesses page, or run agentflow ai harnesses fix " + id + " --sign-in in your own terminal."}}
	}
	r, err := a.harnessSignInRunner(ctx)
	if err != nil {
		return harness.LoginPlan{}, err
	}
	plan, err := r.PlanLogin(ctx, id, method)
	if errors.Is(err, harness.ErrNoSignIn) {
		return harness.LoginPlan{}, &AIRefusal{Refusal: &aisession.Refusal{Code: "no_sign_in",
			Message: "agentflow has no sign-in command to run for " + id + " right now.",
			Fix:     "Run agentflow ai harnesses --all --id " + id + " to see its sign-in methods."}}
	}
	return plan, err
}

// HarnessSignIn runs the sign-in of harness id for a person. seen is the
// command they agreed to. It ends well only when agentflow sees the
// sign-in: the command's exit code alone is not the answer. Where agentflow
// has no sign-in check the result says it does not know.
func (a *App) HarnessSignIn(ctx context.Context, id, method, seen string) (HarnessFixResult, error) {
	plan, err := a.HarnessSignInPlan(ctx, id, method)
	if err != nil {
		return HarnessFixResult{}, err
	}
	if seen == "" || seen != plan.Display {
		return HarnessFixResult{}, &AIRefusal{Refusal: &aisession.Refusal{Code: "plan_changed",
			Message: "The sign-in for " + id + " is no longer the command you were shown.",
			Fix:     "Look at it again and start the sign-in once more."}}
	}
	r, err := a.harnessSignInRunner(ctx)
	if err != nil {
		return HarnessFixResult{}, err
	}
	res := r.RunLogin(ctx, plan, HarnessFixOutput(ctx))
	out := HarnessFixResult{Harness: id, Kind: harness.FixSignIn, Command: plan.Display, Code: res.Code, ExitCode: res.ExitCode, Status: HarnessFixFailed}
	switch res.Code {
	case harness.InstallOK:
	case harness.InstallCancelled:
		out.Status, out.Message = HarnessFixCancelled, "The sign-in was stopped."
		return out, nil
	case harness.InstallBusy:
		out.Message = "Another install or sign-in is running. Wait for it to end."
		return out, nil
	case harness.InstallTimeout:
		out.Message = "The sign-in did not end within " + harness.DefaultInstallTimeout.String() + " and was stopped."
		return out, nil
	case harness.InstallLaunch:
		out.Message = "agentflow could not start " + plan.Argv0 + "."
		return out, nil
	default:
		out.Message = plan.Argv0 + " ended with an error. Its output says why. If it needs you to type something, run it in your own terminal: " + plan.Display
		return out, nil
	}
	// Ask the harness again: the answer is the check's, not the exit code.
	if d, ok := r.(harness.Detector); ok {
		rep, err := d.Detect(context.WithoutCancel(ctx), harness.DetectOptions{All: true, IDs: []string{id}, Probe: true, Requester: harness.RequesterPerson})
		if err == nil && len(rep.Harnesses) == 1 {
			h := rep.Harnesses[0]
			out.After = &h
		}
	}
	switch {
	case out.After != nil && out.After.Auth.Status == harness.SignedIn:
		out.Status, out.Message = HarnessFixInstalled, "Signed in. "+plan.Name+" is ready."
	case out.After != nil && out.After.Auth.Status == harness.SignedOut:
		out.Message = "The sign-in command finished, but " + plan.Name + " is still signed out."
	default:
		out.Status, out.Message = HarnessFixInstalled, "The sign-in command finished. agentflow cannot check this harness's sign-in; start a session to confirm it."
	}
	return out, nil
}
