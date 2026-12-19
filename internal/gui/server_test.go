package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestControllerStartsAndStopsProxy(t *testing.T) {
	controller := newController("127.0.0.1:0")

	if err := controller.startProxy(); err != nil {
		t.Fatalf("startProxy() error = %v", err)
	}
	state := controller.snapshot()
	if !state.ProxyRunning {
		t.Fatal("proxy is not running after start")
	}
	if state.ProxyAddress == "127.0.0.1:0" {
		t.Fatal("proxy address did not report its assigned port")
	}
	address := state.ProxyAddress

	if err := controller.stopProxy(); err != nil {
		t.Fatalf("stopProxy() error = %v", err)
	}
	if controller.snapshot().ProxyRunning {
		t.Fatal("proxy is still running after stop")
	}
	if err := controller.stopProxy(); err != nil {
		t.Fatalf("second stopProxy() error = %v", err)
	}
	if err := controller.startProxy(); err != nil {
		t.Fatalf("restart proxy: %v", err)
	}
	if got := controller.snapshot().ProxyAddress; got != address {
		t.Fatalf("proxy address after restart = %q, want %q", got, address)
	}
	if err := controller.stopProxy(); err != nil {
		t.Fatalf("stop restarted proxy: %v", err)
	}
}

func TestControllerSnapshotUsesEmptyPathList(t *testing.T) {
	state := newController("127.0.0.1:1080").snapshot()
	if state.Paths == nil {
		t.Fatal("snapshot paths are nil; the dashboard requires an empty JSON array")
	}
}

func TestDashboardServesUIAndProtectsProxyControls(t *testing.T) {
	controller := newController("127.0.0.1:0")
	if err := controller.startProxy(); err != nil {
		t.Fatalf("startProxy() error = %v", err)
	}
	t.Cleanup(func() {
		if err := controller.stopProxy(); err != nil {
			t.Errorf("stopProxy() error = %v", err)
		}
	})
	handler := &dashboard{controller: controller, token: "secret-token"}

	uiResponse := httptest.NewRecorder()
	handler.ServeHTTP(uiResponse, httptest.NewRequest(http.MethodGet, "/", nil))
	if uiResponse.Code != http.StatusOK || !strings.Contains(uiResponse.Body.String(), "Internet Bonding") {
		t.Fatalf("GET / returned status %d and body %q", uiResponse.Code, uiResponse.Body.String())
	}

	stateResponse := httptest.NewRecorder()
	handler.ServeHTTP(stateResponse, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	var state State
	if err := json.Unmarshal(stateResponse.Body.Bytes(), &state); err != nil {
		t.Fatalf("decode state response: %v", err)
	}
	if stateResponse.Code != http.StatusOK || !state.ProxyRunning {
		t.Fatalf("GET /api/state returned status %d and running=%v", stateResponse.Code, state.ProxyRunning)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/proxy/stop", nil)
	request.Host = "127.0.0.1:8787"
	unauthorized := httptest.NewRecorder()
	handler.ServeHTTP(unauthorized, request)
	if unauthorized.Code != http.StatusForbidden {
		t.Fatalf("unauthorized stop status = %d, want %d", unauthorized.Code, http.StatusForbidden)
	}
	if !controller.snapshot().ProxyRunning {
		t.Fatal("unauthorized request stopped the proxy")
	}

	request = httptest.NewRequest(http.MethodPost, "/api/proxy/stop", nil)
	request.Host = "127.0.0.1:8787"
	request.Header.Set("Origin", "http://127.0.0.1:8787")
	request.Header.Set("X-Internet-Bonding-Token", "secret-token")
	authorized := httptest.NewRecorder()
	handler.ServeHTTP(authorized, request)
	if authorized.Code != http.StatusOK {
		t.Fatalf("authorized stop status = %d, body = %q", authorized.Code, authorized.Body.String())
	}
	if controller.snapshot().ProxyRunning {
		t.Fatal("authorized request did not stop the proxy")
	}
}

func TestDashboardRejectsNonLoopbackControlOrigin(t *testing.T) {
	handler := &dashboard{controller: newController("127.0.0.1:0"), token: "secret-token"}
	request := httptest.NewRequest(http.MethodPost, "/api/proxy/start", nil)
	request.Host = "127.0.0.1:8787"
	request.Header.Set("Origin", "http://evil.example")
	request.Header.Set("X-Internet-Bonding-Token", "secret-token")
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusForbidden {
		t.Fatalf("control request from foreign origin status = %d, want %d", response.Code, http.StatusForbidden)
	}
	if handler.controller.snapshot().ProxyRunning {
		t.Fatal("foreign-origin request started the proxy")
	}
}
