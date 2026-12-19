package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func writeEnvelope(t *testing.T, w http.ResponseWriter, code int, data any) {
	t.Helper()
	env := map[string]any{"code": code, "message": "ok", "request_id": "rid-1"}
	if data != nil {
		env["data"] = data
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(env)
}

func TestUIDSendCodeAndHeaders(t *testing.T) {
	var gotPath, gotAuth, gotFRID, gotCID string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotFRID = r.Header.Get("X-BLM-FRID")
		gotCID = r.Header.Get("X-BLM-CID")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("x-request-id", "req-abc")
		writeEnvelope(t, w, 0, map[string]any{})
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok-123")
	c.SetCID("cid-previous")
	err := c.UIDSendCode(context.Background(), "10086")
	if err != nil {
		t.Fatalf("UIDSendCode error: %v", err)
	}
	if gotPath != PathUIDSendCode {
		t.Fatalf("path = %s", gotPath)
	}
	if gotAuth != "Bearer tok-123" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if len(gotFRID) != 36 || strings.Count(gotFRID, "-") != 4 {
		t.Fatalf("X-BLM-FRID no parece UUID: %q", gotFRID)
	}
	if gotCID != "cid-previous" {
		t.Fatalf("X-BLM-CID = %q", gotCID)
	}
	if gotBody["playerId"] != float64(10086) {
		t.Fatalf("body = %v", gotBody)
	}
}

func TestCIDFilledFromResponseHeader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("x-request-id", "req-first")
		writeEnvelope(t, w, 0, map[string]any{})
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "tok")
	if err := c.UIDSendCode(context.Background(), "1"); err != nil {
		t.Fatal(err)
	}
	if c.CID() != "req-first" {
		t.Fatalf("CID = %q, quiero req-first", c.CID())
	}
}

func TestUIDLoginParsesSession(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != PathUIDLogin {
			t.Errorf("path = %s", r.URL.Path)
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["playerId"] != float64(123) || body["code"] != float64(456789) {
			t.Errorf("body = %v", body)
		}
		writeEnvelope(t, w, 200, map[string]any{"token": "info-xyz", "expire_time": "1700000000"})
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "")
	s, err := c.UIDLogin(context.Background(), "123", "456789")
	if err != nil {
		t.Fatalf("UIDLogin error: %v", err)
	}
	if s.Token != "info-xyz" {
		t.Fatalf("token = %q", s.Token)
	}
	if got := s.ExpireAtMs(); got != 1700000000000 {
		t.Fatalf("ExpireAtMs = %d", got)
	}
}

func TestMeAndResultFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good" {
			t.Errorf("auth = %q", r.Header.Get("Authorization"))
		}
		env := `{"code":"0","message":"ok","request_id":"r","result":{"id":62404,"cuid":"c1","nickname":"nick","player_type":1,"total_click_count":"42","total_click_consume":3,"room_no":"r9"}}`
		_, _ = w.Write([]byte(env))
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "good")
	u, err := c.Me(context.Background())
	if err != nil {
		t.Fatalf("Me error: %v", err)
	}
	if u.CUID != "c1" || u.Nickname != "nick" || int64(u.ID) != 62404 || int64(u.TotalClickCount) != 42 || int64(u.TotalClickConsume) != 3 || u.RoomNo != "r9" {
		t.Fatalf("user = %+v", u)
	}
}

func TestMeWithoutTokenIsSessionInvalid(t *testing.T) {
	c := NewClient("http://127.0.0.1:1", "")
	_, err := c.Me(context.Background())
	if !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("err = %v, quiero ErrSessionInvalid", err)
	}
}

func TestSessionInvalidEnvelopeCodes(t *testing.T) {
	for _, code := range []int{10002, 10003, 10024} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeEnvelope(t, w, code, nil)
		}))
		c := NewClient(srv.URL, "tok")
		_, err := c.Me(context.Background())
		srv.Close()
		if !errors.Is(err, ErrSessionInvalid) {
			t.Fatalf("code %d: err = %v", code, err)
		}
		var be *BusinessError
		if !errors.As(err, &be) || be.Code != code {
			t.Fatalf("code %d: err = %#v", code, err)
		}
	}
}

func TestHTTP401And403MapToSessionInvalid(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
		}))
		c := NewClient(srv.URL, "tok")
		_, err := c.Me(context.Background())
		srv.Close()
		if !errors.Is(err, ErrSessionInvalid) {
			t.Fatalf("HTTP %d: err = %v", status, err)
		}
	}
}

