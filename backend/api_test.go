package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func newTestServer(t *testing.T, visibleDelayMs int) (*httptest.Server, *Store, *Config) {
	t.Helper()
	dir := t.TempDir()
	cfg := &Config{
		Port:                 "0",
		Host:                 "127.0.0.1",
		ApiKey:               "test-key",
		DBFile:               filepath.Join(dir, "test.db"),
		DataFile:             filepath.Join(dir, "missing.json"),
		VisibleDelayMs:       visibleDelayMs,
		SheetSource:          "none",
		SheetPullIntervalMs:  15000,
		SheetKeyColumn:       "NOMOR UJI",
		PlayRequestTTLMs:     120000,
		SheetWebappTimeoutMs: 1000,
	}
	store, err := OpenStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	app, err := NewApp(cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app.Handler())
	t.Cleanup(func() {
		srv.Close()
		store.Close()
	})
	return srv, store, cfg
}

func doJSON(t *testing.T, method, url, key string, body any) (int, map[string]any) {
	t.Helper()
	var reader *bytes.Reader
	if body == nil {
		reader = bytes.NewReader(nil)
	} else {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	if key != "" {
		req.Header.Set("X-API-Key", key)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestAuthAndCoreFlow(t *testing.T) {
	srv, _, _ := newTestServer(t, 0)
	key := "test-key"

	status, body := doJSON(t, http.MethodGet, srv.URL+"/health", "", nil)
	if status != 200 || body["ok"] != true {
		t.Fatalf("health failed: %d %v", status, body)
	}
	status, _ = doJSON(t, http.MethodGet, srv.URL+"/api/vehicles", "", nil)
	if status != 401 {
		t.Fatalf("expected 401 without key, got %d", status)
	}

	ingest := map[string]any{
		"headers":   []string{"NOMOR KENDARAAN", "NOMOR UJI", "JENIS KENDARAAN", "HASIL UJI"},
		"keyColumn": "NOMOR UJI",
		"rows": []map[string]any{
			{"NOMOR KENDARAAN": "N 1 A", "NOMOR UJI": "UJI-1", "JENIS KENDARAAN": "PICKUP", "HASIL UJI": "LULUS"},
			{"NOMOR KENDARAAN": "N 2 B", "NOMOR UJI": "UJI-2", "JENIS KENDARAAN": "TRUCK", "HASIL UJI": "PANGGIL"},
		},
	}
	status, body = doJSON(t, http.MethodPost, srv.URL+"/api/ingest", key, ingest)
	if status != 200 || body["total"].(float64) != 2 {
		t.Fatalf("ingest failed: %d %v", status, body)
	}

	status, body = doJSON(t, http.MethodGet, srv.URL+"/api/vehicles", key, nil)
	if status != 200 || len(body["items"].([]any)) != 2 {
		t.Fatalf("expected 2 vehicles: %d %v", status, body)
	}

	status, body = doJSON(t, http.MethodPost, srv.URL+"/api/devices/register", key, map[string]any{"id": "dev-1", "name": "TV"})
	if status != 200 || body["ok"] != true {
		t.Fatalf("register failed: %d %v", status, body)
	}
	status, body = doJSON(t, http.MethodPost, srv.URL+"/api/vehicles/UJI-1/play", key, map[string]any{"targetDevice": "dev-1"})
	if status != 200 || body["playRequestId"] == "" {
		t.Fatalf("play failed: %d %v", status, body)
	}
	status, body = doJSON(t, http.MethodPost, srv.URL+"/api/vehicles/UJI-1/play", key, map[string]any{"targetDevice": "dev-1"})
	if status != 200 || body["duplicate"] != true {
		t.Fatalf("duplicate play failed: %d %v", status, body)
	}
	status, body = doJSON(t, http.MethodPost, srv.URL+"/api/vehicles/UJI-1/played", key, map[string]any{"success": true})
	if status != 200 || body["vehicle"].(map[string]any)["playRequestedAt"] != nil {
		t.Fatalf("played failed: %d %v", status, body)
	}

	status, body = doJSON(t, http.MethodPost, srv.URL+"/api/commands", key, map[string]any{"type": "test", "plate": "N1234YK", "gagal": true})
	if status != 200 || body["command"].(map[string]any)["id"] == "" {
		t.Fatalf("command create failed: %d %v", status, body)
	}
	cmdID := body["command"].(map[string]any)["id"].(string)
	status, body = doJSON(t, http.MethodGet, srv.URL+"/api/commands?pending=1", key, nil)
	if status != 200 || len(body["commands"].([]any)) != 1 {
		t.Fatalf("pending command list failed: %d %v", status, body)
	}
	status, body = doJSON(t, http.MethodPost, srv.URL+"/api/commands/"+cmdID+"/done", key, map[string]any{"success": true})
	if status != 200 || body["command"].(map[string]any)["doneAt"] == nil {
		t.Fatalf("command done failed: %d %v", status, body)
	}

	status, body = doJSON(t, http.MethodPost, srv.URL+"/api/pause", key, map[string]any{"paused": true})
	if status != 200 || body["paused"] != true {
		t.Fatalf("pause failed: %d %v", status, body)
	}
	status, body = doJSON(t, http.MethodGet, srv.URL+"/api/meta", key, nil)
	if status != 200 || body["paused"] != true || body["count"].(float64) != 2 {
		t.Fatalf("meta failed: %d %v", status, body)
	}
}

func TestVisibleDelay(t *testing.T) {
	srv, _, _ := newTestServer(t, 200)
	key := "test-key"
	ingest := map[string]any{
		"headers":   []string{"NOMOR KENDARAAN", "NOMOR UJI", "HASIL UJI"},
		"keyColumn": "NOMOR UJI",
		"rows": []map[string]any{
			{"NOMOR KENDARAAN": "N 1 A", "NOMOR UJI": "UJI-1", "HASIL UJI": "LULUS"},
		},
	}
	status, body := doJSON(t, http.MethodPost, srv.URL+"/api/ingest", key, ingest)
	if status != 200 || body["held"].(float64) != 1 {
		t.Fatalf("ingest held failed: %d %v", status, body)
	}
	status, body = doJSON(t, http.MethodGet, srv.URL+"/api/vehicles", key, nil)
	if status != 200 || len(body["items"].([]any)) != 0 {
		t.Fatalf("row should be hidden during hold: %d %v", status, body)
	}
	time.Sleep(300 * time.Millisecond)
	status, body = doJSON(t, http.MethodGet, srv.URL+"/api/vehicles", key, nil)
	if status != 200 || len(body["items"].([]any)) != 1 {
		t.Fatalf("row should be visible after hold: %d %v", status, body)
	}
}
