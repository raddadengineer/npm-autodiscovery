package npm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNPMClientAuthAndCRUD(t *testing.T) {
	var tokenCalls int
	var hostsCalls int
	var createCalls int

	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tokens":
			tokenCalls++
			var req AuthRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if req.Identity != "admin@test.com" || req.Secret != "secret123" {
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"error":{"message":"Invalid credentials"}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(TokenResponse{
				Token:   "mock-jwt-token-xyz",
				Expires: time.Now().Add(2 * time.Hour).Format(time.RFC3339),
			})

		case "/api/nginx/proxy-hosts":
			authHeader := r.Header.Get("Authorization")
			if authHeader != "Bearer mock-jwt-token-xyz" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}

			if r.Method == http.MethodGet {
				hostsCalls++
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode([]ProxyHost{
					{
						ID:          1,
						DomainNames: []string{"existing.local"},
						ForwardHost: "172.18.0.2",
						ForwardPort: 80,
					},
				})
			} else if r.Method == http.MethodPost {
				createCalls++
				var req ProxyHostRequest
				_ = json.NewDecoder(r.Body).Decode(&req)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(w).Encode(ProxyHost{
					ID:          2,
					DomainNames: req.DomainNames,
					ForwardHost: req.ForwardHost,
					ForwardPort: req.ForwardPort,
				})
			}

		case "/api/nginx/proxy-hosts/1":
			if r.Method == http.MethodDelete {
				w.WriteHeader(http.StatusNoContent)
			}

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockServer.Close()

	client := NewClient(mockServer.URL, "admin@test.com", "secret123", 5*time.Second)

	ctx := context.Background()

	// 1. Authenticate
	if err := client.Authenticate(ctx); err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}

	// 2. GetProxyHosts
	hosts, err := client.GetProxyHosts(ctx)
	if err != nil {
		t.Fatalf("GetProxyHosts failed: %v", err)
	}
	if len(hosts) != 1 || hosts[0].DomainNames[0] != "existing.local" {
		t.Errorf("Unexpected hosts: %v", hosts)
	}

	// 3. CreateProxyHost with Locations
	created, err := client.CreateProxyHost(ctx, &ProxyHostRequest{
		DomainNames:   []string{"new.local"},
		ForwardHost:   "172.18.0.3",
		ForwardPort:   3000,
		ForwardScheme: "http",
		Locations: []ProxyHostLocation{
			{
				Path:           "/api",
				ForwardScheme:  "http",
				ForwardHost:    "api-worker",
				ForwardPort:    8080,
				AdvancedConfig: "rewrite ^/api/?(.*)$ /$1 break;",
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateProxyHost failed: %v", err)
	}
	if created.ID != 2 || created.DomainNames[0] != "new.local" {
		t.Errorf("Unexpected created host: %+v", created)
	}

	// 4. DeleteProxyHost
	if err := client.DeleteProxyHost(ctx, 1); err != nil {
		t.Fatalf("DeleteProxyHost failed: %v", err)
	}
}

func TestNPMClientStreamsCRUD(t *testing.T) {
	var streamsCalls int
	var createCalls int

	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tokens":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(TokenResponse{
				Token:   "mock-stream-token",
				Expires: time.Now().Add(2 * time.Hour).Format(time.RFC3339),
			})

		case "/api/nginx/streams":
			if r.Method == http.MethodGet {
				streamsCalls++
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode([]Stream{
					{
						ID:             10,
						IncomingPort:   25565,
						ForwardingHost: "192.168.1.50",
						ForwardingPort: 25565,
						TCPForwarding:  true,
						UDPForwarding:  false,
					},
				})
			} else if r.Method == http.MethodPost {
				createCalls++
				var req StreamRequest
				_ = json.NewDecoder(r.Body).Decode(&req)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(w).Encode(Stream{
					ID:             11,
					IncomingPort:   req.IncomingPort,
					ForwardingHost: req.ForwardingHost,
					ForwardingPort: req.ForwardingPort,
					TCPForwarding:  FlexBool(req.TCPForwarding),
					UDPForwarding:  FlexBool(req.UDPForwarding),
				})
			}

		case "/api/nginx/streams/10":
			if r.Method == http.MethodDelete {
				w.WriteHeader(http.StatusNoContent)
			}

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockServer.Close()

	client := NewClient(mockServer.URL, "admin@test.com", "secret123", 5*time.Second)
	ctx := context.Background()

	// 1. GetStreams
	streams, err := client.GetStreams(ctx)
	if err != nil {
		t.Fatalf("GetStreams failed: %v", err)
	}
	if len(streams) != 1 || streams[0].IncomingPort != 25565 {
		t.Errorf("Unexpected streams: %+v", streams)
	}

	// 2. CreateStream
	created, err := client.CreateStream(ctx, &StreamRequest{
		IncomingPort:   5432,
		ForwardingHost: "192.168.1.60",
		ForwardingPort: 5432,
		TCPForwarding:  true,
		UDPForwarding:  false,
	})
	if err != nil {
		t.Fatalf("CreateStream failed: %v", err)
	}
	if created.ID != 11 || created.IncomingPort != 5432 {
		t.Errorf("Unexpected created stream: %+v", created)
	}

	// 3. DeleteStream
	if err := client.DeleteStream(ctx, 10); err != nil {
		t.Fatalf("DeleteStream failed: %v", err)
	}
}

