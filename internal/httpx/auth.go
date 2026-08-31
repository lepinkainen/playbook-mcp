package httpx

import (
	"crypto/subtle"
	"net/http"
	"strings"
)

// RequireBearer wraps next with a bearer-token check against the
// Authorization header, using a constant-time comparison. A missing or
// mismatched token gets 401 with a WWW-Authenticate challenge.
func RequireBearer(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || subtle.ConstantTimeCompare([]byte(v), []byte(token)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
