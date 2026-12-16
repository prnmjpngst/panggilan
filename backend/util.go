package main

import (
	"crypto/rand"
	"encoding/json"
	"math/big"
	"net/url"
	"strings"
	"time"
)

const idAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

func randomID(n int) string {
	if n <= 0 {
		n = 8
	}
	var b strings.Builder
	for i := 0; i < n; i++ {
		idx, err := rand.Int(rand.Reader, big.NewInt(int64(len(idAlphabet))))
		if err != nil {
			b.WriteByte(idAlphabet[i%len(idAlphabet)])
			continue
		}
		b.WriteByte(idAlphabet[idx.Int64()])
	}
	return b.String()
}

func formatISO(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

func parseISOTime(s string) (time.Time, error) {
	return time.Parse(time.RFC3339Nano, strings.TrimSpace(s))
}

func sameStringPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func nonEmptyPtr(s string) *string {
	if s == "" {
		return nil
	}
	v := s
	return &v
}

func ptrValue(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func rawOrNull(raw json.RawMessage) any {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return raw
}

func queryEscape(s string) string {
	return url.QueryEscape(s)
}