func TestMaintenanceHTTP601(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(MaintenanceHTTPStatus)
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "tok")
	_, err := c.Me(context.Background())
	if !errors.Is(err, ErrMaintenance) {
		t.Fatalf("err = %v, quiero ErrMaintenance", err)
	}
}

func TestBusinessErrorNonSession(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeEnvelope(t, w, 40001, nil)
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "tok")
	_, err := c.Me(context.Background())
	var be *BusinessError
	if !errors.As(err, &be) || be.Code != 40001 {
		t.Fatalf("err = %v", err)
	}
	if errors.Is(err, ErrSessionInvalid) {
		t.Fatal("40001 no es sesión inválida")
	}
}

func TestRenewTokenIfNeededThreshold(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != PathRenewToken {
			t.Errorf("path = %s", r.URL.Path)
		}
		calls++
		writeEnvelope(t, w, 0, map[string]any{"expire_at_ms": 1900000000000})
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "tok")
	now := time.UnixMilli(1800000000000)

	// Quedan 100000 s (< 48 h): renueva.
	renewed, ms, err := c.RenewTokenIfNeeded(context.Background(), now.UnixMilli()+100_000_000, now)
	if err != nil || !renewed || ms != 1900000000000 {
		t.Fatalf("cerca de expirar = (%v,%d,%v), calls=%d", renewed, ms, err, calls)
	}
	if calls != 1 {
		t.Fatalf("calls = %d", calls)
	}
	// Quedan 72 h: no renueva.
	renewed, ms, err = c.RenewTokenIfNeeded(context.Background(), now.UnixMilli()+72*3600*1000, now)
	if err != nil || renewed || calls != 1 {
		t.Fatalf("lejos de expirar = (%v,%d,%v), calls=%d", renewed, ms, err, calls)
	}
	// Sin token nunca renueva.
	c.SetToken("")
	renewed, _, err = c.RenewTokenIfNeeded(context.Background(), 0, now)
	if err != nil || renewed {
		t.Fatalf("sin token = (%v,%v)", renewed, err)
	}
}

func TestLogoutSendsClickNum(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != PathLogout {
			t.Errorf("path = %s", r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		writeEnvelope(t, w, 0, map[string]any{})
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "tok")
	if err := c.Logout(context.Background(), 987); err != nil {
		t.Fatalf("Logout error: %v", err)
	}
	if body["click_num"] != float64(987) {
		t.Fatalf("body = %v", body)
	}
}

func TestLoginSDKBody(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != PathLogin {
			t.Errorf("path = %s", r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		writeEnvelope(t, w, 0, map[string]any{"token": "t", "expire_time": 1700000000})
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "")
	s, err := c.Login(context.Background(), LoginRequest{
		CUID: "c", PUID: "p", ChannelID: 5, UserID: "u", CName: "n",
		AccessToken: "at", Source: "sdk", PlayerID: 7, ServerID: "s", IsDomestic: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if s.Token != "t" || body["source"] != "sdk" || body["cuid"] != "c" || body["is_domestic"] != float64(0) {
		t.Fatalf("login session=%+v body=%v", s, body)
	}
}

func TestQueryPlayer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeEnvelope(t, w, 0, map[string]any{
			"cuid":      "cuid-1",
			"channelId": 3,
			"items":     []map[string]any{{"playerId": 123, "serverId": "srv"}},
		})
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "")
	pq, err := c.QueryPlayer(context.Background(), PlayerQueryRequest{CUID: "cuid-1", AccessToken: "at", CName: "n"})
	if err != nil {
		t.Fatal(err)
	}
	if pq.CUID != "cuid-1" || int64(pq.ChannelID) != 3 || len(pq.Items) != 1 || int64(pq.Items[0].PlayerID) != 123 || pq.Items[0].ServerID != "srv" {
		t.Fatalf("player query = %+v", pq)
	}
}

func TestInvalidEnvelope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`no-json`))
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "tok")
	_, err := c.Me(context.Background())
	if !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("err = %v, quiero ErrInvalidResponse", err)
	}
}

func TestNewClientDefaultsBaseURL(t *testing.T) {
	c := NewClient("", "tok")
	if c.BaseURL != DefaultBaseURL {
		t.Fatalf("BaseURL = %q", c.BaseURL)
	}
	c2 := NewClient("", "tok")
	c2.BaseURL = ""
	_, err := c2.Me(context.Background())
	if !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v, quiero ErrNotConfigured", err)
	}
}
