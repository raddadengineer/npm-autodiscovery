package npm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const maxNPMResponseBytes = 10 << 20 // 10 MiB safety cap for NPM API responses

// Client is a production-grade HTTP client for the Nginx Proxy Manager official API.
type Client struct {
	baseURL    string
	identity   string
	secret     string
	httpClient *http.Client

	mu               sync.RWMutex
	token            string
	expiresAt        time.Time
	rateLimitedUntil time.Time
	connected        bool
	lastError        string
}

// NewClient creates a new Nginx Proxy Manager API client.
func NewClient(baseURL, identity, secret string, timeout time.Duration) *Client {
	return &Client{
		baseURL:  strings.TrimRight(baseURL, "/"),
		identity: identity,
		secret:   secret,
		httpClient: &http.Client{
			Timeout: timeout,
		},
	}
}

// Authenticate forces token retrieval using credentials.
func (c *Client) Authenticate(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.authenticateLocked(ctx)
}

// authenticateLocked performs auth request while mutex is held.
func (c *Client) authenticateLocked(ctx context.Context) error {
	if !c.rateLimitedUntil.IsZero() && time.Now().Before(c.rateLimitedUntil) {
		remaining := time.Until(c.rateLimitedUntil).Round(time.Second)
		if remaining < time.Second {
			remaining = time.Second
		}
		return fmt.Errorf("npm auth is rate-limited; retry after %s", remaining)
	}

	payload := AuthRequest{
		Identity: c.identity,
		Secret:   c.secret,
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal auth payload: %w", err)
	}

	endpoint := fmt.Sprintf("%s/api/tokens", c.baseURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewBuffer(data))
	if err != nil {
		return fmt.Errorf("failed to create auth request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		c.connected = false
		c.lastError = err.Error()
		return fmt.Errorf("npm auth request failed: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxNPMResponseBytes))
	if resp.StatusCode == http.StatusTooManyRequests {
		wait := parseRetryAfter(resp.Header.Get("Retry-After"))
		c.rateLimitedUntil = time.Now().Add(wait)
		c.connected = false
		c.lastError = fmt.Sprintf("HTTP 429: rate limited, retry after %s", wait.Round(time.Second))
		return fmt.Errorf("npm auth rate-limited (429), retry after %s: %s", wait.Round(time.Second), string(body))
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		c.connected = false
		c.lastError = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(body))
		return fmt.Errorf("npm auth returned %d: %s", resp.StatusCode, string(body))
	}

	var authResp TokenResponse
	if err := json.Unmarshal(body, &authResp); err != nil {
		c.connected = false
		c.lastError = "invalid auth response format"
		return fmt.Errorf("failed to decode auth response: %w", err)
	}

	if authResp.Requires2FA {
		c.connected = false
		c.token = ""
		c.lastError = "NPM account requires 2FA (TOTP)"
		return fmt.Errorf("npm account requires 2FA (TOTP); configure a dedicated non-2FA admin service account for automated discovery")
	}
	if strings.TrimSpace(authResp.Token) == "" {
		c.connected = false
		c.token = ""
		c.lastError = "npm auth response missing token"
		return fmt.Errorf("npm auth response missing token")
	}

	c.token = authResp.Token
	c.rateLimitedUntil = time.Time{}

	// Parse expiration timestamp or default to 24h if missing/unparseable
	if parsedExpires, err := time.Parse(time.RFC3339, authResp.Expires); err == nil {
		c.expiresAt = parsedExpires
	} else {
		c.expiresAt = time.Now().Add(24 * time.Hour)
	}

	c.connected = true
	c.lastError = ""
	return nil
}

// refreshTokenLocked refreshes an existing unexpired JWT token via GET /api/tokens
// to avoid hitting NPM v2.16+ login rate limits on POST /api/tokens.
func (c *Client) refreshTokenLocked(ctx context.Context) error {
	endpoint := fmt.Sprintf("%s/api/tokens", c.baseURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("failed to create token refresh request: %w", err)
	}
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", c.token))
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("npm token refresh request failed: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxNPMResponseBytes))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("npm token refresh returned %d: %s", resp.StatusCode, string(body))
	}

	var authResp TokenResponse
	if err := json.Unmarshal(body, &authResp); err != nil {
		return fmt.Errorf("failed to decode token refresh response: %w", err)
	}
	if strings.TrimSpace(authResp.Token) == "" {
		return fmt.Errorf("npm token refresh response missing token")
	}

	c.token = authResp.Token
	c.rateLimitedUntil = time.Time{}
	if parsedExpires, err := time.Parse(time.RFC3339, authResp.Expires); err == nil {
		c.expiresAt = parsedExpires
	} else {
		c.expiresAt = time.Now().Add(24 * time.Hour)
	}
	c.connected = true
	c.lastError = ""
	return nil
}

// parseRetryAfter parses an HTTP Retry-After header (seconds or HTTP-date).
// Falls back to 60s and caps the backoff at 5m.
func parseRetryAfter(val string) time.Duration {
	const (
		defaultWait = 60 * time.Second
		maxWait     = 5 * time.Minute
	)
	val = strings.TrimSpace(val)
	if val == "" {
		return defaultWait
	}
	if secs, err := strconv.Atoi(val); err == nil && secs > 0 {
		wait := time.Duration(secs) * time.Second
		if wait > maxWait {
			return maxWait
		}
		return wait
	}
	if t, err := http.ParseTime(val); err == nil {
		wait := time.Until(t)
		if wait <= 0 {
			return defaultWait
		}
		if wait > maxWait {
			return maxWait
		}
		return wait
	}
	return defaultWait
}

// ensureToken ensures a valid JWT token exists and renews it if nearing expiration.
func (c *Client) ensureToken(ctx context.Context) (string, error) {
	c.mu.RLock()
	// Refresh if token is empty or within 5 minutes of expiring
	needsRefresh := c.token == "" || time.Until(c.expiresAt) < 5*time.Minute
	currentTok := c.token
	c.mu.RUnlock()

	if !needsRefresh {
		return currentTok, nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	// Double check under write lock
	if c.token != "" && time.Until(c.expiresAt) >= 5*time.Minute {
		return c.token, nil
	}

	// If token exists and has not yet expired, attempt GET /api/tokens first to avoid POST rate limits
	if c.token != "" && time.Now().Before(c.expiresAt) {
		if err := c.refreshTokenLocked(ctx); err == nil {
			return c.token, nil
		}
	}

	if err := c.authenticateLocked(ctx); err != nil {
		return "", err
	}

	return c.token, nil
}

// doRequest performs an authenticated HTTP request, retrying once on 401 Unauthorized.
func (c *Client) doRequest(ctx context.Context, method, path string, bodyData []byte) (*http.Response, error) {
	token, err := c.ensureToken(ctx)
	if err != nil {
		return nil, fmt.Errorf("authentication error: %w", err)
	}

	url := fmt.Sprintf("%s%s", c.baseURL, path)

	makeReq := func(tok string) (*http.Request, error) {
		var body io.Reader
		if bodyData != nil {
			body = bytes.NewReader(bodyData)
		}
		req, err := http.NewRequestWithContext(ctx, method, url, body)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", tok))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		return req, nil
	}

	req, err := makeReq(token)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		c.mu.Lock()
		c.connected = false
		c.lastError = err.Error()
		c.mu.Unlock()
		return nil, fmt.Errorf("npm request %s %s failed: %w", method, path, err)
	}

	// If 401 Unauthorized, token may have been revoked or invalidated; re-authenticate and retry once
	if resp.StatusCode == http.StatusUnauthorized {
		resp.Body.Close()
		c.mu.Lock()
		authErr := c.authenticateLocked(ctx)
		newTok := c.token
		c.mu.Unlock()

		if authErr != nil {
			return nil, fmt.Errorf("re-authentication failed after 401: %w", authErr)
		}

		req, err = makeReq(newTok)
		if err != nil {
			return nil, err
		}

		resp, err = c.httpClient.Do(req)
		if err != nil {
			c.mu.Lock()
			c.connected = false
			c.lastError = err.Error()
			c.mu.Unlock()
			return nil, fmt.Errorf("npm retry request %s %s failed: %w", method, path, err)
		}
	}

	c.mu.Lock()
	c.connected = true
	c.lastError = ""
	c.mu.Unlock()

	return resp, nil
}

// GetProxyHosts retrieves all configured proxy hosts from NPM.
func (c *Client) GetProxyHosts(ctx context.Context) ([]ProxyHost, error) {
	resp, err := c.doRequest(ctx, http.MethodGet, "/api/nginx/proxy-hosts", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxNPMResponseBytes))
		return nil, fmt.Errorf("failed to fetch proxy hosts (%d): %s", resp.StatusCode, string(body))
	}

	var hosts []ProxyHost
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxNPMResponseBytes)).Decode(&hosts); err != nil {
		return nil, fmt.Errorf("failed to decode proxy hosts: %w", err)
	}

	return hosts, nil
}

