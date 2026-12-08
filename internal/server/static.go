package server

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

const placeholderHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Jolt</title>
<style>
:root{color-scheme:light dark;--bg:#fafafa;--fg:#18181b;--muted:#52525b;--code:#f4f4f5}
@media (prefers-color-scheme:dark){:root{--bg:#09090b;--fg:#fafafa;--muted:#a1a1aa;--code:#27272a}}
body{background:var(--bg);color:var(--fg);font:16px/1.6 system-ui,sans-serif;margin:0;padding:48px 16px}
main{max-width:620px;margin:0 auto}h1{margin:0 0 8px}p{color:var(--muted)}
code{background:var(--code);padding:2px 6px;border-radius:4px;font-size:14px}
</style></head>
<body><main>
<h1>⚡ Jolt backend is running</h1>
<p>The frontend has not been built into this binary yet.</p>
<p>Build everything with <code>make build</code>, or run the Vite dev server with
<code>cd web &amp;&amp; bun install &amp;&amp; bun run dev</code> and open <code>http://localhost:5173</code>.</p>
<p>The JSON API is live: try <a href="/api/me"><code>/api/me</code></a>.</p>
</main></body></html>`

// staticHandler serves the embedded build with an SPA fallback to
// index.html, or a placeholder page before the frontend is built.
func (s *Server) staticHandler() http.Handler {
	hasIndex := false
	if s.Static != nil {
		if fi, err := fs.Stat(s.Static, "index.html"); err == nil && !fi.IsDir() {
			hasIndex = true
		}
	}
	files := http.FileServerFS(s.Static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/auth/") {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		if !hasIndex {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Write([]byte(placeholderHTML))
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name != "" && name != "index.html" {
			if fi, err := fs.Stat(s.Static, name); err == nil && !fi.IsDir() {
				if strings.HasPrefix(name, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					w.Header().Set("Cache-Control", "public, max-age=3600")
				}
				files.ServeHTTP(w, r)
				return
			}
			if path.Ext(name) != "" && !strings.HasSuffix(name, ".html") {
				http.NotFound(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, s.Static, "index.html")
	})
}
