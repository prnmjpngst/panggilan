package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
}

func envString(name, fallback string) string {
	if v, ok := os.LookupEnv(name); ok && v != "" {
		return v
	}
	return fallback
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

func loadEnvironment() {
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
	for _, p := range candidates {
		abs, err := filepath.Abs(p)
		if err != nil || seen[abs] {
			continue
		}
		seen[abs] = true
		if _, err := os.Stat(abs); err == nil {
			loadEnvFile(abs)
		}
	}
}

func LoadConfig() *Config {
	loadEnvironment()
	cfg := &Config{
		Port:                 envString("PORT", "8050"),
		Host:                 envString("HOST", "127.0.0.1"),
		ApiKey:               envString("API_KEY", ""),
		DataFile:             envString("DATA_FILE", filepath.Join(".", "data", "pemanggilan.json")),
		DBFile:               envString("DB_FILE", filepath.Join(".", "data", "pemanggilan.db")),
		VisibleDelayMs:       envInt("VISIBLE_DELAY_MS", 10000, 0),
		SheetSource:          strings.ToLower(strings.TrimSpace(envString("SHEET_SOURCE", "none"))),
		SheetPullIntervalMs:  envInt("SHEET_PULL_INTERVAL_MS", 15000, 1000),
		SheetKeyColumn:       envString("SHEET_KEY_COLUMN", "NOMOR UJI"),
		SheetPullURL:         envString("SHEET_PULL_URL", ""),
		SheetPullToken:       envString("SHEET_PULL_TOKEN", ""),
		SheetID:              envString("SHEET_ID", ""),
		SheetName:            envString("SHEET_NAME", "IDENTIFIKASI"),
		GoogleCredentials:    envString("GOOGLE_APPLICATION_CREDENTIALS", ""),
		GoogleTokenURL:       envString("GOOGLE_TOKEN_URL", "https://oauth2.googleapis.com/token"),
		GoogleSheetsAPIBase:  strings.TrimRight(envString("GOOGLE_SHEETS_API_BASE", "https://sheets.googleapis.com/v4"), "/"),
		PlayRequestTTLMs:     envInt("PLAY_REQUEST_TTL_MS", 120000, 0),
		SheetWebappURL:       envString("SHEET_WEBAPP_URL", ""),
		SheetWebappKey:       envString("SHEET_WEBAPP_KEY", ""),
		SheetWebappTimeoutMs: envInt("SHEET_WEBAPP_TIMEOUT_MS", 15000, 1000),
		WebDir:               envString("WEB_DIR", ""),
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