// CreateProxyHost creates a new proxy host record in NPM.
func (c *Client) CreateProxyHost(ctx context.Context, hostReq *ProxyHostRequest) (*ProxyHost, error) {
	reqCopy := *hostReq
	reqCopy.CertificateID = NormalizeCertificateID(reqCopy.CertificateID)
	data, err := json.Marshal(reqCopy)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal create host payload: %w", err)
	}

	resp, err := c.doRequest(ctx, http.MethodPost, "/api/nginx/proxy-hosts", data)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxNPMResponseBytes))
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("create proxy host failed (%d): %s", resp.StatusCode, string(body))
	}

	var created ProxyHost
	if err := json.Unmarshal(body, &created); err != nil {
		return nil, fmt.Errorf("failed to decode created proxy host: %w", err)
	}

	return &created, nil
}

// UpdateProxyHost updates an existing proxy host record in NPM.
func (c *Client) UpdateProxyHost(ctx context.Context, id int, hostReq *ProxyHostRequest) (*ProxyHost, error) {
	reqCopy := *hostReq
	reqCopy.CertificateID = NormalizeCertificateID(reqCopy.CertificateID)
	data, err := json.Marshal(reqCopy)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal update host payload: %w", err)
	}

	path := fmt.Sprintf("/api/nginx/proxy-hosts/%d", id)
	resp, err := c.doRequest(ctx, http.MethodPut, path, data)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxNPMResponseBytes))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("update proxy host %d failed (%d): %s", id, resp.StatusCode, string(body))
	}

	var updated ProxyHost
	if err := json.Unmarshal(body, &updated); err != nil {
		return nil, fmt.Errorf("failed to decode updated proxy host: %w", err)
	}

	return &updated, nil
}

