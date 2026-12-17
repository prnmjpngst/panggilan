package main

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const sheetReadonlyScope = "https://www.googleapis.com/auth/spreadsheets.readonly"

type googleTokenCache struct {
	mu        sync.Mutex
	token     string
	expiresAt time.Time
}

type serviceAccount struct {
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
}

type appsScriptResponse struct {
	Ok        *bool            `json:"ok"`
	Error     string           `json:"error"`
	Headers   []string         `json:"headers"`
	Rows      []map[string]any `json:"rows"`
	KeyColumn string           `json:"keyColumn"`
}

func normalizePullPayload(headers []string, rows []map[string]any, keyColumn string) (IngestPayload, error) {
	if headers == nil {
		return IngestPayload{}, errors.New("headers tidak valid")
	}
	if rows == nil {
		return IngestPayload{}, errors.New("rows tidak valid")
	}
	cleanHeaders := make([]string, 0, len(headers))
	for _, h := range headers {
		cleanHeaders = append(cleanHeaders, strings.TrimSpace(h))
	}
	if len(cleanHeaders) == 0 {
		return IngestPayload{}, errors.New("headers kosong")
	}
	cleanRows := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		if row == nil {
			continue
		}
		hasValue := false
		for _, v := range row {
			if v != nil && rawString(v) != "" {
				hasValue = true
				break
			}
		}
		if hasValue {
			cleanRows = append(cleanRows, row)
		}
	}
	return IngestPayload{
		Headers:   cleanHeaders,
		Rows:      cleanRows,
		KeyColumn: strings.TrimSpace(keyColumn),
	}, nil
}

func httpClient() *http.Client {
	return &http.Client{Timeout: 15 * time.Second}
}