func TestNPMClient2FAChallenge(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tokens" && r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"requires_2fa":true,"challenge_token":"abc"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mockServer.Close()

	client := NewClient(mockServer.URL, "admin@test.com", "secret123", 5*time.Second)
	err := client.Authenticate(context.Background())
	if err == nil {
		t.Fatal("expected error when NPM requires 2FA, got nil")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "2fa") {
		t.Errorf("expected 2FA error message, got: %v", err)
	}
	connected, _, _ := client.Status()
	if connected {
		t.Error("expected client connected state to be false when 2FA is required")
	}
}

func TestNPMClientRateLimitBackoff(t *testing.T) {
	var hits int32
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tokens" && r.Method == http.MethodPost {
			atomic.AddInt32(&hits, 1)
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"Too many login attempts"}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mockServer.Close()

	client := NewClient(mockServer.URL, "admin@test.com", "secret123", 5*time.Second)
	if err := client.Authenticate(context.Background()); err == nil {
		t.Fatal("expected error on 429 response")
	}
	if err := client.Authenticate(context.Background()); err == nil || !strings.Contains(err.Error(), "rate-limited") {
		t.Fatalf("expected immediate rate-limited short-circuit error, got: %v", err)
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Errorf("expected server to be hit exactly once due to backoff, got %d", got)
	}
}

func TestNPMClientTokenRefresh(t *testing.T) {
	var postCalls int32
	var getCalls int32
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/tokens" && r.Method == http.MethodPost:
			atomic.AddInt32(&postCalls, 1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(TokenResponse{
				Token:   "initial-token",
				Expires: time.Now().Add(2 * time.Minute).Format(time.RFC3339),
			})
		case r.URL.Path == "/api/tokens" && r.Method == http.MethodGet:
			atomic.AddInt32(&getCalls, 1)
			if r.Header.Get("Authorization") != "Bearer initial-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(TokenResponse{
				Token:   "refreshed-token",
				Expires: time.Now().Add(2 * time.Hour).Format(time.RFC3339),
			})
		case r.URL.Path == "/api/nginx/proxy-hosts" && r.Method == http.MethodGet:
			if r.Header.Get("Authorization") != "Bearer refreshed-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockServer.Close()

	client := NewClient(mockServer.URL, "admin@test.com", "secret123", 5*time.Second)
	ctx := context.Background()

	if err := client.Authenticate(ctx); err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	if _, err := client.GetProxyHosts(ctx); err != nil {
		t.Fatalf("GetProxyHosts failed: %v", err)
	}

	if atomic.LoadInt32(&postCalls) != 1 {
		t.Errorf("expected 1 POST /api/tokens call, got %d", postCalls)
	}
	if atomic.LoadInt32(&getCalls) != 1 {
		t.Errorf("expected 1 GET /api/tokens refresh call, got %d", getCalls)
	}
}

func TestCreateProxyHostNormalizesCertificateAndTrustForwardedProto(t *testing.T) {
	var received []map[string]interface{}
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/tokens":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(TokenResponse{
				Token:   "tok",
				Expires: time.Now().Add(2 * time.Hour).Format(time.RFC3339),
			})
		case r.URL.Path == "/api/nginx/proxy-hosts" && r.Method == http.MethodPost:
			var raw map[string]interface{}
			_ = json.NewDecoder(r.Body).Decode(&raw)
			received = append(received, raw)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(ProxyHost{
				ID:                  len(received),
				DomainNames:         []string{"app.local"},
				TrustForwardedProto: FlexBool(true),
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockServer.Close()

	client := NewClient(mockServer.URL, "admin@test.com", "secret123", 5*time.Second)
	ctx := context.Background()

	if _, err := client.CreateProxyHost(ctx, &ProxyHostRequest{
		DomainNames:         []string{"app.local"},
		ForwardScheme:       "http",
		ForwardHost:         "127.0.0.1",
		ForwardPort:         8080,
		CertificateID:       "7",
		TrustForwardedProto: true,
	}); err != nil {
		t.Fatalf("CreateProxyHost (string cert) failed: %v", err)
	}

	if _, err := client.CreateProxyHost(ctx, &ProxyHostRequest{
		DomainNames:         []string{"app2.local"},
		ForwardScheme:       "http",
		ForwardHost:         "127.0.0.1",
		ForwardPort:         8081,
		CertificateID:       nil,
		TrustForwardedProto: false,
	}); err != nil {
		t.Fatalf("CreateProxyHost (nil cert) failed: %v", err)
	}

	if len(received) != 2 {
		t.Fatalf("expected 2 payloads, got %d", len(received))
	}
	if got, ok := received[0]["certificate_id"].(float64); !ok || got != 7 {
		t.Errorf("expected certificate_id 7 (number), got %#v", received[0]["certificate_id"])
	}
	if got, ok := received[0]["trust_forwarded_proto"].(bool); !ok || !got {
		t.Errorf("expected trust_forwarded_proto true, got %#v", received[0]["trust_forwarded_proto"])
	}
	if got, ok := received[1]["certificate_id"].(float64); !ok || got != 0 {
		t.Errorf("expected certificate_id 0 (number) for nil, got %#v", received[1]["certificate_id"])
	}
	if got, ok := received[1]["trust_forwarded_proto"].(bool); !ok || got {
		t.Errorf("expected trust_forwarded_proto false, got %#v", received[1]["trust_forwarded_proto"])
	}
}
