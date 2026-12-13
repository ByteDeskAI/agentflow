package webui

import (
	"net/http"
	"strings"

	"github.com/Helms-AI/agentflow/internal/harness/acpregistry"
)

// harnessIconPolicy lets a harness icon do nothing but be drawn: it may
// load nothing, run nothing and, opened by itself, is sandboxed.
const harnessIconPolicy = "default-src 'none'; style-src 'unsafe-inline'; sandbox"

// harnessIcon serves GET /harness-icons/<id>.svg: the icon of an agent in
// the pinned ACP registry copy, a public file that holds nothing of a
// repository, so it needs no session (a style sheet cannot send one). The
// page draws it as a CSS mask and never as markup. Only a file
// acpregistry.Icon accepts is served.
func harnessIcon(w http.ResponseWriter, r *http.Request) {
	id, ok := strings.CutSuffix(r.PathValue("file"), ".svg")
	icon, found := acpregistry.Icon(id)
	if !ok || !found {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Content-Security-Policy", harnessIconPolicy)
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	// G705: the bytes are an embedded file that acpregistry.SafeIcon accepted, served as an
	// image under a CSP of default-src 'none' and sandbox, never as HTML.
	_, _ = w.Write(icon) //nolint:gosec
}
