package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"searcho/internal/search"
)

func TestServerEndpoints(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "test.db")

	engine, err := search.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	// Test /api/stats
	req := httptest.NewRequest(http.MethodGet, "/api/stats", nil)
	w := httptest.NewRecorder()
	statsHandler(engine)(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var stats statsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &stats); err != nil {
		t.Fatalf("unmarshal stats: %v", err)
	}

	// Test /api/search (empty query)
	req2 := httptest.NewRequest(http.MethodGet, "/api/search?q=", nil)
	w2 := httptest.NewRecorder()
	searchHandler(engine)(w2, req2)

	if w2.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w2.Code)
	}

	var searchResp searchResponse
	if err := json.Unmarshal(w2.Body.Bytes(), &searchResp); err != nil {
		t.Fatalf("unmarshal search: %v", err)
	}
	if searchResp.Count != 0 {
		t.Fatalf("expected 0 results, got %d", searchResp.Count)
	}
}
