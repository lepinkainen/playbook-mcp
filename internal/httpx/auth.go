package httpx

import (
	"crypto/subtle"
	"log/slog"
	"net/http"
	"strings"
)

// RequireBearer wraps next with a bearer-token check against the
// Authorization header, using a constant-time comparison. A missing or
// mismatched token gets 401 with a WWW-Authenticate challenge, logged with
// the remote address and path so a brute-force attempt is visible — never
// with the supplied token, not even truncated.
func RequireBearer(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || subtle.ConstantTimeCompare([]byte(v), []byte(token)) != 1 {
			slog.Warn("playbook: rejected unauthenticated request", "remote_addr", r.RemoteAddr, "path", r.URL.Path)
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
