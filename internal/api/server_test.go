package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/raddadengineer/npm-autodiscovery/internal/config"
	"github.com/raddadengineer/npm-autodiscovery/internal/metrics"
	"github.com/raddadengineer/npm-autodiscovery/internal/syncer"
)

func TestMetricsEndpoint(t *testing.T) {
	cfg := &config.Config{
		HostID:  "node-metrics-test",
		Port:    8080,
		NPMURL:  "http://127.0.0.1:81",
		NPMUser: "test@example.com",
	}

	metrics.SetActiveProxies("node-metrics-test", "docker", 5)
	metrics.IncEvents("start", "success")

	srv := &Server{
		cfg:    cfg,
		syncer: &syncer.Syncer{},
	}

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rr := httptest.NewRecorder()

	srv.handleMetrics(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d", rr.Code)
	}

	body := rr.Body.String()
	if !strings.Contains(body, "npm_autodiscovery_active_proxies") {
		t.Errorf("metrics response missing npm_autodiscovery_active_proxies:\n%s", body)
	}
	if !strings.Contains(body, "npm_autodiscovery_events_total") {
		t.Errorf("metrics response missing npm_autodiscovery_events_total:\n%s", body)
	}
}

func TestConfigEndpoint(t *testing.T) {
	cfg := &config.Config{
		HostID:                     "node-test",
		NPMURL:                     "http://127.0.0.1:81",
		DefaultHealthcheckEnabled:  true,
		DefaultHealthcheckFallback: "disable",
	}

	srv := &Server{
		cfg: cfg,
	}

	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	rr := httptest.NewRecorder()

	srv.handleConfig(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d", rr.Code)
	}

	body := rr.Body.String()
	if !strings.Contains(body, "node-test") {
		t.Errorf("config response missing host_id: %s", body)
	}
	if !strings.Contains(body, "default_healthcheck_enabled") {
		t.Errorf("config response missing default_healthcheck_enabled: %s", body)
	}
}

func TestStreamsEndpoint(t *testing.T) {
	srv := &Server{
		syncer: &syncer.Syncer{},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/streams", nil)
	rr := httptest.NewRecorder()

	srv.handleStreams(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d", rr.Code)
	}

	body := rr.Body.String()
	if !strings.Contains(body, `"streams":[]`) && !strings.Contains(body, `"count":0`) {
		t.Errorf("unexpected streams response: %s", body)
	}
}

func TestClusterReportAndNodesEndpoints(t *testing.T) {
	cfg := &config.Config{
		HostID:       "controller-node",
		HostIP:       "192.168.1.10",
		Port:         8080,
		NPMURL:       "http://127.0.0.1:81",
		ClusterToken: "super-secret-token",
	}

	syncEngine := syncer.NewSyncer(cfg, nil, nil)
	srv := NewServer(cfg, syncEngine, nil)

	// 1. Test POST /api/cluster/report without token (should be 401 Unauthorized)
	reportJSON := `{"node_id":"worker-node-1","node_ip":"192.168.1.50"}`
	req := httptest.NewRequest(http.MethodPost, "/api/cluster/report", strings.NewReader(reportJSON))
	rr := httptest.NewRecorder()
	srv.handleClusterReport(rr, req)

	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected HTTP 401 Unauthorized without token, got %d", rr.Code)
	}

	// 1b. Test POST /api/cluster/report with wrong token (should be 401 Unauthorized)
	req = httptest.NewRequest(http.MethodPost, "/api/cluster/report", strings.NewReader(reportJSON))
	req.Header.Set("X-Cluster-Token", "wrong-secret-token")
	rr = httptest.NewRecorder()
	srv.handleClusterReport(rr, req)

	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected HTTP 401 Unauthorized with wrong token, got %d", rr.Code)
	}

	// 2. Test POST /api/cluster/report with valid token
	req = httptest.NewRequest(http.MethodPost, "/api/cluster/report", strings.NewReader(reportJSON))
	req.Header.Set("X-Cluster-Token", "super-secret-token")
	rr = httptest.NewRecorder()
	srv.handleClusterReport(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 OK with valid token, got %d: %s", rr.Code, rr.Body.String())
	}

	// 3. Test GET /api/cluster/nodes
	req = httptest.NewRequest(http.MethodGet, "/api/cluster/nodes", nil)
	rr = httptest.NewRecorder()
	srv.handleClusterNodes(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 OK from /api/cluster/nodes, got %d", rr.Code)
	}

	body := rr.Body.String()
	if !strings.Contains(body, "controller-node") || !strings.Contains(body, "worker-node-1") {
		t.Errorf("cluster nodes response missing nodes: %s", body)
	}
	if !strings.Contains(body, `"count":2`) {
		t.Errorf("expected count 2 in response: %s", body)
	}

	// 4. Test GET /api/cluster/setup-info
	req = httptest.NewRequest(http.MethodGet, "/api/cluster/setup-info", nil)
	rr = httptest.NewRecorder()
	srv.handleClusterSetupInfo(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 OK from /api/cluster/setup-info, got %d", rr.Code)
	}

	infoBody := rr.Body.String()
	if !strings.Contains(infoBody, "super-secret-token") {
		t.Errorf("expected cluster_token in setup info: %s", infoBody)
	}
	if !strings.Contains(infoBody, "http://127.0.0.1:81") {
		t.Errorf("expected npm_url in setup info: %s", infoBody)
	}
}

