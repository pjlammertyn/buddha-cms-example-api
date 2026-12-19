package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCostEstimateEndpoints(t *testing.T) {
	mux := newMux(newRateLimiter(20, time.Minute))

	// Health check
	req := httptest.NewRequest(http.MethodGet, "/api/cost-estimates/health", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"ok"`) {
		t.Fatalf("expected 200 on health, got %d: %s", rec.Code, rec.Body.String())
	}

	// List procedures (default English)
	req = httptest.NewRequest(http.MethodGet, "/api/cost-estimates", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Cataract") || !strings.Contains(rec.Body.String(), "Ophthalmology") {
		t.Fatalf("expected English procedure catalog, got %d: %s", rec.Code, rec.Body.String())
	}

	// List procedures (Dutch via ?lang=nl)
	req = httptest.NewRequest(http.MethodGet, "/api/cost-estimates?lang=nl", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Oftalmologie") || !strings.Contains(rec.Body.String(), "Totale Knieprothese") {
		t.Fatalf("expected Dutch procedure catalog, got %d: %s", rec.Code, rec.Body.String())
	}

	// Valid single-room calculation (default English)
	payload, _ := json.Marshal(CostEstimateRequest{
		Procedure: "cataract",
		RoomType:  "single",
		Insurance: "standard",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/cost-estimates/calculate", bytes.NewReader(payload))
	req.RemoteAddr = "192.0.2.10:1234"
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp JSONResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !resp.OK || resp.Estimate == nil {
		t.Fatalf("unexpected estimate response: %s", rec.Body.String())
	}
	if resp.Estimate.TotalEstimateEUR <= resp.Estimate.PersonalShareEUR {
		t.Fatalf("expected single room supplements to increase total, got %+v", resp.Estimate)
	}
	if !strings.Contains(resp.Estimate.Disclaimer, "non-binding estimate") {
		t.Fatalf("expected English disclaimer by default, got %q", resp.Estimate.Disclaimer)
	}

	// Unknown procedure (English default vs Dutch Accept-Language)
	bad, _ := json.Marshal(CostEstimateRequest{Procedure: "nonexistent", RoomType: "shared", Insurance: "standard"})
	req = httptest.NewRequest(http.MethodPost, "/api/cost-estimates/calculate", bytes.NewReader(bad))
	req.RemoteAddr = "192.0.2.10:1234"
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Unknown procedure") {
		t.Fatalf("expected 400 English error for unknown procedure, got %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/cost-estimates/calculate", bytes.NewReader(bad))
	req.Header.Set("Accept-Language", "nl-BE,nl;q=0.9")
	req.RemoteAddr = "192.0.2.10:1234"
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Onbekende ingreep") {
		t.Fatalf("expected 400 Dutch error for unknown procedure, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestSecurityHeadersAndCORS(t *testing.T) {
	h := securityHeadersMiddleware(corsMiddleware("https://example.com", newMux(nil)))

	req := httptest.NewRequest(http.MethodOptions, "/api/cost-estimates/calculate", nil)
	req.Header.Set("Origin", "https://example.com")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Origin") != "https://example.com" {
		t.Fatalf("expected 204 CORS preflight, got %d (%q)", rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
	}

	postReq := httptest.NewRequest(http.MethodPost, "/api/cost-estimates/calculate", strings.NewReader(`{"procedure":"cataract"}`))
	postReq.Header.Set("Content-Type", "text/plain")
	postReq.RemoteAddr = "192.0.2.50:1234"
	postRec := httptest.NewRecorder()
	h.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for text/plain Content-Type, got %d", postRec.Code)
	}
	if postRec.Header().Get("X-Content-Type-Options") != "nosniff" || postRec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("expected security headers, got %+v", postRec.Header())
	}
}
