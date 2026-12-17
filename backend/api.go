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
	"path/filepath"
	"strings"
	"time"
)

//go:embed web
var webFiles embed.FS

type App struct {
	cfg        *Config
	store      *Store
	playback   *PlaybackManager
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
		playback:   NewPlaybackManager(),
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
	mux.HandleFunc("GET /api/config", a.handleConfigGet)
	mux.HandleFunc("POST /api/config/sheet", a.handleConfigSheet)
	mux.HandleFunc("POST /api/config/google-key", a.handleConfigGoogleKey)
	mux.HandleFunc("GET /api/playback", a.handlePlayback)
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
	snap := a.cfg.SheetSnapshot()
	configured := snap.Source != "" && snap.Source != "none"
	var source *string
	if configured {
		s := snap.Source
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
			IntervalMs:    snap.SheetPullIntervalMs,
		},
	})
}

func (a *App) handleIngest(w http.ResponseWriter, r *http.Request) {
	var body IngestPayload
	if err := decodeBody(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	stats, err := a.store.ApplyIngest(body, "api", a.cfg.SheetSnapshot().VisibleDelayMs)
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

func defaultCredentialsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		dir, _ = os.Getwd()
		if strings.TrimSpace(dir) == "" {
			dir = "."
		}
	}
	return filepath.Join(dir, "panggilan", "service-account.json")
}

func readServiceAccountEmail(path string) (string, bool) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", false
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return "", false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", true
	}
	var sa serviceAccount
	if err := json.Unmarshal(data, &sa); err != nil {
		return "", true
	}
	return strings.TrimSpace(sa.ClientEmail), true
}

func (a *App) handlePlayback(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.playback.Get())
}

func (a *App) handleConfigGet(w http.ResponseWriter, r *http.Request) {
	snap := a.cfg.SheetSnapshot()
	email, exists := readServiceAccountEmail(snap.GoogleCredentials)
	writeJSON(w, http.StatusOK, map[string]any{
		"sheetSource":             snap.Source,
		"sheetId":                 snap.SheetID,
		"sheetName":               snap.SheetName,
		"googleCredentialsPath":   snap.GoogleCredentials,
		"googleCredentialsExists": exists,
		"serviceAccountEmail":     email,
		"sheetPullIntervalMs":     snap.SheetPullIntervalMs,
		"visibleDelayMs":          snap.VisibleDelayMs,
		"serverAudio":             a.cfg.ServerAudio,
		"serverAudioDeviceName":   a.cfg.ServerAudioDeviceName,
	})
}

func (a *App) handleConfigSheet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SheetSource *string `json:"sheetSource"`
		SheetID     *string `json:"sheetId"`
		SheetName   *string `json:"sheetName"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if body.SheetSource == nil && body.SheetID == nil && body.SheetName == nil {
		writeError(w, http.StatusBadRequest, "no config fields")
		return
	}
	updates := map[string]string{}
	if body.SheetSource != nil {
		src := strings.ToLower(strings.TrimSpace(*body.SheetSource))
		if src != "google_sheets" && src != "apps_script" && src != "none" {
			writeError(w, http.StatusBadRequest, "sheetSource tidak valid")
			return
		}
		*body.SheetSource = src
		updates["SHEET_SOURCE"] = src
	}
	if body.SheetID != nil {
		id := strings.TrimSpace(*body.SheetID)
		*body.SheetID = id
		updates["SHEET_ID"] = id
	}
	if body.SheetName != nil {
		name := strings.TrimSpace(*body.SheetName)
		if name == "" {
			name = "IDENTIFIKASI"
		}
		*body.SheetName = name
		updates["SHEET_NAME"] = name
	}
	if err := UpdateEnvFile(a.cfg.ResolveEnvFile(), updates); err != nil {
		writeError(w, http.StatusInternalServerError, "gagal menyimpan .env: "+err.Error())
		return
	}
	a.cfg.UpdateSheetSettings(body.SheetSource, body.SheetID, body.SheetName)
	snap := a.cfg.SheetSnapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"sheetSource": snap.Source,
		"sheetId":     snap.SheetID,
		"sheetName":   snap.SheetName,
	})
}

func (a *App) handleConfigGoogleKey(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(io.LimitReader(r.Body, 1024*1024+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "gagal membaca file")
		return
	}
	if len(data) > 1024*1024 {
		writeError(w, http.StatusRequestEntityTooLarge, "file key terlalu besar (maks 1MB)")
		return
	}
	sa, _, err := parseServiceAccountBytes(data)
	if err != nil {
		writeError(w, http.StatusBadRequest, "file JSON service account tidak valid: "+err.Error())
		return
	}
	snap := a.cfg.SheetSnapshot()
	target := strings.TrimSpace(snap.GoogleCredentials)
	if target == "" {
		target = defaultCredentialsPath()
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := os.MkdirAll(filepath.Dir(absTarget), 0700); err != nil {
		writeError(w, http.StatusInternalServerError, "gagal membuat folder key: "+err.Error())
		return
	}
	tmp := absTarget + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		writeError(w, http.StatusInternalServerError, "gagal menulis key: "+err.Error())
		return
	}
	_ = os.Chmod(tmp, 0600)
	if err := os.Rename(tmp, absTarget); err != nil {
		_ = os.Remove(absTarget)
		if err2 := os.Rename(tmp, absTarget); err2 != nil {
			_ = os.Remove(tmp)
			writeError(w, http.StatusInternalServerError, "gagal menyimpan key: "+err2.Error())
			return
		}
	}
	_ = os.Chmod(absTarget, 0600)
	if err := UpdateEnvFile(a.cfg.ResolveEnvFile(), map[string]string{
		"GOOGLE_APPLICATION_CREDENTIALS": absTarget,
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "gagal menyimpan .env: "+err.Error())
		return
	}
	a.cfg.SetGoogleCredentials(absTarget)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                      true,
		"googleCredentialsPath":   absTarget,
		"googleCredentialsExists": true,
		"serviceAccountEmail":     strings.TrimSpace(sa.ClientEmail),
	})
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
