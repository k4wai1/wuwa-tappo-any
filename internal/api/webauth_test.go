package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestGenerateWebLoginStateAndURL(t *testing.T) {
	s1, err := GenerateWebLoginState()
	if err != nil {
		t.Fatal(err)
	}
	s2, err := GenerateWebLoginState()
	if err != nil {
		t.Fatal(err)
	}
	if len(s1) < 16 || s1 == s2 {
		t.Fatalf("states no aleatorios: %q %q", s1, s2)
	}
	raw, err := BuildWebLoginURL(s1, "")
	if err != nil {
		t.Fatalf("BuildWebLoginURL error: %v", err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "https" || u.Host != "login-wutheringwaves-wuwatappo.kurogames-global.com" || u.Path != "/login/" {
		t.Fatalf("URL base inesperada: %s", raw)
	}
	q := u.Query()
	if q.Get("state") != s1 || q.Get("scheme") != OverseasAuthScheme || q.Get("lang") != DefaultWebLoginLang {
		t.Fatalf("query inesperada: %s", u.RawQuery)
	}
	if _, err := BuildWebLoginURL("  ", "en"); !errors.Is(err, ErrWebStateMismatch) {
		t.Fatalf("state vacío err = %v", err)
	}
	rawEsp, err := BuildWebLoginURL("st", "pt")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rawEsp, "lang=pt") || !strings.Contains(rawEsp, "scheme=wuwa-buddy") {
		t.Fatalf("URL lang/pt = %s", rawEsp)
	}
}

func TestParseWebCallbackValid(t *testing.T) {
	raw := "wuwa-buddy://auth/callback?state=abc123&access_token=tok-secret&cuid=cuid-1"
	cb, err := ParseWebCallback(raw, "abc123")
	if err != nil {
		t.Fatalf("ParseWebCallback error: %v", err)
	}
	if cb.State != "abc123" || cb.AccessToken != "tok-secret" || cb.CUID != "cuid-1" {
		t.Fatalf("cb = %+v", cb)
	}
	if cb.PUID != "cuid-1" || cb.UserID != "cuid-1" {
		t.Fatalf("defaults = %+v", cb)
	}

	raw2 := "wuwa-buddy://auth/callback/?state=s2&token=t2&cuid=c2&puid=p2&user_id=u2&user_name=n2&code=999"
	cb2, err := ParseWebCallback(raw2, "s2")
	if err != nil {
		t.Fatalf("ParseWebCallback token err: %v", err)
	}
	if cb2.AccessToken != "t2" || cb2.CUID != "c2" || cb2.PUID != "p2" || cb2.UserID != "u2" || cb2.UserName != "n2" || cb2.Code != "999" {
		t.Fatalf("cb2 = %+v", cb2)
	}

	raw3 := "wuwa-buddy:///auth/callback?state=s3&access_token=t3&cuid=c3&userId=u3&userName=n3"
	cb3, err := ParseWebCallback(raw3, "s3")
	if err != nil {
		t.Fatalf("ParseWebCallback triple slash err: %v", err)
	}
	if cb3.UserID != "u3" || cb3.UserName != "n3" {
		t.Fatalf("cb3 = %+v", cb3)
	}
}

func TestParseWebCallbackRejects(t *testing.T) {
	cases := []struct {
		name  string
		raw   string
		state string
		want  error
	}{
		{"esquema propio", "wuwa-tappo-any://auth/callback?state=s&access_token=t&cuid=c", "s", ErrInvalidWebCallback},
		{"esquema http", "https://auth/callback?state=s&access_token=t&cuid=c", "s", ErrInvalidWebCallback},
		{"ruta mala", "wuwa-buddy://evil/path?state=s&access_token=t&cuid=c", "s", ErrInvalidWebCallback},
		{"state vacio", "wuwa-buddy://auth/callback?access_token=t&cuid=c", "s", ErrWebStateMismatch},
		{"state incorrecto", "wuwa-buddy://auth/callback?state=otro&access_token=t&cuid=c", "s", ErrWebStateMismatch},
		{"expected vacio", "wuwa-buddy://auth/callback?state=s&access_token=t&cuid=c", "", ErrWebStateMismatch},
		{"sin access_token", "wuwa-buddy://auth/callback?state=s&cuid=c", "s", ErrInvalidWebCallback},
		{"solo code", "wuwa-buddy://auth/callback?state=s&code=123&cuid=c", "s", ErrInvalidWebCallback},
		{"sin cuid", "wuwa-buddy://auth/callback?state=s&access_token=t", "s", ErrInvalidWebCallback},
		{"url invalida", "://%%%", "s", ErrInvalidWebCallback},
	}
	for _, tc := range cases {
		_, err := ParseWebCallback(tc.raw, tc.state)
		if !errors.Is(err, tc.want) {
			t.Fatalf("%s: err = %v, quiero %v", tc.name, err, tc.want)
		}
		if strings.Contains(err.Error(), "tok-secret") || strings.Contains(err.Error(), "access_token=t") {
			t.Fatalf("%s: error filtra token: %v", tc.name, err)
		}
	}
	_, err := ParseWebCallback("wuwa-buddy://auth/callback?state=s&access_token=super-secret-token&cuid=c", "otro")
	if err == nil || strings.Contains(err.Error(), "super-secret-token") {
		t.Fatalf("error no seguro: %v", err)
	}
}

func TestSelectWebPlayer(t *testing.T) {
	empty := PlayerQuery{}
	if _, err := SelectWebPlayer(empty, nil); !errors.Is(err, ErrNoPlayer) {
		t.Fatalf("empty err = %v", err)
	}
	one := PlayerQuery{Items: []Player{{PlayerID: 1, ServerID: "s1"}}}
	called := false
	p, err := SelectWebPlayer(one, func([]Player) (Player, error) { called = true; return Player{}, nil })
	if err != nil || p.PlayerID != 1 || called {
		t.Fatalf("one = (%+v,%v) called=%v", p, err, called)
	}
	two := PlayerQuery{Items: []Player{{PlayerID: 1, ServerID: "s1"}, {PlayerID: 2, ServerID: "s2"}}}
	if _, err := SelectWebPlayer(two, nil); !errors.Is(err, ErrPlayerSelectionRequired) {
		t.Fatalf("two nil err = %v", err)
	}
	p, err = SelectWebPlayer(two, func(items []Player) (Player, error) { return items[1], nil })
	if err != nil || p.PlayerID != 2 {
		t.Fatalf("two select = (%+v,%v)", p, err)
	}
}

func TestLoginWithWebCallbackFlow(t *testing.T) {
	var queryBody, loginBody map[string]any
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case PathPlayerQuery:
			_ = json.NewDecoder(r.Body).Decode(&queryBody)
			writeEnvelope(t, w, 0, map[string]any{
				"cuid":      "cuid-1",
				"channelId": 173,
				"items": []map[string]any{
					{"playerId": 111, "serverId": "srv-a", "playerName": "A"},
					{"playerId": 222, "serverId": "srv-b", "playerName": "B"},
				},
			})
		case PathLogin:
			_ = json.NewDecoder(r.Body).Decode(&loginBody)
			writeEnvelope(t, w, 0, map[string]any{"token": "info-tok", "expire_time": 1900000000})
		default:
			t.Errorf("path inesperado: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	cb := WebCallback{State: "st", AccessToken: "sdk-token", CUID: "cuid-1", PUID: "puid-1", UserID: "user-1", UserName: "nick"}
	c := NewClient(srv.URL, "")
	sess, err := c.LoginWithWebCallback(context.Background(), cb, func(items []Player) (Player, error) {
		if len(items) != 2 {
			t.Fatalf("items = %+v", items)
		}
		return items[0], nil
	})
	if err != nil {
		t.Fatalf("LoginWithWebCallback error: %v", err)
	}
	if sess.Token != "info-tok" || sess.ExpireAtMs() != 1900000000000 {
		t.Fatalf("session = %+v", sess)
	}
	if len(paths) != 2 || paths[0] != PathPlayerQuery || paths[1] != PathLogin {
		t.Fatalf("orden de llamadas = %v", paths)
	}
	if queryBody["cuid"] != "cuid-1" || queryBody["is_domestic"] != float64(0) || queryBody["accessToken"] != "sdk-token" || queryBody["cname"] != "nick" {
		t.Fatalf("player/query body = %v", queryBody)
	}
	wantLogin := map[string]any{
		"cuid": "cuid-1", "puid": "puid-1", "channelId": float64(173),
		"userid": "user-1", "cname": "nick", "accessToken": "sdk-token",
		"source": "sdk", "playerId": float64(111), "serverId": "srv-a", "is_domestic": float64(0),
	}
	for k, v := range wantLogin {
		if loginBody[k] != v {
			t.Fatalf("login body[%q] = %v, quiero %v (body=%v)", k, loginBody[k], v, loginBody)
		}
	}
}

func TestLoginWithWebCallbackSinglePlayerSkipsSelector(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case PathPlayerQuery:
			writeEnvelope(t, w, 0, map[string]any{
				"cuid": "c", "channelId": 7,
				"items": []map[string]any{{"playerId": 42, "serverId": "srv-1"}},
			})
		case PathLogin:
			writeEnvelope(t, w, 0, map[string]any{"token": "tok", "expire_time": 1900000000})
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "")
	cb := WebCallback{AccessToken: "at", CUID: "c"}
	sess, err := c.LoginWithWebCallback(context.Background(), cb, func([]Player) (Player, error) {
		t.Fatal("no debió llamar al selector con un solo personaje")
		return Player{}, nil
	})
	if err != nil || sess.Token != "tok" {
		t.Fatalf("sess=%+v err=%v", sess, err)
	}
}

func TestLoginWithWebCallbackNoPlayers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeEnvelope(t, w, 0, map[string]any{"cuid": "c", "channelId": 1, "items": []any{}})
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "")
	if _, err := c.LoginWithWebCallback(context.Background(), WebCallback{AccessToken: "at", CUID: "c"}, nil); !errors.Is(err, ErrNoPlayer) {
		t.Fatalf("err = %v, quiero ErrNoPlayer", err)
	}
}
