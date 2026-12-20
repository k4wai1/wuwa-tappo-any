// Package api es el cliente HTTP puro hacia el backend de Kuro Games según
// docs/protocol.md (Wuwa Tappo 1.0.6 Global). No importa librerías gráficas ni
// de input para poder reutilizarse en Android.
package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultBaseURL es ApiHost confirmado para la región GLOBAL.
	DefaultBaseURL = "https://api-wutheringwaves-wuwatappo.kurogames-global.com"

	// Paths confirmados en docs/protocol.md.
	PathLogin       = "/api/auth/login"
	PathUIDSendCode = "/api/auth/uid-send-code"
	PathUIDLogin    = "/api/auth/uid-login"
	PathPlayerQuery = "/api/auth/player/query"
	PathRenewToken  = "/api/frontend/user/renew-token"
	PathLogout      = "/api/frontend/user/logout"
	PathMe          = "/api/frontend/user/me"
	PathActivityCfg = "/api/common/activity-config"
	PathAtlas       = "/api/common/atlas"
	PathChestsOpen  = "/api/frontend/chests/open"
	PathSocketIO    = "/socket.io"

	// TokenRenewThresholdMs: renovar si quedan menos de 2880 min (48 h).
	TokenRenewThresholdMs = int64(2880 * 60 * 1000)
	// TokenRenewPollInterval: sondeo cada 3600 s (1 h).
	TokenRenewPollInterval = time.Hour

	// MAINTENANCE_HTTP_STATUS observado en el bundle.
	MaintenanceHTTPStatus = 601

	maxResponseBytes = 1 << 20
	clientTimeout    = 10 * time.Second
)

var (
	// ErrNotConfigured indica que falta la URL base del backend.
	ErrNotConfigured = errors.New("api: base URL no configurada")
	// ErrSessionInvalid indica token ausente o rechazado (códigos 10002/10003/10024 o HTTP 401/403).
	ErrSessionInvalid = errors.New("api: sesión inválida")
	// ErrUnauthorized se mantiene como alias de ErrSessionInvalid.
	ErrUnauthorized = ErrSessionInvalid
	// ErrMaintenance indica HTTP 601 (mantenimiento).
	ErrMaintenance = errors.New("api: servidor en mantenimiento")
	// ErrInvalidResponse indica un sobre JSON inválido o sin datos.
	ErrInvalidResponse = errors.New("api: respuesta inválida")
)

// BusinessError representa un sobre con código no exitoso.
type BusinessError struct {
	Code      int
	Message   string
	RequestID string
}

func (e *BusinessError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = "error de negocio"
	}
	if e.RequestID != "" {
		return fmt.Sprintf("api: código %d: %s (request_id=%s)", e.Code, msg, e.RequestID)
	}
	return fmt.Sprintf("api: código %d: %s", e.Code, msg)
}

func (e *BusinessError) Unwrap() error {
	if IsSessionInvalidCode(e.Code) {
		return ErrSessionInvalid
	}
	return nil
}

// IsSuccessCode indica si un código de sobre es de éxito (0 o 200).
func IsSuccessCode(code int) bool { return code == 0 || code == 200 }

// IsSessionInvalidCode indica códigos que invalidan la sesión.
func IsSessionInvalidCode(code int) bool {
	return code == 10002 || code == 10003 || code == 10024
}

// FlexInt64 acepta un entero JSON como número o string numérico.
type FlexInt64 int64

// UnmarshalJSON implementa json.Unmarshaler de forma tolerante.
func (f *FlexInt64) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" || s == "" {
		*f = 0
		return nil
	}
	s = strings.Trim(s, `"`)
	if s == "" {
		*f = 0
		return nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		*f = FlexInt64(n)
		return nil
	}
	if fl, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(fl) && !math.IsInf(fl, 0) {
		*f = FlexInt64(int64(fl))
		return nil
	}
	return fmt.Errorf("valor entero inválido: %q", s)
}

