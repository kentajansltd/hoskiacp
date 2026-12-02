package web

import (
	"crypto/sha256"
	"encoding/base64"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"

	"github.com/kentajansltd/hoskiacp/internal/webui"
)

// uiHandler serves the embedded SvelteKit build as a single-page app.
type uiHandler struct {
	fsys  fs.FS
	files http.Handler
	index []byte
	csp   string
}

var inlineScriptRe = regexp.MustCompile(`(?s)<script(?:\s[^>]*)?>(.*?)</script>`)

func newUIHandler() *uiHandler { return newUIHandlerFS(webui.FS()) }

func newUIHandlerFS(fsys fs.FS) *uiHandler {
	h := &uiHandler{fsys: fsys, files: http.FileServerFS(fsys)}
	h.index, _ = fs.ReadFile(fsys, "index.html")
	// SvelteKit's SPA shell boots with a small inline script. Instead of
	// allowing 'unsafe-inline', hash every inline script at startup.
	var hashes []string
	for _, m := range inlineScriptRe.FindAllSubmatch(h.index, -1) {
		if strings.Contains(string(m[0][:strings.Index(string(m[0]), ">")]), "src=") {
			continue
		}
		sum := sha256.Sum256(m[1])
		hashes = append(hashes, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
	}
	h.csp = "default-src 'self'; script-src 'self' " + strings.Join(hashes, " ") +
		"; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'; object-src 'none'"
	return h
}

func (h *uiHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if h.index == nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte("HoskiaCP arayüzü derlenmemiş: 'make ui' çalıştırın.\n"))
		return
	}
	p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if p != "" && p != "index.html" {
		if st, err := fs.Stat(h.fsys, p); err == nil && !st.IsDir() {
			if strings.HasPrefix(p, "_app/immutable/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			h.files.ServeHTTP(w, r)
			return
		}
	}
	// SPA fallback: every other path gets the app shell.
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(h.index)
}
