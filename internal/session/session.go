// Package session centraliza el uso de la sesión guardada (token.json) para
// CLI y escritorio: renovación de token, lectura de user/me, cálculo de rm y
// armado del socket -live. Nunca registra ni imprime secretos.
package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/k4wai1/wuwa-tappo-any/internal/api"
	"github.com/k4wai1/wuwa-tappo-any/internal/config"
)

// ErrNoSession indica que no hay token guardado utilizable.
var ErrNoSession = errors.New("session: no hay sesión guardada; ejecuta login primero")

// LoadOptional lee token.json sin fallar si no existe o está vacío.
func LoadOptional() (config.Session, bool, error) {
	s, err := config.LoadSession()
	if errors.Is(err, os.ErrNotExist) {
		return config.Session{}, false, nil
	}
	if err != nil {
		return config.Session{}, false, err
	}
	if s.InfoToken == "" {
		return s, false, nil
	}
	return s, true, nil
}

// BaseURL devuelve la URL base de la API según la configuración.
func BaseURL(cfg config.Config) string {
	if cfg.APIBaseURL != "" {
		return cfg.APIBaseURL
	}
	return api.DefaultBaseURL
}

// LoadClient carga la sesión obligatoria, crea el cliente API, renueva el token
// si hace falta (persistiendo la nueva expiración) y lee user/me.
func LoadClient(ctx context.Context, cfg config.Config) (config.Session, *api.Client, api.User, error) {
	sess, client, err := LoadTokenClient(ctx, cfg)
	if err != nil {
		return config.Session{}, nil, api.User{}, err
	}
	user, err := client.Me(ctx)
	if err != nil {
		return config.Session{}, nil, api.User{}, err
	}
	return sess, client, user, nil
}

// LoadTokenClient carga la sesión obligatoria y devuelve un cliente listo, sin
// pedir user/me: útil para escrituras (equipar apariencia) donde el usuario ya
// está en memoria y no hace falta otra ida y vuelta a la red.
func LoadTokenClient(ctx context.Context, cfg config.Config) (config.Session, *api.Client, error) {
	sess, ok, err := LoadOptional()
	if err != nil {
		return config.Session{}, nil, err
	}
	if !ok {
		return config.Session{}, nil, ErrNoSession
	}
	client := api.NewClient(BaseURL(cfg), sess.InfoToken)
	renewed, newExpire, err := client.RenewTokenIfNeeded(ctx, sess.ExpireAtMs, time.Now())
	if err != nil {
		return config.Session{}, nil, fmt.Errorf("renew-token: %w", err)
	}
	if renewed {
		sess.ExpireAtMs = newExpire
		sess.LastLoginTime = newExpire
		if err := config.SaveSession(sess); err != nil {
			return config.Session{}, nil, err
		}
	}
	return sess, client, nil
}

// SocketRM elige el valor de `rm` como el cliente original: room_no si hay
// sala; si no, el id entero de user/me (nunca el cuid salvo fallback).
func SocketRM(u api.User) string {
	if u.RoomNo != "" {
		return u.RoomNo
	}
	if u.ID > 0 {
		return strconv.FormatInt(int64(u.ID), 10)
	}
	return u.CUID
}

// Live es una sesión -live lista: cliente API, usuario, socket conectado y
// total autoritativo del servidor.
type Live struct {
	Session     config.Session
	Client      *api.Client
	User        api.User
	Socket      *api.SocketClient
	ServerTotal int64
	RM          string
}

// PrepareLive carga la sesión, lee user/me y conecta el socket Socket.IO con
// el `rm` correcto. Si el socket falla, devuelve el error sin recursos abiertos.
func PrepareLive(ctx context.Context, cfg config.Config) (*Live, error) {
	sess, client, user, err := LoadClient(ctx, cfg)
	if err != nil {
		return nil, err
	}
	rm := SocketRM(user)
	if strings.TrimSpace(rm) == "" {
		return nil, errors.New("session: user/me no devolvió id ni room_no para rm")
	}
	socket := api.NewSocketClient(api.SocketOptions{
		BaseURL: BaseURL(cfg),
		Token:   sess.InfoToken,
		RM:      rm,
	})
	if err := socket.Connect(ctx); err != nil {
		_ = socket.Close()
		return nil, err
	}
	return &Live{
		Session:     sess,
		Client:      client,
		User:        user,
		Socket:      socket,
		ServerTotal: int64(user.TotalClickCount),
		RM:          rm,
	}, nil
}