// ParseExpireMs normaliza una expiración epoch en segundos o milisegundos a
// milisegundos. Devuelve 0 si el valor no es positivo.
func ParseExpireMs(v int64) int64 {
	if v <= 0 {
		return 0
	}
	if v < 1_000_000_000_000 {
		return v * 1000
	}
	return v
}

// Session es la respuesta de login/uid-login: `{token, expire_time}`.
type Session struct {
	Token      string    `json:"token"`
	ExpireTime FlexInt64 `json:"expire_time"`
}

// ExpireAtMs devuelve la expiración normalizada en milisegundos.
func (s Session) ExpireAtMs() int64 { return ParseExpireMs(int64(s.ExpireTime)) }

// LoginRequest es el cuerpo de POST /api/auth/login (flujo SDK global).
type LoginRequest struct {
	CUID        string    `json:"cuid"`
	PUID        string    `json:"puid"`
	ChannelID   FlexInt64 `json:"channelId"`
	UserID      string    `json:"userid"`
	CName       string    `json:"cname"`
	AccessToken string    `json:"accessToken"`
	Source      string    `json:"source"`
	PlayerID    FlexInt64 `json:"playerId"`
	ServerID    string    `json:"serverId"`
	IsDomestic  int       `json:"is_domestic"`
}

// PlayerQueryRequest es el cuerpo de POST /api/auth/player/query.
type PlayerQueryRequest struct {
	CUID        string `json:"cuid"`
	IsDomestic  int    `json:"is_domestic"`
	AccessToken string `json:"accessToken"`
	CName       string `json:"cname"`
}

// Player es un personaje/servidor devuelto por player/query.
type Player struct {
	PlayerID   FlexInt64 `json:"playerId"`
	PlayerName string    `json:"playerName,omitempty"`
	ServerID   string    `json:"serverId"`
}

// PlayerQuery es el `data` de player/query.
type PlayerQuery struct {
	CUID      string    `json:"cuid"`
	ChannelID FlexInt64 `json:"channelId"`
	Items     []Player  `json:"items"`
}

// User es el `data` de GET /api/frontend/user/me.
type User struct {
	ID                 FlexInt64       `json:"id"`
	CUID               string          `json:"cuid"`
	PUID               string          `json:"puid,omitempty"`
	PlayerID           FlexInt64       `json:"player_id,omitempty"`
	ServerID           string          `json:"server_id,omitempty"`
	Nickname           string          `json:"nickname"`
	PlayerType         int             `json:"player_type"`
	TotalClickCount    FlexInt64       `json:"total_click_count"`
	TotalClickConsume  FlexInt64       `json:"total_click_consume"`
	RoomNo             string          `json:"room_no"`
	RoleID             json.RawMessage `json:"role_id,omitempty"`
	Character          json.RawMessage `json:"character,omitempty"`
	Accessory          json.RawMessage `json:"accessory,omitempty"`
	Emote              json.RawMessage `json:"emote,omitempty"`
	LeftTreasureChest  FlexInt64       `json:"left_treasure_chest,omitempty"`
	RightTreasureChest FlexInt64       `json:"right_treasure_chest,omitempty"`
}

// LogoutRequest es el cuerpo de POST /api/frontend/user/logout.
type LogoutRequest struct {
	ClickNum int64 `json:"click_num"`
}

// Client es un cliente HTTP sin estado gráfico.
type Client struct {
	BaseURL string
	HTTP    *http.Client

	mu    sync.Mutex
	token string
	cid   string
}

// NewClient crea un cliente. Si baseURL está vacío usa DefaultBaseURL.
func NewClient(baseURL, token string) *Client {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	return &Client{
		BaseURL: baseURL,
		token:   token,
		HTTP:    &http.Client{Timeout: clientTimeout},
	}
}

// SetToken actualiza el infoToken usado en Authorization: Bearer.
func (c *Client) SetToken(token string) {
	c.mu.Lock()
	c.token = token
	c.mu.Unlock()
}

// Token devuelve el token actual.
func (c *Client) Token() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.token
}

// SetCID fija el valor de X-BLM-CID (localStorage KURO_YCK_REQ_CID).
func (c *Client) SetCID(cid string) {
	c.mu.Lock()
	c.cid = cid
	c.mu.Unlock()
}