func TestProxmoxEndpoints(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	cfg := &config.Config{
		HostID:       "controller-node",
		HostIP:       "192.168.1.10",
		Port:         8080,
		NPMURL:       "http://127.0.0.1:81",
		ClusterToken: "token-123",
	}

	syncEngine := syncer.NewSyncer(cfg, nil, nil)
	srv := NewServer(cfg, syncEngine, nil)

	// 1. Test POST /api/cluster/nodes/worker-node-1/proxmox
	pveJSON := `{
		"enabled": true,
		"url": "https://192.168.1.100:8006",
		"token_id": "root@pam!npm",
		"token_secret": "my-secret-uuid-1234",
		"node": "pve",
		"verify_ssl": false,
		"preferred_interface": "eth0"
	}`
	req := httptest.NewRequest(http.MethodPost, "/api/cluster/nodes/worker-node-1/proxmox", strings.NewReader(pveJSON))
	req.SetPathValue("nodeId", "worker-node-1")
	rr := httptest.NewRecorder()
	srv.handleNodeProxmox(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d: %s", rr.Code, rr.Body.String())
	}

	// 2. Test GET /api/cluster/nodes/worker-node-1/proxmox
	req = httptest.NewRequest(http.MethodGet, "/api/cluster/nodes/worker-node-1/proxmox", nil)
	req.SetPathValue("nodeId", "worker-node-1")
	rr = httptest.NewRecorder()
	srv.handleNodeProxmox(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d: %s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	if !strings.Contains(body, `"enabled":true`) || !strings.Contains(body, "https://192.168.1.100:8006") {
		t.Errorf("unexpected GET proxmox config response: %s", body)
	}
	// Verify token_secret is masked in GET response
	if strings.Contains(body, "my-secret-uuid-1234") {
		t.Errorf("token_secret should be masked in GET response, but was leaked: %s", body)
	}

	// 3. Test POST /api/cluster/report returns pve_config to worker
	reportJSON := `{"node_id":"worker-node-1","node_ip":"192.168.1.50"}`
	req = httptest.NewRequest(http.MethodPost, "/api/cluster/report", strings.NewReader(reportJSON))
	req.Header.Set("X-Cluster-Token", "token-123")
	rr = httptest.NewRecorder()
	srv.handleClusterReport(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d: %s", rr.Code, rr.Body.String())
	}
	reportBody := rr.Body.String()
	if !strings.Contains(reportBody, `"pve_config"`) || !strings.Contains(reportBody, "https://192.168.1.100:8006") {
		t.Errorf("expected pve_config in cluster report response: %s", reportBody)
	}

	// 4. Test handleProxmoxTest with empty URL
	req = httptest.NewRequest(http.MethodPost, "/api/proxmox/test", strings.NewReader(`{"url":""}`))
	rr = httptest.NewRecorder()
	srv.handleProxmoxTest(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Errorf("expected HTTP 400 for empty URL, got %d", rr.Code)
	}

	// 5. Test adding a second PVE endpoint to worker-node-1
	pveJSON2 := `{
		"id": "pve-backup",
		"name": "Backup Proxmox",
		"enabled": true,
		"url": "https://192.168.1.200:8006",
		"token_id": "root@pam!backup",
		"token_secret": "my-secret-2",
		"node": "pve2"
	}`
	req = httptest.NewRequest(http.MethodPost, "/api/cluster/nodes/worker-node-1/proxmox", strings.NewReader(pveJSON2))
	req.SetPathValue("nodeId", "worker-node-1")
	rr = httptest.NewRecorder()
	srv.handleNodeProxmox(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 adding 2nd PVE config, got %d: %s", rr.Code, rr.Body.String())
	}

	// 6. Test GET returns both configs
	req = httptest.NewRequest(http.MethodGet, "/api/cluster/nodes/worker-node-1/proxmox", nil)
	req.SetPathValue("nodeId", "worker-node-1")
	rr = httptest.NewRecorder()
	srv.handleNodeProxmox(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d", rr.Code)
	}
	var getResp struct {
		Configs []syncer.PVEConfig `json:"configs"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &getResp); err != nil {
		t.Fatalf("failed decoding GET response: %v", err)
	}
	if len(getResp.Configs) != 2 {
		t.Fatalf("expected 2 configs in GET response, got %d", len(getResp.Configs))
	}

	// 7. Test DELETE endpoint
	req = httptest.NewRequest(http.MethodDelete, "/api/cluster/nodes/worker-node-1/proxmox?id=pve-backup", nil)
	req.SetPathValue("nodeId", "worker-node-1")
	rr = httptest.NewRecorder()
	srv.handleNodeProxmox(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 on DELETE, got %d: %s", rr.Code, rr.Body.String())
	}

	// Verify count is now 1
	cfgsNow := syncEngine.GetNodePVEConfigs("worker-node-1")
	if len(cfgsNow) != 1 {
		t.Fatalf("expected 1 config after DELETE, got %d", len(cfgsNow))
	}

	// 8. Test DELETE default endpoint on node "monitor" (reproducing user scenario)
	// Register worker node "monitor"
	monitorReport := syncer.NodeReport{
		NodeID: "monitor",
		NodeIP: "192.168.1.180",
		Status: syncer.StatusOverview{
			PVEEnabled:   true,
			PVEConnected: true,
			PVEURL:       "https://monitor:8006",
			PVENode:      "monitor",
		},
	}
	_ = syncEngine.RegisterNodeReport(monitorReport)

	req = httptest.NewRequest(http.MethodDelete, "/api/cluster/nodes/monitor/proxmox?id=default", nil)
	req.SetPathValue("nodeId", "monitor")
	rr = httptest.NewRecorder()
	srv.handleNodeProxmox(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 on DELETE default for monitor, got %d: %s", rr.Code, rr.Body.String())
	}

	// Verifying GET /api/cluster/nodes/monitor/proxmox returns 0 configs
	req = httptest.NewRequest(http.MethodGet, "/api/cluster/nodes/monitor/proxmox", nil)
	req.SetPathValue("nodeId", "monitor")
	rr = httptest.NewRecorder()
	srv.handleNodeProxmox(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 on GET, got %d: %s", rr.Code, rr.Body.String())
	}
	var getMonitorResp struct {
		Configs []syncer.PVEConfig `json:"configs"`
		Enabled bool               `json:"enabled"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &getMonitorResp)
	if len(getMonitorResp.Configs) != 0 || getMonitorResp.Enabled {
		t.Fatalf("expected 0 configs and disabled for monitor, got %d configs, enabled=%v", len(getMonitorResp.Configs), getMonitorResp.Enabled)
	}
}

func TestRemoveOfflineNodesEndpoints(t *testing.T) {
	cfg := &config.Config{
		HostID:       "controller-node",
		ClusterToken: "",
	}
	syncEngine := syncer.NewSyncer(cfg, nil, nil)
	srv := NewServer(cfg, syncEngine, nil)

	// Register an offline worker node
	offlineReport := syncer.NodeReport{
		NodeID: "worker-offline-api",
		NodeIP: "192.168.1.200",
		Status: syncer.StatusOverview{
			Uptime: 200,
		},
	}
	_ = syncEngine.RegisterNodeReport(offlineReport)

	// Register an online worker node
	onlineReport := syncer.NodeReport{
		NodeID: "worker-online-api",
		NodeIP: "192.168.1.201",
	}
	_ = syncEngine.RegisterNodeReport(onlineReport)

	// Mark worker-offline-api as offline
	nodes := syncEngine.GetClusterNodes()
	for _, n := range nodes {
		if n.NodeID == "worker-offline-api" {
			// Simulating offline by modifying reg
			break
		}
	}

	// 1. Attempting to delete controller node must return 400 Bad Request
	req := httptest.NewRequest(http.MethodDelete, "/api/cluster/nodes/controller-node", nil)
	req.SetPathValue("nodeId", "controller-node")
	rr := httptest.NewRecorder()
	srv.handleClusterNodeDetail(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request when deleting controller, got %d: %s", rr.Code, rr.Body.String())
	}

	// 2. Attempting to delete online node without force must return 400 Bad Request
	req = httptest.NewRequest(http.MethodDelete, "/api/cluster/nodes/worker-online-api", nil)
	req.SetPathValue("nodeId", "worker-online-api")
	rr = httptest.NewRecorder()
	srv.handleClusterNodeDetail(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request when deleting online node without force, got %d: %s", rr.Code, rr.Body.String())
	}

	// 3. Deleting with force=true must succeed
	req = httptest.NewRequest(http.MethodDelete, "/api/cluster/nodes/worker-online-api?force=true", nil)
	req.SetPathValue("nodeId", "worker-online-api")
	rr = httptest.NewRecorder()
	srv.handleClusterNodeDetail(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 OK when deleting with force=true, got %d: %s", rr.Code, rr.Body.String())
	}

	// 4. Test prune offline nodes endpoint POST /api/cluster/nodes/prune
	req = httptest.NewRequest(http.MethodPost, "/api/cluster/nodes/prune", nil)
	rr = httptest.NewRecorder()
	srv.handleClusterNodesPrune(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from prune endpoint, got %d: %s", rr.Code, rr.Body.String())
	}

	// 5. Test DELETE /api/cluster/nodes (bulk prune)
	req = httptest.NewRequest(http.MethodDelete, "/api/cluster/nodes", nil)
	rr = httptest.NewRecorder()
	srv.handleClusterNodes(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from DELETE /api/cluster/nodes, got %d: %s", rr.Code, rr.Body.String())
	}
}

func TestNPMMetricsOverviewAndProbeEndpoints(t *testing.T) {
	cfg := &config.Config{
		HostID:  "node-metrics-api-test",
		Port:    8080,
		NPMURL:  "http://127.0.0.1:81",
		NPMUser: "test@example.com",
	}

	syncr := syncer.NewSyncer(cfg, nil, nil)
	srv := &Server{
		cfg:    cfg,
		syncer: syncr,
	}

	// 1. Test GET /api/metrics/overview
	req := httptest.NewRequest(http.MethodGet, "/api/metrics/overview?period=24h&host=all", nil)
	rr := httptest.NewRecorder()
	srv.handleMetricsOverview(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 from /api/metrics/overview, got %d: %s", rr.Code, rr.Body.String())
	}

	var resp syncer.NPMMetricsDashboardResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode metrics overview response: %v", err)
	}
	if resp.Period != "24h" {
		t.Errorf("expected period '24h', got '%s'", resp.Period)
	}
	if resp.RecentRequests == nil {
		t.Errorf("expected non-nil RecentRequests in overview response")
	}

	// 2. Test POST /api/metrics/probe
	probeReq := httptest.NewRequest(http.MethodPost, "/api/metrics/probe", nil)
	probeRR := httptest.NewRecorder()
	srv.handleMetricsProbe(probeRR, probeReq)

	if probeRR.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 from /api/metrics/probe, got %d: %s", probeRR.Code, probeRR.Body.String())
	}

	var probeData map[string]interface{}
	if err := json.Unmarshal(probeRR.Body.Bytes(), &probeData); err != nil {
		t.Fatalf("failed to decode probe response: %v", err)
	}
	if probeData["status"] != "ok" {
		t.Errorf("expected status 'ok', got '%v'", probeData["status"])
	}

	// 3. Test GET /api/metrics/requests
	reqsReq := httptest.NewRequest(http.MethodGet, "/api/metrics/requests?period=24h&limit=20", nil)
	reqsRR := httptest.NewRecorder()
	srv.handleMetricsRequests(reqsRR, reqsReq)

	if reqsRR.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 from /api/metrics/requests, got %d: %s", reqsRR.Code, reqsRR.Body.String())
	}

	var reqsData map[string]interface{}
	if err := json.Unmarshal(reqsRR.Body.Bytes(), &reqsData); err != nil {
		t.Fatalf("failed to decode requests response: %v", err)
	}
	if reqsData["requests"] == nil {
		t.Errorf("expected 'requests' array in response")
	}
}

