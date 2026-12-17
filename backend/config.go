package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Config struct {
	Port                  string
	Host                  string
	ApiKey                string
	DataFile              string
	DBFile                string
	VisibleDelayMs        int
	SheetSource           string
	SheetPullIntervalMs   int
	SheetKeyColumn        string
	SheetPullURL          string
	SheetPullToken        string
	SheetID               string
	SheetName             string
	GoogleCredentials     string
	GoogleTokenURL        string
	GoogleSheetsAPIBase   string
	PlayRequestTTLMs      int
	SheetWebappURL        string
	SheetWebappKey        string
	SheetWebappTimeoutMs  int
	WebDir                string
	EnvFile               string
	ServerAudio           bool
	ServerAudioDeviceName string
	MpvPath               string
	MpvAudioDevice        string
	AudioRepeatCount      int
	AudioRepeatDelayMs    int
	mu                    sync.RWMutex
}

type SheetRuntime struct {
	Source              string
	SheetID             string
	SheetName           string
	GoogleCredentials   string
	GoogleTokenURL      string
	GoogleSheetsAPIBase string
	SheetPullURL        string
	SheetPullToken      string
	SheetKeyColumn      string
	VisibleDelayMs      int
	SheetPullIntervalMs int
}

func (c *Config) SheetSnapshot() SheetRuntime {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return SheetRuntime{
		Source:              c.SheetSource,
		SheetID:             c.SheetID,
		SheetName:           c.SheetName,
		GoogleCredentials:   c.GoogleCredentials,
		GoogleTokenURL:      c.GoogleTokenURL,
		GoogleSheetsAPIBase: c.GoogleSheetsAPIBase,
		SheetPullURL:        c.SheetPullURL,
		SheetPullToken:      c.SheetPullToken,
		SheetKeyColumn:      c.SheetKeyColumn,
		VisibleDelayMs:      c.VisibleDelayMs,
		SheetPullIntervalMs: c.SheetPullIntervalMs,
	}
}

func (c *Config) UpdateSheetSettings(source, sheetID, sheetName *string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if source != nil {
		c.SheetSource = *source
	}
	if sheetID != nil {
		c.SheetID = *sheetID
	}
	if sheetName != nil {
		c.SheetName = *sheetName
	}
}

func (c *Config) SetGoogleCredentials(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.GoogleCredentials = path
}

func (c *Config) ResolveEnvFile() string {
	if strings.TrimSpace(c.EnvFile) != "" {
		return c.EnvFile
	}
	if cwd, err := os.Getwd(); err == nil && cwd != "" {
		return filepath.Join(cwd, ".env")
	}
	return ".env"
}

func UpdateEnvFile(path string, updates map[string]string) error {
	if len(updates) == 0 {
		return nil
	}
	if path == "" {
		path = ".env"
	}
	existing := ""
	if data, err := os.ReadFile(path); err == nil {
		existing = string(data)
	} else if !os.IsNotExist(err) {
		return err
	}
	lines := strings.Split(existing, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	seen := map[string]bool{}
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		idx := strings.Index(trimmed, "=")
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(trimmed[:idx])
		if val, ok := updates[key]; ok {
			lines[i] = key + "=" + val
			seen[key] = true
		}
	}
	keys := make([]string, 0, len(updates))
	for k := range updates {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	sortStrings(keys)
	for _, k := range keys {
		lines = append(lines, k+"="+updates[k])
	}
	out := strings.Join(lines, "\n")
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(out), 0600); err != nil {
		return err
	}
	_ = os.Chmod(tmp, 0600)
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(path)
		if err2 := os.Rename(tmp, path); err2 != nil {
			_ = os.Remove(tmp)
			return err2
		}
	}
	_ = os.Chmod(path, 0600)
	return nil
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}

func envString(name, fallback string) string {
	if v, ok := os.LookupEnv(name); ok && v != "" {
		return v
	}
	return fallback
}