// CID devuelve el X-BLM-CID actual.
func (c *Client) CID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cid
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: clientTimeout}
}

// Login autentica el flujo SDK (POST /api/auth/login).
func (c *Client) Login(ctx context.Context, req LoginRequest) (Session, error) {
	if req.Source == "" {
		req.Source = "sdk"
	}
	var out Session
	if err := c.do(ctx, http.MethodPost, PathLogin, req, &out, false); err != nil {
		return Session{}, err
	}
	return out, nil
}

func parseNumericParam(name, raw string) (FlexInt64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("api: %s vacío", name)
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("api: %s numérico inválido: %q", name, raw)
	}
	return FlexInt64(n), nil
}

// UIDSendCode pide el código de verificación para un UID (POST /api/auth/uid-send-code).
// El bundle envía playerId como número (Number(uid)).
func (c *Client) UIDSendCode(ctx context.Context, playerID string) error {
	id, err := parseNumericParam("playerId", playerID)
	if err != nil {
		return err
	}
	body := struct {
		PlayerID FlexInt64 `json:"playerId"`
	}{PlayerID: id}
	if err := c.do(ctx, http.MethodPost, PathUIDSendCode, body, nil, false); err != nil {
		return err
	}
	return nil
}

// UIDLogin inicia sesión con UID y código (POST /api/auth/uid-login).
// El bundle envía playerId y code como números.
func (c *Client) UIDLogin(ctx context.Context, playerID, code string) (Session, error) {
	id, err := parseNumericParam("playerId", playerID)
	if err != nil {
		return Session{}, err
	}
	codeNum, err := parseNumericParam("code", code)
	if err != nil {
		return Session{}, err
	}
	body := struct {
		PlayerID FlexInt64 `json:"playerId"`
		Code     FlexInt64 `json:"code"`
	}{PlayerID: id, Code: codeNum}
	var out Session
	if err := c.do(ctx, http.MethodPost, PathUIDLogin, body, &out, false); err != nil {
		return Session{}, err
	}
	return out, nil
}

// QueryPlayer consulta personajes/servidores tras el SDK (POST /api/auth/player/query).
func (c *Client) QueryPlayer(ctx context.Context, req PlayerQueryRequest) (PlayerQuery, error) {
	var out PlayerQuery
	if err := c.do(ctx, http.MethodPost, PathPlayerQuery, req, &out, false); err != nil {
		return PlayerQuery{}, err
	}
	return out, nil
}

// Me obtiene el usuario autenticado (GET /api/frontend/user/me).
func (c *Client) Me(ctx context.Context) (User, error) {
	var out User
	if err := c.do(ctx, http.MethodGet, PathMe, nil, &out, true); err != nil {
		return User{}, err
	}
	return out, nil
}

// RenewToken renueva la expiración del infoToken actual
// (GET /api/frontend/user/renew-token). Devuelve expire_at_ms.
func (c *Client) RenewToken(ctx context.Context) (int64, error) {
	var out struct {
		ExpireAtMs FlexInt64 `json:"expire_at_ms"`
	}
	if err := c.do(ctx, http.MethodGet, PathRenewToken, nil, &out, true); err != nil {
		return 0, err
	}
	ms := int64(out.ExpireAtMs)
	if ms <= 0 {
		return 0, fmt.Errorf("%w: renew-token devolvió expire_at_ms inválido", ErrInvalidResponse)
	}
	return ms, nil
}

// ShouldRenewToken replica shouldRenewToken del bundle: si no hay token no
// renueva; si la expiración es desconocida o quedan menos de 48 h, renueva.
func ShouldRenewToken(hasToken bool, expireAtMs int64, now time.Time) bool {
	if !hasToken {
		return false
	}
	if expireAtMs <= 0 {
		return true
	}
	return expireAtMs-now.UnixMilli() < TokenRenewThresholdMs
}

