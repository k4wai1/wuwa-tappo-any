package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

const (
	// OverseasAuthPageURL es la página de login web global de Wuwa Tappo 1.0.6.
	OverseasAuthPageURL = "https://login-wutheringwaves-wuwatappo.kurogames-global.com/login/"
	// OverseasAuthScheme es el esquema que exige la página (invalidScheme si cambia).
	OverseasAuthScheme = "wuwa-buddy"
	// OverseasCallbackPath es la ruta/host esperado en el deep link de callback.
	OverseasCallbackPath = "auth/callback"
	// DefaultWebLoginLang es el idioma por defecto de la página de login.
	DefaultWebLoginLang = "es"
)

var (
	// ErrInvalidWebCallback indica un callback wuwa-buddy:// mal formado o rechazado.
	ErrInvalidWebCallback = errors.New("api: callback de login web inválido")
	// ErrWebStateMismatch indica que el state no coincide o está vacío.
	ErrWebStateMismatch = errors.New("api: state de login web no coincide")
	// ErrNoPlayer indica que player/query no devolvió personajes.
	ErrNoPlayer = errors.New("api: player/query no devolvió personajes")
	// ErrPlayerSelectionRequired indica que hay varios personajes y falta selector.
	ErrPlayerSelectionRequired = errors.New("api: se requiere seleccionar personaje")
)

