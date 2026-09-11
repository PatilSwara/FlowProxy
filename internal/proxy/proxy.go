package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"

	"flowproxy/internal/config"
	"flowproxy/internal/metrics"
	"flowproxy/internal/pool"
	"flowproxy/internal/ratelimit"
)

// BackendSelector defines the interface for selecting a backend URL.
type BackendSelector interface {
	Next() (*url.URL, error)
}

// ProxyHandler is the main HTTP handler for the reverse proxy.
type ProxyHandler struct {
	selector       BackendSelector
	reverseProxy   *httputil.ReverseProxy
	requestTimeout time.Duration
	limiter        *ratelimit.Manager
	metrics        *metrics.Collector
}

// NewProxyHandler creates a new ProxyHandler.
func NewProxyHandler(cfg *config.Config, selector BackendSelector, limiter *ratelimit.Manager, metrics *metrics.Collector) *ProxyHandler {
	p := &ProxyHandler{
		selector:       selector,
		requestTimeout: cfg.Proxy.RequestTimeout,
		limiter:        limiter,
		metrics:        metrics,
	}

	transport := NewTransport(cfg)

	p.reverseProxy = &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			// Extract target URL from context. It was placed there by ServeHTTP.
			targetURL, ok := pr.In.Context().Value(targetURLKey).(*url.URL)
			if !ok || targetURL == nil {
				// This shouldn't happen if ServeHTTP is correct, but just in case.
				slog.Error("target URL missing from context during rewrite")
				return
			}
			pr.SetURL(targetURL)

			// pr.SetXForwarded() sets X-Forwarded-For, X-Forwarded-Host, and X-Forwarded-Proto.
			pr.SetXForwarded()
			// Override Proto since we don't do TLS termination here but want to be explicit
			pr.Out.Header.Set("X-Forwarded-Proto", "http")
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			slog.Error("backend request failed", "error", err, "path", r.URL.Path)

			w.Header().Set("Content-Type", "application/json")
			
			// If it's a context deadline exceeded, it's a 504 Gateway Timeout
			if errors.Is(err, context.DeadlineExceeded) {
				w.WriteHeader(http.StatusGatewayTimeout)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "gateway timeout"})
				return
			}

			// Otherwise, 502 Bad Gateway
			w.WriteHeader(http.StatusBadGateway)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "bad gateway"})
		},
		// FlushInterval: -1 enables immediate flushing for streaming responses (e.g. SSE)
		FlushInterval: -1,
	}

	return p
}

type contextKey string

const targetURLKey contextKey = "targetURL"

// ServeHTTP implements the http.Handler interface.
func (p *ProxyHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if p.metrics != nil {
		p.metrics.RecordRequestStart()
	}
	start := time.Now()
	
	rw := &responseWriter{ResponseWriter: w, statusCode: http.StatusOK}
	
	defer func() {
		if p.metrics != nil {
			duration := time.Since(start)
			success := rw.statusCode >= 200 && rw.statusCode < 500 && rw.statusCode != http.StatusTooManyRequests
			p.metrics.RecordRequestEnd(duration, success)
		}
	}()

	if p.limiter != nil {
		clientIP, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			// Fallback if RemoteAddr lacks a port, though standard library http server always provides it.
			clientIP = r.RemoteAddr
		}
		
		if !p.limiter.Allow(clientIP) {
			if p.metrics != nil {
				p.metrics.RecordRateLimited()
			}
			rw.Header().Set("Retry-After", "1")
			rw.Header().Set("Content-Type", "application/json")
			rw.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(rw).Encode(map[string]string{"error": "too many requests"})
			return
		}
	}

	// Select a backend
	targetURL, err := p.selector.Next()
	if err != nil {
		if errors.Is(err, pool.ErrNoHealthyBackend) {
			slog.Warn("no healthy backend available", "path", r.URL.Path)
			rw.Header().Set("Content-Type", "application/json")
			rw.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(rw).Encode(map[string]string{"error": "service unavailable"})
			return
		}
		
		slog.Error("failed to select backend", "error", err)
		rw.WriteHeader(http.StatusInternalServerError)
		return
	}

	// Apply request timeout to the context
	ctx, cancel := context.WithTimeout(r.Context(), p.requestTimeout)
	defer cancel()

	// Store the target URL in the context so the Rewrite function can access it
	ctx = context.WithValue(ctx, targetURLKey, targetURL)
	r = r.WithContext(ctx)

	// Forward the request
	p.reverseProxy.ServeHTTP(rw, r)
}

type responseWriter struct {
	http.ResponseWriter
	statusCode  int
	wroteHeader bool
}

func (rw *responseWriter) WriteHeader(statusCode int) {
	if !rw.wroteHeader {
		rw.statusCode = statusCode
		rw.wroteHeader = true
	}
	rw.ResponseWriter.WriteHeader(statusCode)
}

func (rw *responseWriter) Flush() {
	if f, ok := rw.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
