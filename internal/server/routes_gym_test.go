package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGymRoutesValidationAndMobileGuard(t *testing.T) {
	mux := http.NewServeMux()
	RegisterGymRoutes(mux, &AppEnv{Mobile: false})

	// GET /gym/status
	req := httptest.NewRequest(http.MethodGet, "/gym/status", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	var snap map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if snap["running"] != false {
		t.Fatalf("expected idle, got %+v", snap)
	}

	// Out-of-range leadMs must return 400.
	badBody := bytes.NewBufferString(`{"leadMs": 5000}`)
	req = httptest.NewRequest(http.MethodPost, "/gym/start", badBody)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for leadMs=5000, got %d", rec.Code)
	}

	// Stop is idempotent when idle.
	req = httptest.NewRequest(http.MethodPost, "/gym/stop", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("stop status=%d", rec.Code)
	}

	// Mobile must be forbidden.
	mmux := http.NewServeMux()
	RegisterGymRoutes(mmux, &AppEnv{Mobile: true})
	req = httptest.NewRequest(http.MethodPost, "/gym/start", bytes.NewBufferString(`{"leadMs":150}`))
	rec = httptest.NewRecorder()
	mmux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for mobile, got %d", rec.Code)
	}
}
