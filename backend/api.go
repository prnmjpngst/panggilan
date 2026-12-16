package main

import (
	"bytes"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

//go:embed web
var webFiles embed.FS

type App struct {
	cfg        *Config
	store      *Store
	webFS      fs.FS
	fileServer http.Handler
}

func NewApp(cfg *Config, store *Store) (*App, error) {
	var webFS fs.FS
	if strings.TrimSpace(cfg.WebDir) != "" {
		webFS = os.DirFS(cfg.WebDir)
	} else {
		sub, err := fs.Sub(webFiles, "web")
		if err != nil {
			return nil, err
		}
		webFS = sub
	}
	return &App{
		cfg:        cfg,
		store:      store,
		webFS:      webFS,
		fileServer: http.FileServer(http.FS(webFS)),
	}, nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeBody(r *http.Request, out any) error {
	if r.Body == nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 20*1024*1024))
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	return decodeJSONUseNumber(data, out)
}

func (a *App) authorized(r *http.Request) bool {
	if a.cfg.ApiKey == "" {
		return true
	}
	key := r.Header.Get("X-API-Key")
	if key == "" {
		key = r.URL.Query().Get("apiKey")
	}
	if len(key) != len(a.cfg.ApiKey) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(key), []byte(a.cfg.ApiKey)) == 1
}

func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", a.handleHealth)
	mux.HandleFunc("GET /api/meta", a.handleMeta)
	mux.HandleFunc("POST /api/ingest", a.handleIngest)
	mux.HandleFunc("GET /api/vehicles", a.handleListVehicles)
	mux.HandleFunc("GET /api/vehicles/{id}", a.handleGetVehicle)
	mux.HandleFunc("POST /api/vehicles/{id}/call", a.handleCall)
	mux.HandleFunc("POST /api/vehicles/{id}/done", a.handleDone)
	mux.HandleFunc("POST /api/vehicles/{id}/reset", a.handleReset)
	mux.HandleFunc("POST /api/vehicles/{id}/play", a.handlePlay)
	mux.HandleFunc("POST /api/vehicles/{id}/played", a.handlePlayed)
	mux.HandleFunc("POST /api/vehicles/{id}/evaluation", a.handleEvaluation)
	mux.HandleFunc("GET /api/sheet/ping", a.handleSheetPing)
	mux.HandleFunc("GET /api/commands", a.handleCommandsList)
	mux.HandleFunc("POST /api/commands", a.handleCommandCreate)
	mux.HandleFunc("POST /api/commands/{id}/done", a.handleCommandDone)
	mux.HandleFunc("POST /api/devices/register", a.handleDeviceRegister)
	mux.HandleFunc("GET /api/devices", a.handleDevices)
	mux.HandleFunc("GET /api/pause", a.handlePauseGet)
	mux.HandleFunc("POST /api/pause", a.handlePauseSet)
	mux.HandleFunc("POST /api/queue/clear", a.handleQueueClear)
	mux.HandleFunc("POST /api/clear", a.handleClear)
	mux.HandleFunc("GET /display", a.handleDisplay)
	mux.HandleFunc("GET /", a.handleStatic)

	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// Support /pemanggilan/... prefix like the old Express backend.
		if r.URL.Path == "/pemanggilan" || strings.HasPrefix(r.URL.Path, "/pemanggilan/") {
			p := strings.TrimPrefix(r.URL.Path, "/pemanggilan")
			if p == "" {
				p = "/"
			}
			r2 := r.Clone(r.Context())
			r2.URL.Path = p
			r2.URL.RawPath = ""
			r = r2
		}
		if strings.HasPrefix(r.URL.Path, "/api/") && !a.authorized(r) {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		mux.ServeHTTP(w, r)
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-API-Key")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		inner.ServeHTTP(w, r)
	})
}

func (a *App) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "service": "pemanggilan"})
}

