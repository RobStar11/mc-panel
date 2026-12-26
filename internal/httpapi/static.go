package httpapi

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

func staticHandler(frontend fs.FS) http.Handler {
	if frontend == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "Frontend assets are not available.", http.StatusServiceUnavailable)
		})
	}

	fileServer := http.FileServerFS(frontend)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}

		cleaned := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if hasHiddenSegment(cleaned) {
			http.NotFound(w, r)
			return
		}
		if cleaned != "" && cleaned != "." {
			if info, err := fs.Stat(frontend, cleaned); err == nil && !info.IsDir() {
				if strings.HasPrefix(cleaned, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					w.Header().Set("Cache-Control", "no-cache")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
			if strings.HasPrefix(cleaned, "assets/") || path.Ext(cleaned) != "" {
				http.NotFound(w, r)
				return
			}
		}

		index, err := fs.ReadFile(frontend, "index.html")
		if err != nil {
			http.Error(w, "Frontend assets are not built.", http.StatusServiceUnavailable)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write(index)
	})
}

func hasHiddenSegment(cleaned string) bool {
	for _, segment := range strings.Split(cleaned, "/") {
		if strings.HasPrefix(segment, ".") {
			return true
		}
	}
	return false
}
