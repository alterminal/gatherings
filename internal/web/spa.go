package web

import (
	"io/fs"
	"net/http"

	"gatherings/frontend"
)

// fallbackHTML is shown when the React front end has not been built yet
// (dist/ only holds its placeholder): go build still succeeds, and the
// message points to the build command instead of serving a blank page.
const fallbackHTML = `<!DOCTYPE html>
<html lang="zh-Hant">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Gatherings</title>
</head>
<body style="font-family: -apple-system, 'PingFang TC', 'Noto Sans TC', sans-serif; max-width: 40rem; margin: 4rem auto; padding: 0 1rem; line-height: 1.7;">
<h1>前端尚未建置</h1>
<p>請先在 <code>frontend/</code> 目錄執行 <code>pnpm install &amp;&amp; pnpm build</code>，再重新建置並啟動 Go 伺服器。</p>
</body>
</html>
`

// ServeSPAIndex writes the React app's index.html, letting its client-side
// router pick the page. Cache-Control is no-store so a fresh deploy's new
// hashed asset names are picked up on the next load.
func ServeSPAIndex(w http.ResponseWriter, r *http.Request) {
	data, err := frontend.Dist.ReadFile("dist/index.html")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err != nil {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(fallbackHTML))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

// RegisterSPAAssets mounts the built front end's static files: the hashed
// bundle under /assets/ (safe to cache forever, the names change with
// content) and the public favicon. Page routes themselves are served by
// ServeSPAIndex where the handlers register them.
func RegisterSPAAssets(mux *http.ServeMux) {
	sub, err := fs.Sub(frontend.Dist, "dist")
	if err != nil {
		// dist is embedded at compile time, so Sub cannot fail; keep the
		// guard rather than panicking at startup if the embed changes.
		return
	}
	files := http.FileServerFS(sub)
	mux.Handle("GET /assets/", cacheControl("public, max-age=31536000, immutable", files))
	mux.Handle("GET /favicon.svg", cacheControl("public, max-age=3600", files))
}

func cacheControl(value string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", value)
		next.ServeHTTP(w, r)
	})
}
