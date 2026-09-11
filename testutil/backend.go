package testutil

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"time"
)

// NewHealthyBackend creates a test server that always returns 200 OK.
func NewHealthyBackend() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		
		response := map[string]interface{}{
			"status": "ok",
			"method": r.Method,
			"path":   r.URL.Path,
			"headers": r.Header,
		}
		_ = json.NewEncoder(w).Encode(response)
	}))
}

// NewUnhealthyBackend creates a test server that always returns 500 Internal Server Error.
func NewUnhealthyBackend() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "internal error"})
	}))
}

// NewSlowBackend creates a test server that sleeps for the given delay before responding.
func NewSlowBackend(delay time.Duration) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "slow ok"})
	}))
}