func fetchAppsScriptRows(s SheetRuntime) (IngestPayload, error) {
	if strings.TrimSpace(s.SheetPullURL) == "" {
		return IngestPayload{}, errors.New("SHEET_PULL_URL belum diatur")
	}
	target, err := url.Parse(s.SheetPullURL)
	if err != nil {
		return IngestPayload{}, errors.New("SHEET_PULL_URL tidak valid")
	}
	if s.SheetPullToken != "" {
		q := target.Query()
		q.Set("token", s.SheetPullToken)
		target.RawQuery = q.Encode()
	}
	req, err := http.NewRequest(http.MethodGet, target.String(), nil)
	if err != nil {
		return IngestPayload{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Panggilan-Backend-Go")
	resp, err := httpClient().Do(req)
	if err != nil {
		return IngestPayload{}, fmt.Errorf("apps_script: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 20*1024*1024))
	if err != nil {
		return IngestPayload{}, fmt.Errorf("apps_script: %w", err)
	}
	var payload appsScriptResponse
	if err := decodeJSONUseNumber(body, &payload); err != nil {
		return IngestPayload{}, fmt.Errorf("apps_script: respons bukan JSON (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := payload.Error
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return IngestPayload{}, fmt.Errorf("apps_script: %s", msg)
	}
	if payload.Ok != nil && !*payload.Ok {
		if payload.Error != "" {
			return IngestPayload{}, fmt.Errorf("apps_script: %s", payload.Error)
		}
		return IngestPayload{}, errors.New("apps_script: sumber sheet mengembalikan error")
	}
	return normalizePullPayload(payload.Headers, payload.Rows, payload.KeyColumn)
}

func parseServiceAccount(path string) (*serviceAccount, *rsa.PrivateKey, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil, errors.New("GOOGLE_APPLICATION_CREDENTIALS belum diatur")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("gagal membaca kredensial Google: %w", err)
	}
	return parseServiceAccountBytes(data)
}

func parseServiceAccountBytes(data []byte) (*serviceAccount, *rsa.PrivateKey, error) {
	var sa serviceAccount
	if err := json.Unmarshal(data, &sa); err != nil {
		return nil, nil, errors.New("kredensial Google bukan JSON valid")
	}
	if sa.ClientEmail == "" || sa.PrivateKey == "" {
		return nil, nil, errors.New("kredensial Google tidak memiliki client_email/private_key")
	}
	block, _ := pem.Decode([]byte(sa.PrivateKey))
	if block == nil {
		return nil, nil, errors.New("private_key PEM tidak valid")
	}
	var key *rsa.PrivateKey
	switch block.Type {
	case "PRIVATE KEY":
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, nil, err
		}
		rsaKey, ok := parsed.(*rsa.PrivateKey)
		if !ok {
			return nil, nil, errors.New("private_key bukan RSA")
		}
		key = rsaKey
	case "RSA PRIVATE KEY":
		parsed, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, nil, err
		}
		key = parsed
	default:
		return nil, nil, errors.New("tipe private_key tidak didukung: " + block.Type)
	}
	return &sa, key, nil
}

func b64url(data []byte) string {
	return base64.RawURLEncoding.EncodeToString(data)
}

func makeGoogleAssertion(sa *serviceAccount, key *rsa.PrivateKey, tokenURL string, now time.Time) (string, error) {
	headerJSON := []byte(`{"alg":"RS256","typ":"JWT"}`)
	claims := map[string]any{
		"iss":   sa.ClientEmail,
		"scope": sheetReadonlyScope,
		"aud":   tokenURL,
		"iat":   now.Unix(),
		"exp":   now.Add(time.Hour).Unix(),
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	unsigned := b64url(headerJSON) + "." + b64url(claimsJSON)
	hash := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hash[:])
	if err != nil {
		return "", err
	}
	return unsigned + "." + b64url(sig), nil
}

func getGoogleAccessToken(s SheetRuntime, cache *googleTokenCache) (string, error) {
	now := time.Now()
	if cache != nil {
		cache.mu.Lock()
		if cache.token != "" && now.Before(cache.expiresAt.Add(-time.Minute)) {
			tok := cache.token
			cache.mu.Unlock()
			return tok, nil
		}
		cache.mu.Unlock()
	}
	sa, key, err := parseServiceAccount(s.GoogleCredentials)
	if err != nil {
		return "", err
	}
	if s.GoogleTokenURL == "" {
		return "", errors.New("GOOGLE_TOKEN_URL belum diatur")
	}
	assertion, err := makeGoogleAssertion(sa, key, s.GoogleTokenURL, now)
	if err != nil {
		return "", err
	}
	form := url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"assertion":  {assertion},
	}
	req, err := http.NewRequest(http.MethodPost, s.GoogleTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("google_oauth: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return "", fmt.Errorf("google_oauth: %w", err)
	}
	var tokResp struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   any    `json:"expires_in"`
		Error       string `json:"error"`
		ErrorDesc   string `json:"error_description"`
	}
	if err := decodeJSONUseNumber(body, &tokResp); err != nil {
		return "", fmt.Errorf("google_oauth: respons bukan JSON (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := tokResp.Error
		if tokResp.ErrorDesc != "" {
			msg = strings.TrimSpace(msg + " " + tokResp.ErrorDesc)
		}
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return "", fmt.Errorf("google_oauth: %s", msg)
	}
	if tokResp.AccessToken == "" {
		return "", errors.New("google_oauth: access_token tidak ada")
	}
	expiresIn := int64(3600)
	if n, ok := tokResp.ExpiresIn.(json.Number); ok {
		if v, err := n.Int64(); err == nil {
			expiresIn = v
		}
	} else if f, ok := tokResp.ExpiresIn.(float64); ok {
		expiresIn = int64(f)
	}
	if expiresIn < 60 {
		expiresIn = 60
	}
	if cache != nil {
		cache.mu.Lock()
		cache.token = tokResp.AccessToken
		cache.expiresAt = now.Add(time.Duration(expiresIn) * time.Second)
		cache.mu.Unlock()
	}
	return tokResp.AccessToken, nil
}

func fetchGoogleSheetsRows(s SheetRuntime, cache *googleTokenCache) (IngestPayload, error) {
	if strings.TrimSpace(s.GoogleCredentials) == "" {
		return IngestPayload{}, errors.New("GOOGLE_APPLICATION_CREDENTIALS belum diatur")
	}
	if strings.TrimSpace(s.SheetID) == "" {
		return IngestPayload{}, errors.New("SHEET_ID belum diatur")
	}
	if strings.TrimSpace(s.SheetName) == "" {
		return IngestPayload{}, errors.New("SHEET_NAME belum diatur")
	}
	accessToken, err := getGoogleAccessToken(s, cache)
	if err != nil {
		return IngestPayload{}, err
	}
	rangeName := "'" + strings.ReplaceAll(s.SheetName, "'", "''") + "'"
	valuesURL := fmt.Sprintf("%s/spreadsheets/%s/values/%s?valueRenderOption=FORMATTED_VALUE&dateTimeRenderOption=FORMATTED_STRING",
		strings.TrimRight(s.GoogleSheetsAPIBase, "/"),
		url.PathEscape(s.SheetID),
		url.PathEscape(rangeName),
	)
	req, err := http.NewRequest(http.MethodGet, valuesURL, nil)
	if err != nil {
		return IngestPayload{}, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	resp, err := httpClient().Do(req)
	if err != nil {
		return IngestPayload{}, fmt.Errorf("google_sheets: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 20*1024*1024))
	if err != nil {
		return IngestPayload{}, fmt.Errorf("google_sheets: %w", err)
	}
	var sheetResp struct {
		Values [][]any `json:"values"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := decodeJSONUseNumber(body, &sheetResp); err != nil {
		return IngestPayload{}, fmt.Errorf("google_sheets: respons bukan JSON (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := fmt.Sprintf("HTTP %d", resp.StatusCode)
		if sheetResp.Error != nil && sheetResp.Error.Message != "" {
			msg += " - " + sheetResp.Error.Message
		}
		return IngestPayload{}, fmt.Errorf("google_sheets: %s", msg)
	}
	if len(sheetResp.Values) == 0 {
		return IngestPayload{}, errors.New("google_sheets: sheet kosong / tidak ada data")
	}
	rawHeaderRow := sheetResp.Values[0]
	headers := make([]string, len(rawHeaderRow))
	for i, v := range rawHeaderRow {
		headers[i] = strings.TrimSpace(rawString(v))
	}
	rows := make([]map[string]any, 0, len(sheetResp.Values)-1)
	for _, rawRow := range sheetResp.Values[1:] {
		obj := make(map[string]any, len(headers))
		for i, h := range headers {
			if i < len(rawRow) {
				obj[h] = rawRow[i]
			} else {
				obj[h] = ""
			}
		}
		rows = append(rows, obj)
	}
	return normalizePullPayload(headers, rows, s.SheetKeyColumn)
}

func StartSheetPuller(cfg *Config, store *Store) error {
	initial := cfg.SheetSnapshot()
	initialSource := strings.ToLower(strings.TrimSpace(initial.Source))
	if initialSource == "" || initialSource == "none" {
		log.Println("[sheet-pull] disabled (SHEET_SOURCE=none)")
	}
	cache := &googleTokenCache{}
	go func() {
		for {
			snap := cfg.SheetSnapshot()
			intervalMs := snap.SheetPullIntervalMs
			if intervalMs < 1000 {
				intervalMs = 1000
			}
			source := strings.ToLower(strings.TrimSpace(snap.Source))
			if source == "" || source == "none" {
				time.Sleep(time.Duration(intervalMs) * time.Millisecond)
				continue
			}
			attemptNow := formatISO(time.Now())
			_ = store.MarkSyncAttempt(attemptNow)
			var payload IngestPayload
			var err error
			if source == "google_sheets" {
				payload, err = fetchGoogleSheetsRows(snap, cache)
			} else if source == "apps_script" {
				payload, err = fetchAppsScriptRows(snap)
			} else {
				err = fmt.Errorf("SHEET_SOURCE tidak dikenal: %s", snap.Source)
			}
			if err != nil {
				_ = store.MarkSyncError(attemptNow, err.Error())
				log.Printf("[sheet-pull] error: %v", err)
			} else {
				stats, ingestErr := store.ApplyIngest(payload, source, snap.VisibleDelayMs)
				if ingestErr != nil {
					_ = store.MarkSyncError(attemptNow, ingestErr.Error())
					log.Printf("[sheet-pull] error: %v", ingestErr)
				} else {
					successNow := formatISO(time.Now())
					_ = store.MarkSyncSuccess(successNow)
					log.Printf("[sheet-pull] ok source=%s received=%d created=%d updated=%d held=%d total=%d",
						source, stats.Received, stats.Created, stats.Updated, stats.Held, stats.Total)
				}
			}
			time.Sleep(time.Duration(intervalMs) * time.Millisecond)
		}
	}()
	return nil
}

var _ = bytes.NewBuffer
