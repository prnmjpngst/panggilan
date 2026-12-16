package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

type Vehicle struct {
	ID               string          `json:"id"`
	Raw              json.RawMessage `json:"raw"`
	Status           string          `json:"status"`
	CalledCount      int             `json:"calledCount"`
	LastCalledAt     *string         `json:"lastCalledAt"`
	DoneAt           *string         `json:"doneAt"`
	PlayRequestedAt  *string         `json:"playRequestedAt"`
	PlayedAt         *string         `json:"playedAt"`
	PlayTargetDevice *string         `json:"playTargetDevice"`
	PlayRequestID    *string         `json:"playRequestId"`
	PlayResult       *string         `json:"playResult"`
	PlayError        *string         `json:"playError"`
	Evaluation       json.RawMessage `json:"evaluation"`
	VisibleAfter     *string         `json:"visibleAfter,omitempty"`
	CreatedAt        string          `json:"createdAt"`
	UpdatedAt        string          `json:"updatedAt"`
	Ord              int64           `json:"-"`
}

type Command struct {
	ID           string  `json:"id"`
	Type         string  `json:"type"`
	Plate        string  `json:"plate"`
	Gagal        bool    `json:"gagal"`
	TargetDevice *string `json:"targetDevice"`
	CreatedAt    string  `json:"createdAt"`
	DoneAt       *string `json:"doneAt"`
	Result       *string `json:"result"`
	Error        *string `json:"error"`
	Ord          int64   `json:"-"`
}

type Device struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	LastSeen  string `json:"lastSeen"`
	CreatedAt string `json:"createdAt"`
	Online    bool   `json:"online"`
}

type SyncStatus struct {
	Configured     bool    `json:"configured"`
	Source         *string `json:"source"`
	LastAttemptAt  *string `json:"lastAttemptAt"`
	LastSuccessAt  *string `json:"lastSuccessAt"`
	LastError      *string `json:"lastError"`
	IntervalMs     int     `json:"intervalMs"`
}

type MetaResponse struct {
	Headers  []string   `json:"headers"`
	Count    int        `json:"count"`
	LastSync *string    `json:"lastSync"`
	Paused   bool       `json:"paused"`
	Sync     SyncStatus `json:"sync"`
}

type VehiclesResponse struct {
	Headers  []string  `json:"headers"`
	LastSync *string   `json:"lastSync"`
	Items    []Vehicle `json:"items"`
}

type CommandsResponse struct {
	Commands []Command `json:"commands"`
}

type DevicesResponse struct {
	Devices []Device `json:"devices"`
}

type IngestPayload struct {
	Headers   []string         `json:"headers"`
	Rows      []map[string]any `json:"rows"`
	KeyColumn string           `json:"keyColumn"`
}

type IngestStats struct {
	Received int
	Created  int
	Updated  int
	Held     int
	Total    int
	Source   string
}

func decodeJSONUseNumber(data []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(out)
}

func rawString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		return fmt.Sprint(x)
	}
}

func rawField(raw json.RawMessage, key string) string {
	if len(raw) == 0 {
		return ""
	}
	var m map[string]any
	if err := decodeJSONUseNumber(raw, &m); err != nil {
		return ""
	}
	return strings.TrimSpace(rawString(m[key]))
}

func mapField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	return strings.TrimSpace(rawString(m[key]))
}

func (v *Vehicle) Plate() string {
	return rawField(v.Raw, "NOMOR KENDARAAN")
}

func (v *Vehicle) NomorUji() string {
	s := rawField(v.Raw, "NOMOR UJI")
	if s == "" {
		return v.ID
	}
	return s
}

func (v *Vehicle) Jenis() string {
	return rawField(v.Raw, "JENIS KENDARAAN")
}

func (v *Vehicle) Result() string {
	return rawField(v.Raw, "HASIL UJI")
}

func resultOfRaw(raw json.RawMessage) string {
	return strings.ToUpper(strings.TrimSpace(rawField(raw, "HASIL UJI")))
}

func resultOfMap(m map[string]any) string {
	return strings.ToUpper(strings.TrimSpace(mapField(m, "HASIL UJI")))
}
