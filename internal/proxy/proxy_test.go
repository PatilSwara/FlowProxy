package proxy

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"flowproxy/internal/config"
	"flowproxy/internal/pool"
	"flowproxy/testutil"
)

// mockSelector is a simple BackendSelector for testing
type mockSelector struct {
	nextURL *url.URL
	err     error
}

func (m *mockSelector) Next() (*url.URL, error) {
	return m.nextURL, m.err
}

func TestProxyHandler_ForwardSuccess(t *testing.T) {
	backend := testutil.NewHealthyBackend()
	defer backend.Close()

	u, _ := url.Parse(backend.URL)
	selector := &mockSelector{nextURL: u}

	cfg := &config.Config{
		Proxy: config.ProxyConfig{
			RequestTimeout: 2 * time.Second,
		},
	}

	handler := NewProxyHandler(cfg, selector, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "http://localhost:8080/api/data", nil)
	// Mock a remote addr with port
	req.RemoteAddr = "192.168.1.100:54321"
	
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	res := rr.Result()
	if res.StatusCode != http.StatusOK {
		t.Errorf("expected status 200, got %d", res.StatusCode)
	}

	body, _ := io.ReadAll(res.Body)
	defer res.Body.Close()

	var responseData map[string]interface{}
	if err := json.Unmarshal(body, &responseData); err != nil {
		t.Fatalf("failed to parse json response: %v", err)
	}

	// Verify headers were forwarded correctly
	headers, ok := responseData["headers"].(map[string]interface{})
	if !ok {
		t.Fatalf("headers missing from response")
	}

	// Check X-Forwarded-Host
	if hostHeaders, ok := headers["X-Forwarded-Host"].([]interface{}); ok {
		if hostHeaders[0] != "localhost:8080" {
			t.Errorf("expected X-Forwarded-Host to be localhost:8080, got %v", hostHeaders[0])
		}
	} else {
		t.Errorf("X-Forwarded-Host header missing")
	}

	// X-Forwarded-For is added by httputil.ReverseProxy. It includes the IP without the port.
	if xffHeaders, ok := headers["X-Forwarded-For"].([]interface{}); ok {
		// It might just contain the original IP or the remote IP.
		// httputil automatically adds the remote IP.
		xff := xffHeaders[0].(string)
		if !strings.Contains(xff, "192.168.1.100") {
			t.Errorf("expected X-Forwarded-For to contain 192.168.1.100, got %v", xff)
		}
	} else {
		t.Errorf("X-Forwarded-For header missing. Got headers: %v", headers)
	}
}

func TestProxyHandler_BackendDown_Returns502(t *testing.T) {
	// Create a backend, parse its URL, then close it so it's guaranteed down.
	backend := testutil.NewHealthyBackend()
	u, _ := url.Parse(backend.URL)
	backend.Close()

	selector := &mockSelector{nextURL: u}

	cfg := &config.Config{
		Proxy: config.ProxyConfig{
			RequestTimeout: 2 * time.Second,
		},
	}

	handler := NewProxyHandler(cfg, selector, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "http://localhost:8080/", nil)
	rr := httptest.NewRecorder()
	
	handler.ServeHTTP(rr, req)

	res := rr.Result()
	if res.StatusCode != http.StatusBadGateway {
		t.Errorf("expected status 502, got %d", res.StatusCode)
	}

	body, _ := io.ReadAll(res.Body)
	defer res.Body.Close()
	
	if !strings.Contains(string(body), "bad gateway") {
		t.Errorf("expected 'bad gateway' in response body, got: %s", string(body))
	}
}

func TestProxyHandler_RequestTimeout_Returns504(t *testing.T) {
	// Backend takes 2 seconds to respond
	backend := testutil.NewSlowBackend(2 * time.Second)
	defer backend.Close()

	u, _ := url.Parse(backend.URL)
	selector := &mockSelector{nextURL: u}

	cfg := &config.Config{
		Proxy: config.ProxyConfig{
			// Proxy timeout is only 100ms
			RequestTimeout: 100 * time.Millisecond,
		},
	}

	handler := NewProxyHandler(cfg, selector, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "http://localhost:8080/", nil)
	rr := httptest.NewRecorder()
	
	handler.ServeHTTP(rr, req)

	res := rr.Result()
	if res.StatusCode != http.StatusGatewayTimeout {
		t.Errorf("expected status 504, got %d", res.StatusCode)
	}

	body, _ := io.ReadAll(res.Body)
	defer res.Body.Close()
	
	if !strings.Contains(string(body), "gateway timeout") {
		t.Errorf("expected 'gateway timeout' in response body, got: %s", string(body))
	}
}

func TestProxyHandler_NoHealthyBackend_Returns503(t *testing.T) {
	selector := &mockSelector{err: pool.ErrNoHealthyBackend}

	cfg := &config.Config{
		Proxy: config.ProxyConfig{
			RequestTimeout: 2 * time.Second,
		},
	}

	handler := NewProxyHandler(cfg, selector, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "http://localhost:8080/", nil)
	rr := httptest.NewRecorder()
	
	handler.ServeHTTP(rr, req)

	res := rr.Result()
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("expected status 503, got %d", res.StatusCode)
	}

	body, _ := io.ReadAll(res.Body)
	defer res.Body.Close()
	
	if !strings.Contains(string(body), "service unavailable") {
		t.Errorf("expected 'service unavailable' in response body, got: %s", string(body))
	}
}
