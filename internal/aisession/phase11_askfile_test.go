package aisession

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
)

// The ask file of any request the transport carries can be read back: the
// worst growth from the frame's bytes to the file stays within askGrowth,
// and the read limit is the frame limit times askGrowth.
func TestPhase11AskFileHoldsAnyRequestTheFrameCarries(t *testing.T) {
	if maxAskFile() != int64(acp.SessionLimits.MaxFrame)*askGrowth {
		t.Fatalf("maxAskFile %d", maxAskFile())
	}
	st, id := queueRig(t)
	const n = 64 << 10
	for name, c := range map[string]struct {
		value string // as the frame carries it
		ask   func(v string) AskRecord
	}{
		"U+0085 in a command": {strings.Repeat("\u0085", n), func(v string) AskRecord {
			return AskRecord{Kind: KindTerminal, Line: VisibleRaw(quoteLine("runit", []string{v}), 0)}
		}},
		"quotes in a command": {strings.Repeat("'", n), func(v string) AskRecord {
			return AskRecord{Kind: KindTerminal, Line: VisibleRaw(quoteLine("runit", []string{v}), 0)}
		}},
		"U+0085 in a write's path": {strings.Repeat("\u0085", n), func(v string) AskRecord {
			p := VisibleRaw(v, 0)
			return AskRecord{Kind: KindWrite, Paths: []string{p}, ResolvedPaths: []string{p}, Diff: &AskDiff{Path: p}}
		}},
		"literal marks in a write's path": {strings.Repeat("<U+", n/3), func(v string) AskRecord {
			p := VisibleRaw(v, 0)
			return AskRecord{Kind: KindWrite, Paths: []string{p}, ResolvedPaths: []string{p}, Diff: &AskDiff{Path: p}}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			a := c.ask(c.value)
			a.ID, a.Session, a.ExpiresAt = newAskID(), id, time.Now().Add(time.Minute)
			if err := st.PutAsk(a); err != nil {
				t.Fatal(err)
			}
			p, _ := st.askPath(id, a.ID, ".json")
			info, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			// The value as a frame encodes it at its shortest (no HTML escaping).
			var buf bytes.Buffer
			enc := json.NewEncoder(&buf)
			enc.SetEscapeHTML(false)
			_ = enc.Encode(c.value)
			frame := bytes.TrimSpace(buf.Bytes())
			growth := float64(info.Size()) / float64(len(frame))
			t.Logf("growth %.2f", growth)
			if growth > askGrowth {
				t.Errorf("the ask file is %.1f times the frame's bytes, more than %d", growth, askGrowth)
			}
			got, err := st.GetAsk(id, a.ID)
			if err != nil || got.Line != a.Line || len(got.Paths) != len(a.Paths) {
				t.Errorf("the ask does not read back: %v", err)
			}
		})
	}
}