func (a *App) handleMeta(w http.ResponseWriter, r *http.Request) {
	headers, _ := a.store.Headers()
	lastSync, _ := a.store.LastSync()
	paused, _ := a.store.GetPaused()
	now := nowISO()
	items, _ := a.store.ListVisibleVehicles(now)
	attempt, success, lastErr, _ := a.store.GetSyncState()
	if success == nil {
		success = lastSync
	}
	configured := a.cfg.SheetSource != "" && a.cfg.SheetSource != "none"
	var source *string
	if configured {
		s := a.cfg.SheetSource
		source = &s
	}
	writeJSON(w, http.StatusOK, MetaResponse{
		Headers:  headers,
		Count:    len(items),
		LastSync: lastSync,
		Paused:   paused,
		Sync: SyncStatus{
			Configured:    configured,
			Source:        source,
			LastAttemptAt: attempt,
			LastSuccessAt: success,
			LastError:     lastErr,
			IntervalMs:    a.cfg.SheetPullIntervalMs,
		},
	})
}

func (a *App) handleIngest(w http.ResponseWriter, r *http.Request) {
	var body IngestPayload
	if err := decodeBody(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	stats, err := a.store.ApplyIngest(body, "api", a.cfg.VisibleDelayMs)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"received": stats.Received,
		"created":  stats.Created,
		"updated":  stats.Updated,
		"held":     stats.Held,
		"total":    stats.Total,
	})
}

func (a *App) handleListVehicles(w http.ResponseWriter, r *http.Request) {
	nowTime := time.Now()
	now := formatISO(nowTime)
	_ = a.store.ExpireStalePlayRequests(nowTime, time.Duration(a.cfg.PlayRequestTTLMs)*time.Millisecond)
	items, err := a.store.ListVisibleVehicles(now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	status := r.URL.Query().Get("status")
	if status != "" {
		filtered := make([]Vehicle, 0, len(items))
		for _, v := range items {
			if v.Status == status {
				filtered = append(filtered, v)
			}
		}
		items = filtered
	}
	headers, _ := a.store.Headers()
	lastSync, _ := a.store.LastSync()
	writeJSON(w, http.StatusOK, VehiclesResponse{Headers: headers, LastSync: lastSync, Items: items})
}

func (a *App) handleGetVehicle(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	v, err := a.store.GetVehicle(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if v == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (a *App) handleCall(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	now := nowISO()
	v, err := a.store.CallVehicle(id, now)
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "vehicle": v})
}

func (a *App) handleDone(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	now := nowISO()
	v, err := a.store.DoneVehicle(id, now)
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "vehicle": v})
}

func (a *App) handleReset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	now := nowISO()
	v, err := a.store.ResetVehicle(id, now)
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "vehicle": v})
}

func (a *App) handlePlay(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		TargetDevice *string `json:"targetDevice"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	target := body.TargetDevice
	if target != nil && strings.TrimSpace(*target) == "" {
		target = nil
	}
	nowTime := time.Now()
	_ = a.store.ExpireStalePlayRequests(nowTime, time.Duration(a.cfg.PlayRequestTTLMs)*time.Millisecond)
	now := formatISO(nowTime)
	v, playID, duplicate, err := a.store.PlayVehicle(id, target, now)
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if duplicate {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "vehicle": v, "duplicate": true})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "vehicle": v, "playRequestId": playID})
}

func (a *App) handlePlayed(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Success *bool  `json:"success"`
		Error   string `json:"error"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	success := true
	if body.Success != nil {
		success = *body.Success
	}
	now := nowISO()
	v, err := a.store.PlayedVehicle(id, success, body.Error, now)
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "vehicle": v})
}

