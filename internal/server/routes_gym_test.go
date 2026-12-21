package server

import (
	"bytes"
	"encoding/json"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"tarkovmap/internal/gym"
	"tarkovmap/internal/peek"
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

// TestGymStripGrabRectMatchesROI 回归：条带截图必须正好盖住 LayoutFor 的 ROI。
// 曾经把 ROI.Min 当中心交给 peek.CaptureRect（它的前两个参数是中心点），
// 3440x1440 下实际抓到 (1639,1012)-(1908,1076)，整体偏左 134px、偏上 32px：
// 读到的「目标线」其实是鼠标图标、「移动线」是固定粗边框，一局下来 0 次点击。
func TestGymStripGrabRectMatchesROI(t *testing.T) {
	cfg := gym.DefaultConfig()
	cases := []image.Rectangle{
		image.Rect(0, 0, 3440, 1440),
		image.Rect(0, 0, 1920, 1080),
		image.Rect(0, 0, 2560, 1440),
	}
	for _, client := range cases {
		lay := gym.LayoutFor(client, cfg)
		x, y, w, h := gym.StripGrabArgs(lay, client.Dx(), client.Dy(), peek.CaptureRect)
		got := image.Rect(x, y, x+w, y+h)
		if got != lay.ROI {
			t.Fatalf("client %v：条带截图矩形 %v != ROI %v（传了 ROI.Min 而不是 ROI 中心？）", client, got, lay.ROI)
		}
	}
}

func TestGymStopWaitsForRelease(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	g := gymState{running: true, stop: writer, done: make(chan struct{})}
	if g.requestStop(time.Millisecond) || !g.running {
		t.Fatal("timeout must not claim exit")
	}
	if _, err := reader.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("stop signal: %v", err)
	}
	go func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.running = false
		close(g.done)
	}()
	if !g.requestStop(time.Second) || !g.requestStop(time.Second) {
		t.Fatal("stop should be idempotent")
	}
}