func envBool(name string, fallback bool) bool {
	v, ok := os.LookupEnv(name)
	if !ok || strings.TrimSpace(v) == "" {
		return fallback
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func envInt(name string, fallback, min int) int {
	v, ok := os.LookupEnv(name)
	if !ok || strings.TrimSpace(v) == "" {
		return fallback
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return fallback
	}
	if n < min {
		return min
	}
	return n
}

func loadEnvFile(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		idx := strings.Index(line, "=")
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		if key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, val)
		}
	}
}

func loadEnvironment() string {
	cwd, _ := os.Getwd()
	candidates := []string{filepath.Join(cwd, ".env")}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates, filepath.Join(exeDir, ".env"))
		if cwd != "" {
			candidates = append(candidates, filepath.Join(cwd, "backend", ".env"))
		}
	}
	seen := map[string]bool{}
	chosen := ""
	for _, p := range candidates {
		abs, err := filepath.Abs(p)
		if err != nil || seen[abs] {
			continue
		}
		seen[abs] = true
		if _, err := os.Stat(abs); err == nil {
			loadEnvFile(abs)
			if chosen == "" {
				chosen = abs
			}
		}
	}
	if chosen == "" {
		if cwd != "" {
			chosen = filepath.Join(cwd, ".env")
		} else {
			chosen = ".env"
		}
	}
	return chosen
}

func LoadConfig() *Config {
	envFile := loadEnvironment()
	cfg := &Config{
		Port:                  envString("PORT", "8050"),
		Host:                  envString("HOST", "127.0.0.1"),
		ApiKey:                envString("API_KEY", ""),
		DataFile:              envString("DATA_FILE", filepath.Join(".", "data", "pemanggilan.json")),
		DBFile:                envString("DB_FILE", filepath.Join(".", "data", "pemanggilan.db")),
		VisibleDelayMs:        envInt("VISIBLE_DELAY_MS", 10000, 0),
		SheetSource:           strings.ToLower(strings.TrimSpace(envString("SHEET_SOURCE", "none"))),
		SheetPullIntervalMs:   envInt("SHEET_PULL_INTERVAL_MS", 15000, 1000),
		SheetKeyColumn:        envString("SHEET_KEY_COLUMN", "NOMOR UJI"),
		SheetPullURL:          envString("SHEET_PULL_URL", ""),
		SheetPullToken:        envString("SHEET_PULL_TOKEN", ""),
		SheetID:               envString("SHEET_ID", ""),
		SheetName:             envString("SHEET_NAME", "IDENTIFIKASI"),
		GoogleCredentials:     envString("GOOGLE_APPLICATION_CREDENTIALS", ""),
		GoogleTokenURL:        envString("GOOGLE_TOKEN_URL", "https://oauth2.googleapis.com/token"),
		GoogleSheetsAPIBase:   strings.TrimRight(envString("GOOGLE_SHEETS_API_BASE", "https://sheets.googleapis.com/v4"), "/"),
		PlayRequestTTLMs:      envInt("PLAY_REQUEST_TTL_MS", 120000, 0),
		SheetWebappURL:        envString("SHEET_WEBAPP_URL", ""),
		SheetWebappKey:        envString("SHEET_WEBAPP_KEY", ""),
		SheetWebappTimeoutMs:  envInt("SHEET_WEBAPP_TIMEOUT_MS", 15000, 1000),
		WebDir:                envString("WEB_DIR", ""),
		EnvFile:               envFile,
		ServerAudio:           envBool("SERVER_AUDIO", false),
		ServerAudioDeviceName: envString("SERVER_AUDIO_DEVICE_NAME", "Server Audio"),
		MpvPath:               envString("MPV_PATH", "mpv"),
		MpvAudioDevice:        envString("MPV_AUDIO_DEVICE", ""),
		AudioRepeatCount:      envInt("AUDIO_REPEAT_COUNT", 2, 1),
		AudioRepeatDelayMs:    envInt("AUDIO_REPEAT_DELAY_MS", 5000, 0),
	}
	if cfg.SheetWebappKey == "" {
		cfg.SheetWebappKey = cfg.ApiKey
	}
	return cfg
}

func nowISO() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
}

func addMillisISO(base time.Time, ms int) string {
	return base.Add(time.Duration(ms) * time.Millisecond).UTC().Format("2006-01-02T15:04:05.000Z")
}