// RenewTokenIfNeeded renueva el token solo si toca según el umbral de 48 h.
func (c *Client) RenewTokenIfNeeded(ctx context.Context, expireAtMs int64, now time.Time) (renewed bool, newExpireAtMs int64, err error) {
	if !ShouldRenewToken(c.Token() != "", expireAtMs, now) {
		return false, expireAtMs, nil
	}
	ms, err := c.RenewToken(ctx)
	if err != nil {
		return false, expireAtMs, err
	}
	return true, ms, nil
}

// Logout envía el total bruto de clicks antes de cerrar sesión
// (POST /api/frontend/user/logout con `{click_num}`).
func (c *Client) Logout(ctx context.Context, clickNum int64) error {
	if clickNum < 0 {
		return fmt.Errorf("api: click_num no puede ser negativo (%d)", clickNum)
	}
	if err := c.do(ctx, http.MethodPost, PathLogout, LogoutRequest{ClickNum: clickNum}, nil, true); err != nil {
		return err
	}
	return nil
}

// ActivityConfig obtiene la configuración de actividad (GET /api/common/activity-config).
func (c *Client) ActivityConfig(ctx context.Context) (json.RawMessage, error) {
	var out json.RawMessage
	if err := c.do(ctx, http.MethodGet, PathActivityCfg, nil, &out, false); err != nil {
		return nil, err
	}
	return out, nil
}

// envelope es el sobre común `{code,message,request_id,data|result}`.
type envelope struct {
	Code      json.RawMessage `json:"code"`
	Message   string          `json:"message"`
	RequestID string          `json:"request_id"`
	Data      json.RawMessage `json:"data"`
	Result    json.RawMessage `json:"result"`
}

func parseEnvelopeCode(raw json.RawMessage) (int, error) {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0, fmt.Errorf("%w: sobre sin code", ErrInvalidResponse)
	}
	s = strings.Trim(s, `"`)
	if s == "" {
		return 0, fmt.Errorf("%w: sobre sin code", ErrInvalidResponse)
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("%w: code no entero %q", ErrInvalidResponse, s)
	}
	return n, nil
}

func (c *Client) newRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("frid-%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func (c *Client) do(ctx context.Context, method, path string, in, out any, authRequired bool) error {
	if c.BaseURL == "" {
		return ErrNotConfigured
	}
	token := c.Token()
	if authRequired && token == "" {
		return &BusinessError{Code: 10002, Message: "缺少 infoToken"}
	}
	var reader io.Reader
	if in != nil {
		payload, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("api: serializando petición: %w", err)
		}
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return fmt.Errorf("api: creando petición: %w", err)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-BLM-FRID", c.newRequestID())
	req.Header.Set("X-BLM-CID", c.CID())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("api: %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	if reqID := resp.Header.Get("x-request-id"); reqID != "" {
		c.mu.Lock()
		if c.cid == "" {
			c.cid = reqID
		}
		c.mu.Unlock()
	}

	if resp.StatusCode == MaintenanceHTTPStatus {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBytes))
		return ErrMaintenance
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBytes))
		code := 10002
		if resp.StatusCode == http.StatusForbidden {
			code = 10003
		}
		return &BusinessError{Code: code, Message: fmt.Sprintf("HTTP %d", resp.StatusCode)}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return fmt.Errorf("api: leyendo respuesta de %s: %w", path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("api: %s %s: HTTP %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		return fmt.Errorf("%w: JSON inválido en %s: %v", ErrInvalidResponse, path, err)
	}
	code, err := parseEnvelopeCode(env.Code)
	if err != nil {
		return err
	}
	if !IsSuccessCode(code) {
		return &BusinessError{Code: code, Message: env.Message, RequestID: env.RequestID}
	}
	if out == nil {
		return nil
	}
	data := env.Data
	if len(data) == 0 || string(data) == "null" {
		data = env.Result
	}
	if len(data) == 0 || string(data) == "null" {
		return fmt.Errorf("%w: respuesta sin data en %s", ErrInvalidResponse, path)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%w: decodificando data de %s: %v", ErrInvalidResponse, path, err)
	}
	return nil
}
