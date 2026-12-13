package ops

import (
	"context"
	"io"

	"github.com/Helms-AI/agentflow/internal/aicompare"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/command"
)

// Test seams of ai_compare.go for the external tests.

// SetCompareTestInvoker sets the Invoker a foreground ai compare runs its
// tests through.
func SetCompareTestInvoker(inv command.Invoker) (restore func()) {
	old := compareTestInvoker
	compareTestInvoker = func() command.Invoker { return inv }
	return func() { compareTestInvoker = old }
}

// RunCompareTests is the test step of a person's foreground ai compare.
func RunCompareTests(ctx context.Context, env command.CLIEnv, a *app.App, id aicompare.ID) (any, error) {
	return runCompareTests(ctx, env, a, id)
}

// PrintCompareView prints one compare as agentflow ai compare status does.
func PrintCompareView(w io.Writer, v aicompare.View) { printCompareView(w, v) }

// PrintCompareList is printCompareList.
func PrintCompareList(w io.Writer, l app.AICompareList) { printCompareList(w, l) }
