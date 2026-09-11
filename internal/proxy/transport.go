package proxy

import (
	"crypto/tls"
	"net"
	"net/http"
	"time"

	"flowproxy/internal/config"
)

// DefaultDialTimeout is the default timeout for establishing a TCP connection to a backend.
const DefaultDialTimeout = 5 * time.Second

// NewTransport creates an http.Transport optimized for reverse proxying.
func NewTransport(cfg *config.Config) *http.Transport {
	return &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   DefaultDialTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   10,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		// Disable TLS verification for this learning project to allow local self-signed testing if needed.
		// In production, this must be configurable or removed.
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: true},
		// Bound the time to wait for the response header
		ResponseHeaderTimeout: cfg.Proxy.RequestTimeout, 
	}
}
