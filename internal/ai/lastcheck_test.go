package ai

import (
	"testing"

	"github.com/Helms-AI/agentflow/internal/aisession"
)

// The last check reads JSON string by string: an assignment whose quotes
// JSON escapes, or a secret joined when the transcript stores the record,
// is still found.
func TestLastCheckReadsStoredJSON(t *testing.T) {
	split := Record(Manifest{Targets: []Target{{ID: "pass\u200bword = \"abcdefghijklmnop\""}}})
	if !secretInJSON(aisession.Sanitize(split, 0)) {
		t.Error("a secret joined in the stored record passes")
	}
	if !secretInJSON(`{"fixed":{"note":"password = \"abcdefghijklmnop\""}}`) {
		t.Error("an assignment with escaped quotes passes")
	}
	if secretInJSON(Record(Manifest{Targets: []Target{{ID: ShownLine("pass\u200bword = \"abcdefghijklmnop\"", 1024)}}})) {
		t.Error("a shown ID is refused")
	}
}