// GenerateWebLoginState crea un state aleatorio criptográfico para el login web.
func GenerateWebLoginState() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("api: generando state: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// BuildWebLoginURL construye la URL de la página de login con state y scheme=wuwa-buddy.
// Si lang está vacío usa DefaultWebLoginLang.
func BuildWebLoginURL(state, lang string) (string, error) {
	state = strings.TrimSpace(state)
	if state == "" {
		return "", ErrWebStateMismatch
	}
	u, err := url.Parse(OverseasAuthPageURL)
	if err != nil {
		return "", fmt.Errorf("api: URL de login inválida: %w", err)
	}
	if lang == "" {
		lang = DefaultWebLoginLang
	}
	q := u.Query()
	q.Set("state", state)
	q.Set("scheme", OverseasAuthScheme)
	q.Set("lang", lang)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// WebCallback es el resultado limpio de parsear un deep link wuwa-buddy://.
// No debe loguearse: AccessToken es un secreto de sesión SDK.
type WebCallback struct {
	State       string
	AccessToken string
	CUID        string
	PUID        string
	UserID      string
	UserName    string
	Code        string
}

// ParseWebCallback valida el deep link wuwa-buddy://auth/callback y devuelve los
// campos normalizados. Comprueba scheme, ruta/host, state en tiempo constante y
// presencia de access_token (o token) + cuid. Los errores nunca incluyen la URL
// ni tokens.
func ParseWebCallback(rawURL, expectedState string) (WebCallback, error) {
	expectedState = strings.TrimSpace(expectedState)
	if expectedState == "" {
		return WebCallback{}, ErrWebStateMismatch
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return WebCallback{}, ErrInvalidWebCallback
	}
	if !strings.EqualFold(u.Scheme, OverseasAuthScheme) {
		return WebCallback{}, fmt.Errorf("%w: esquema no permitido", ErrInvalidWebCallback)
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	path := strings.TrimRight(u.Path, "/")
	joined := strings.Trim(host+path, "/")
	validPath := joined == OverseasCallbackPath ||
		host == "auth" ||
		path == "/"+OverseasCallbackPath ||
		strings.Contains(joined, OverseasCallbackPath)
	if !validPath {
		return WebCallback{}, fmt.Errorf("%w: ruta de callback no reconocida", ErrInvalidWebCallback)
	}

	q := u.Query()
	state := strings.TrimSpace(q.Get("state"))
	if state == "" {
		return WebCallback{}, ErrWebStateMismatch
	}
	if subtle.ConstantTimeCompare([]byte(state), []byte(expectedState)) != 1 {
		return WebCallback{}, ErrWebStateMismatch
	}

	accessToken := strings.TrimSpace(q.Get("access_token"))
	if accessToken == "" {
		accessToken = strings.TrimSpace(q.Get("token"))
	}
	code := strings.TrimSpace(q.Get("code"))
	if accessToken == "" {
		return WebCallback{}, fmt.Errorf("%w: falta access_token", ErrInvalidWebCallback)
	}
	cuid := strings.TrimSpace(q.Get("cuid"))
	if cuid == "" {
		return WebCallback{}, fmt.Errorf("%w: falta cuid", ErrInvalidWebCallback)
	}
	puid := strings.TrimSpace(q.Get("puid"))
	if puid == "" {
		puid = cuid
	}
	userID := strings.TrimSpace(q.Get("userId"))
	if userID == "" {
		userID = strings.TrimSpace(q.Get("user_id"))
	}
	if userID == "" {
		userID = cuid
	}
	userName := strings.TrimSpace(q.Get("userName"))
	if userName == "" {
		userName = strings.TrimSpace(q.Get("user_name"))
	}
	return WebCallback{
		State:       state,
		AccessToken: accessToken,
		CUID:        cuid,
		PUID:        puid,
		UserID:      userID,
		UserName:    userName,
		Code:        code,
	}, nil
}

// QueryWebPlayers llama a POST /api/auth/player/query para el flujo web global
// (is_domestic: 0) usando el access_token del callback.
func (c *Client) QueryWebPlayers(ctx context.Context, cb WebCallback) (PlayerQuery, error) {
	if cb.CUID == "" || cb.AccessToken == "" {
		return PlayerQuery{}, ErrInvalidWebCallback
	}
	return c.QueryPlayer(ctx, PlayerQueryRequest{
		CUID:        cb.CUID,
		IsDomestic:  0,
		AccessToken: cb.AccessToken,
		CName:       cb.UserName,
	})
}

// ExchangeWebLogin completa POST /api/auth/login con el personaje elegido y el
// access_token del callback (source "sdk", is_domestic 0).
func (c *Client) ExchangeWebLogin(ctx context.Context, cb WebCallback, pq PlayerQuery, player Player) (Session, error) {
	if cb.CUID == "" || cb.AccessToken == "" {
		return Session{}, ErrInvalidWebCallback
	}
	puid := cb.PUID
	if puid == "" {
		puid = cb.CUID
	}
	userID := cb.UserID
	if userID == "" {
		userID = cb.CUID
	}
	serverID := player.ServerID
	if serverID == "" {
		for _, it := range pq.Items {
			if it.PlayerID == player.PlayerID {
				serverID = it.ServerID
				break
			}
		}
	}
	if serverID == "" {
		serverID = "0"
	}
	return c.Login(ctx, LoginRequest{
		CUID:        cb.CUID,
		PUID:        puid,
		ChannelID:   pq.ChannelID,
		UserID:      userID,
		CName:       cb.UserName,
		AccessToken: cb.AccessToken,
		Source:      "sdk",
		PlayerID:    player.PlayerID,
		ServerID:    serverID,
		IsDomestic:  0,
	})
}

// SelectWebPlayer elige el personaje: si hay uno solo lo devuelve directamente;
// si hay varios exige selectFn y la usa. selectFn no se llama si solo hay uno.
func SelectWebPlayer(pq PlayerQuery, selectFn func([]Player) (Player, error)) (Player, error) {
	if len(pq.Items) == 0 {
		return Player{}, ErrNoPlayer
	}
	if len(pq.Items) == 1 {
		return pq.Items[0], nil
	}
	if selectFn == nil {
		return Player{}, ErrPlayerSelectionRequired
	}
	p, err := selectFn(pq.Items)
	if err != nil {
		return Player{}, err
	}
	return p, nil
}

// LoginWithWebCallback encadena player/query (is_domestic 0) → login (sdk).
func (c *Client) LoginWithWebCallback(ctx context.Context, cb WebCallback, selectFn func([]Player) (Player, error)) (Session, error) {
	pq, err := c.QueryWebPlayers(ctx, cb)
	if err != nil {
		return Session{}, err
	}
	player, err := SelectWebPlayer(pq, selectFn)
	if err != nil {
		return Session{}, err
	}
	return c.ExchangeWebLogin(ctx, cb, pq, player)
}