func (a *App) handleEvaluation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Values map[string]any `json:"values"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if len(body.Values) == 0 {
		writeError(w, http.StatusBadRequest, "values required")
		return
	}
	now := nowISO()
	evalObj := map[string]any{
		"values":      body.Values,
		"submittedAt": now,
		"syncedAt":    nil,
		"syncError":   "fitur evaluasi dinonaktifkan",
		"sheetRow":    nil,
	}
	evalJSON, _ := json.Marshal(evalObj)
	v, err := a.store.SetEvaluation(id, evalJSON, now)
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"synced":    false,
		"syncError": "fitur evaluasi dinonaktifkan",
		"warning":   "Tersimpan di server, belum tersinkron ke sheet",
		"vehicle":   v,
	})
}

func (a *App) handleSheetPing(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(a.cfg.SheetWebappURL) == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "configured": false, "error": "SHEET_WEBAPP_URL belum diatur di .env",
		})
		return
	}
	payload, _ := json.Marshal(map[string]any{"action": "ping", "apiKey": a.cfg.SheetWebappKey})
	client := &http.Client{Timeout: time.Duration(a.cfg.SheetWebappTimeoutMs) * time.Millisecond}
	resp, err := client.Post(a.cfg.SheetWebappURL, "application/json", bytes.NewReader(payload))
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "configured": true, "error": err.Error()})
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	var result struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Sheet string `json:"sheet"`
		Rows  int    `json:"rows"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "configured": true, "error": fmt.Sprintf("respons bukan JSON (HTTP %d)", resp.StatusCode),
		})
		return
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !result.OK {
		msg := result.Error
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "configured": true, "error": msg})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "configured": true, "sheet": result.Sheet, "rows": result.Rows})
}

func (a *App) handleCommandsList(w http.ResponseWriter, r *http.Request) {
	pending := r.URL.Query().Get("pending")
	pendingOnly := pending == "1" || pending == "true"
	commands, err := a.store.ListCommands(pendingOnly)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, CommandsResponse{Commands: commands})
}

func (a *App) handleCommandCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Type         string  `json:"type"`
		Plate        string  `json:"plate"`
		Gagal        bool    `json:"gagal"`
		TargetDevice *string `json:"targetDevice"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	cmdType := strings.TrimSpace(body.Type)
	if cmdType == "" {
		cmdType = "test"
	}
	plate := body.Plate
	target := body.TargetDevice
	if target != nil && strings.TrimSpace(*target) == "" {
		target = nil
	}
	now := nowISO()
	c, err := a.store.CreateCommand(cmdType, plate, body.Gagal, target, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "command": c})
}

func (a *App) handleCommandDone(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Success *bool  `json:"success"`
		Error   string `json:"error"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	success := true
	if body.Success != nil {
		success = *body.Success
	}
	now := nowISO()
	c, err := a.store.MarkCommandDone(id, success, body.Error, now)
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "command": c})
}

func (a *App) handleDeviceRegister(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	id := strings.TrimSpace(body.ID)
	if id == "" {
		id = "dev-" + randomID(8)
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = id
	}
	d, err := a.store.RegisterDevice(id, name, nowISO())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "device": d})
}

func (a *App) handleDevices(w http.ResponseWriter, r *http.Request) {
	devices, err := a.store.ListDevices(time.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, DevicesResponse{Devices: devices})
}

func (a *App) handlePauseGet(w http.ResponseWriter, r *http.Request) {
	paused, err := a.store.GetPaused()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"paused": paused})
}

func (a *App) handlePauseSet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Paused *bool `json:"paused"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	paused, err := a.store.GetPaused()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if body.Paused != nil {
		paused = *body.Paused
	} else {
		paused = !paused
	}
	if err := a.store.SetPaused(paused); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "paused": paused})
}

func (a *App) handleQueueClear(w http.ResponseWriter, r *http.Request) {
	if err := a.store.ClearQueue(nowISO()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleClear(w http.ResponseWriter, r *http.Request) {
	if err := a.store.ClearAll(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleDisplay(w http.ResponseWriter, r *http.Request) {
	data, err := fs.ReadFile(a.webFS, "display.html")
	if err != nil {
		writeError(w, http.StatusNotFound, "display not found")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (a *App) handleStatic(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, ".html") || r.URL.Path == "/" {
		w.Header().Set("Cache-Control", "no-store")
	}
	a.fileServer.ServeHTTP(w, r)
}

var _ = log.Printf