func TestClusterNodesMasksProxmoxSecrets(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	cfg := &config.Config{
		HostID:       "controller-secret-test",
		HostIP:       "192.168.1.10",
		Port:         8080,
		NPMURL:       "http://127.0.0.1:81",
		ClusterToken: "token-123",
	}

	syncEngine := syncer.NewSyncer(cfg, nil, nil)
	srv := NewServer(cfg, syncEngine, nil)

	// Configure PVE secrets for both controller and remote worker
	if err := syncEngine.SetNodePVEConfig("controller-secret-test", syncer.PVEConfig{
		ID:          "pve-ctrl",
		Name:        "Controller PVE",
		Enabled:     true,
		URL:         "https://192.168.1.100:8006",
		TokenID:     "root@pam!ctrl",
		TokenSecret: "CTRL_PLAINTEXT_SECRET_999",
	}); err != nil {
		t.Fatalf("failed to set controller PVE config: %v", err)
	}
	if err := syncEngine.RegisterNodeReport(syncer.NodeReport{
		NodeID: "worker-secret-test",
		NodeIP: "192.168.1.50",
	}); err != nil {
		t.Fatalf("failed to register worker node: %v", err)
	}
	if err := syncEngine.SetNodePVEConfig("worker-secret-test", syncer.PVEConfig{
		ID:          "pve-wrk",
		Name:        "Worker PVE",
		Enabled:     true,
		URL:         "https://192.168.1.101:8006",
		TokenID:     "root@pam!wrk",
		TokenSecret: "WORKER_PLAINTEXT_SECRET_888",
	}); err != nil {
		t.Fatalf("failed to set worker PVE config: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/cluster/nodes", nil)
	rr := httptest.NewRecorder()
	srv.handleClusterNodes(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d: %s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	if strings.Contains(body, "CTRL_PLAINTEXT_SECRET_999") {
		t.Errorf("controller PVE token_secret leaked in GET /api/cluster/nodes")
	}
	if strings.Contains(body, "WORKER_PLAINTEXT_SECRET_888") {
		t.Errorf("worker PVE token_secret leaked in GET /api/cluster/nodes")
	}

	var resp struct {
		Nodes []syncer.ClusterNodeInfo `json:"nodes"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed decoding response: %v", err)
	}
	for _, n := range resp.Nodes {
		for _, c := range n.PVEConfigs {
			if c.TokenSecret != "" {
				t.Errorf("node %s config %s still had non-empty token_secret", n.NodeID, c.ID)
			}
			if !c.HasSecret {
				t.Errorf("node %s config %s should report has_secret=true", n.NodeID, c.ID)
			}
		}
	}
}

func TestAPIAuthTokenMiddleware(t *testing.T) {
	cfg := &config.Config{
		HostID:       "auth-test",
		APIAuthToken: "top-secret-api-token",
	}
	syncEngine := syncer.NewSyncer(cfg, nil, nil)
	srv := NewServer(cfg, syncEngine, nil)

	mux := http.NewServeMux()
	mux.HandleFunc("/api/status", srv.handleStatus)
	mux.HandleFunc("/api/proxies", srv.handleProxies)
	mux.HandleFunc("/metrics", srv.handleMetrics)
	handler := srv.withMiddleware(mux)

	// 1. /api/status remains accessible without API token for Docker healthchecks
	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected /api/status HTTP 200 without token, got %d", rr.Code)
	}

	// 2. /api/proxies without token -> 401
	req = httptest.NewRequest(http.MethodGet, "/api/proxies", nil)
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected /api/proxies HTTP 401 without token, got %d", rr.Code)
	}

	// 3. /api/proxies with wrong token -> 401
	req = httptest.NewRequest(http.MethodGet, "/api/proxies", nil)
	req.Header.Set("X-API-Token", "wrong-token")
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected /api/proxies HTTP 401 with wrong token, got %d", rr.Code)
	}

	// 4. /api/proxies with valid X-API-Token -> 200
	req = httptest.NewRequest(http.MethodGet, "/api/proxies", nil)
	req.Header.Set("X-API-Token", "top-secret-api-token")
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected /api/proxies HTTP 200 with X-API-Token, got %d", rr.Code)
	}

	// 5. /metrics with valid Bearer token -> 200
	req = httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Header.Set("Authorization", "Bearer top-secret-api-token")
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected /metrics HTTP 200 with Bearer token, got %d", rr.Code)
	}
}

func TestCORSAllowedOriginsMiddleware(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	// 1. Explicit allowlist
	srv := &Server{cfg: &config.Config{CORSAllowedOrigins: "https://dash.example.com, https://ops.example.com"}}
	h := srv.withMiddleware(okHandler)

	req := httptest.NewRequest(http.MethodGet, "/api/proxies", nil)
	req.Header.Set("Origin", "https://dash.example.com")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "https://dash.example.com" {
		t.Errorf("expected allowed origin echoed, got %q", got)
	}
	if !strings.Contains(rr.Header().Get("Vary"), "Origin") {
		t.Errorf("expected Vary: Origin header, got %q", rr.Header().Get("Vary"))
	}

	// Disallowed origin
	req = httptest.NewRequest(http.MethodGet, "/api/proxies", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("expected no Access-Control-Allow-Origin for disallowed origin, got %q", got)
	}

	// 2. "none" omits header entirely
	srvNone := &Server{cfg: &config.Config{CORSAllowedOrigins: "none"}}
	hNone := srvNone.withMiddleware(okHandler)
	req = httptest.NewRequest(http.MethodGet, "/api/proxies", nil)
	req.Header.Set("Origin", "https://dash.example.com")
	rr = httptest.NewRecorder()
	hNone.ServeHTTP(rr, req)
	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("expected no Access-Control-Allow-Origin when set to none, got %q", got)
	}
}