// DeleteProxyHost removes a proxy host record from NPM.
func (c *Client) DeleteProxyHost(ctx context.Context, id int) error {
	path := fmt.Sprintf("/api/nginx/proxy-hosts/%d", id)
	resp, err := c.doRequest(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxNPMResponseBytes))
		return fmt.Errorf("delete proxy host %d failed (%d): %s", id, resp.StatusCode, string(body))
	}

	return nil
}

// GetStreams retrieves all configured streams from NPM.
func (c *Client) GetStreams(ctx context.Context) ([]Stream, error) {
	resp, err := c.doRequest(ctx, http.MethodGet, "/api/nginx/streams", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxNPMResponseBytes))
		return nil, fmt.Errorf("failed to fetch streams (%d): %s", resp.StatusCode, string(body))
	}

	var streams []Stream
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxNPMResponseBytes)).Decode(&streams); err != nil {
		return nil, fmt.Errorf("failed to decode streams: %w", err)
	}

	return streams, nil
}

// CreateStream creates a new stream record in NPM.
func (c *Client) CreateStream(ctx context.Context, streamReq *StreamRequest) (*Stream, error) {
	reqCopy := *streamReq
	if reqCopy.CertificateID != nil {
		reqCopy.CertificateID = NormalizeCertificateID(reqCopy.CertificateID)
	}
	data, err := json.Marshal(reqCopy)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal create stream payload: %w", err)
	}

	resp, err := c.doRequest(ctx, http.MethodPost, "/api/nginx/streams", data)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxNPMResponseBytes))
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("create stream failed (%d): %s", resp.StatusCode, string(body))
	}

	var created Stream
	if err := json.Unmarshal(body, &created); err != nil {
		return nil, fmt.Errorf("failed to decode created stream: %w", err)
	}

	return &created, nil
}

// UpdateStream updates an existing stream record in NPM.
func (c *Client) UpdateStream(ctx context.Context, id int, streamReq *StreamRequest) (*Stream, error) {
	reqCopy := *streamReq
	if reqCopy.CertificateID != nil {
		reqCopy.CertificateID = NormalizeCertificateID(reqCopy.CertificateID)
	}
	data, err := json.Marshal(reqCopy)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal update stream payload: %w", err)
	}

	path := fmt.Sprintf("/api/nginx/streams/%d", id)
	resp, err := c.doRequest(ctx, http.MethodPut, path, data)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxNPMResponseBytes))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("update stream %d failed (%d): %s", id, resp.StatusCode, string(body))
	}

	var updated Stream
	if err := json.Unmarshal(body, &updated); err != nil {
		return nil, fmt.Errorf("failed to decode updated stream: %w", err)
	}

	return &updated, nil
}

// DeleteStream removes a stream record from NPM.
func (c *Client) DeleteStream(ctx context.Context, id int) error {
	path := fmt.Sprintf("/api/nginx/streams/%d", id)
	resp, err := c.doRequest(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxNPMResponseBytes))
		return fmt.Errorf("delete stream %d failed (%d): %s", id, resp.StatusCode, string(body))
	}

	return nil
}

// GetCertificates retrieves all configured SSL certificates from NPM.
func (c *Client) GetCertificates(ctx context.Context) ([]Certificate, error) {
	resp, err := c.doRequest(ctx, http.MethodGet, "/api/nginx/certificates", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxNPMResponseBytes))
		return nil, fmt.Errorf("failed to fetch certificates (%d): %s", resp.StatusCode, string(body))
	}

	var certs []Certificate
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxNPMResponseBytes)).Decode(&certs); err != nil {
		return nil, fmt.Errorf("failed to decode certificates: %w", err)
	}

	return certs, nil
}

// Status returns current connection status and health info.
func (c *Client) Status() (connected bool, lastError string, baseURL string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.connected, c.lastError, c.baseURL
}
