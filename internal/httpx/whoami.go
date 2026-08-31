// Package httpx provides small HTTP helpers shared by the server's HTTP
// transport, notably the /whoami convention documented in the llm-shared
// repository's README.
package httpx

import (
	"encoding/json"
	"log/slog"
	"net/http"
)

// WhoamiHandler returns an http.HandlerFunc that reports the running
// server's identity as JSON: {"name","version","hash","build_time"}. Every
// HTTP API in this workspace is expected to expose this at /whoami so a
// process listening on a port can be identified before it is started or
// killed.
func WhoamiHandler(name, version, hash, buildTime string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		payload := map[string]string{
			"name":       name,
			"version":    version,
			"hash":       hash,
			"build_time": buildTime,
		}
		if err := json.NewEncoder(w).Encode(payload); err != nil {
			slog.Error("whoami: failed to encode response", "error", err)
		}
	}
}
