package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// ClickAck es el ACK del evento `cr` ({c, message, request_id}).
type ClickAck struct {
	C         *FlexInt64 `json:"c"`
	Message   string     `json:"message"`
	RequestID string     `json:"request_id"`
}

// Code devuelve el código del ACK o error si falta.
func (a ClickAck) Code() (int, error) {
	if a.C == nil {
		return 0, fmt.Errorf("%w: ACK sin campo c", ErrInvalidResponse)
	}
	return int(*a.C), nil
}

// SocketOptions configura el cliente Socket.IO mínimo para el evento `cr`.
type SocketOptions struct {
	BaseURL string
	Path    string
	Token   string
	RM      string
	Timeout time.Duration
	// Dial permite inyectar una conexión falsa en tests. Si es nil se usa
	// gorilla/websocket.
	Dial func(ctx context.Context, rawURL string, header http.Header) (wsConn, *http.Response, error)
}

type wsConn interface {
	ReadMessage() (messageType int, p []byte, err error)
	WriteMessage(messageType int, data []byte) error
	Close() error
	SetReadDeadline(t time.Time) error
}

type ackResult struct {
	ack ClickAck
	err error
}

type wsSession struct {
	conn      wsConn
	mu        sync.Mutex
	writeMu   sync.Mutex
	nextID    uint64
	pending   map[uint64]chan ackResult
	onOpen    sync.Once
	connected chan struct{}
	closed    chan struct{}
	closeOnce sync.Once
	err       error
}

func newWSSession(conn wsConn) *wsSession {
	return &wsSession{
		conn:      conn,
		pending:   make(map[uint64]chan ackResult),
		connected: make(chan struct{}),
		closed:    make(chan struct{}),
	}
}

func (s *wsSession) nextAckID() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	return s.nextID
}

func (s *wsSession) writeText(payload string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.conn.WriteMessage(websocket.TextMessage, []byte(payload))
}

func (s *wsSession) close(err error) {
	s.closeOnce.Do(func() {
		if err == nil {
			err = io.EOF
		}
		s.mu.Lock()
		s.err = err
		for id, ch := range s.pending {
			select {
			case ch <- ackResult{err: err}:
			default:
			}
			delete(s.pending, id)
		}
		s.mu.Unlock()
		_ = s.conn.Close()
		close(s.closed)
	})
}

func (s *wsSession) closeErr() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	return io.EOF
}

func (s *wsSession) readLoop() {
	for {
		_, data, err := s.conn.ReadMessage()
		if err != nil {
			s.close(err)
			return
		}
		for _, packet := range strings.Split(string(data), "\x1e") {
			if packet == "" {
				continue
			}
			if err := s.handlePacket(packet); err != nil {
				s.close(err)
				return
			}
		}
	}
}

func (s *wsSession) handlePacket(packet string) error {
	switch packet[0] {
	case '0': // Engine.IO OPEN -> conectar namespace por defecto
		return s.writeText("40")
	case '1': // Engine.IO CLOSE
		return io.EOF
	case '2': // Engine.IO PING -> PONG
		return s.writeText("3")
	case '3': // Engine.IO PONG
		return nil
	case '4': // Engine.IO MESSAGE -> Socket.IO packet
		return s.handleSocketIO(packet[1:])
	default:
		return nil
	}
}

func (s *wsSession) handleSocketIO(pkt string) error {
	if pkt == "" {
		return nil
	}
	typ := pkt[0]
	rest := pkt[1:]
	if strings.HasPrefix(rest, "/") {
		if idx := strings.IndexByte(rest, ','); idx >= 0 {
			rest = rest[idx+1:]
		}
	}
	switch typ {
	case '0': // CONNECT ack
		s.onOpen.Do(func() { close(s.connected) })
		return nil
	case '1': // DISCONNECT
		return io.EOF
	case '2': // EVENT del servidor (no usado por el contador)
		return nil
	case '3': // ACK
		id, payload, err := splitAckID(rest)
		if err != nil {
			return err
		}
		ack, err := parseAckPayload(payload)
		if err != nil {
			return err
		}
		s.mu.Lock()
		ch := s.pending[id]
		delete(s.pending, id)
		s.mu.Unlock()
		if ch != nil {
			ch <- ackResult{ack: ack}
		}
		return nil
	case '4': // CONNECT_ERROR
		var body struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal([]byte(rest), &body)
		if body.Message == "" {
			body.Message = "socket.io connect error"
		}
		return fmt.Errorf("api: socket.io: %s", body.Message)
	default:
		return nil
	}
}

func splitAckID(rest string) (uint64, string, error) {
	i := 0
	for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0, "", fmt.Errorf("%w: ACK sin id", ErrInvalidResponse)
	}
	id, err := strconv.ParseUint(rest[:i], 10, 64)
	if err != nil {
		return 0, "", fmt.Errorf("%w: id de ACK inválido", ErrInvalidResponse)
	}
	return id, rest[i:], nil
}

func parseAckPayload(payload string) (ClickAck, error) {
	payload = strings.TrimSpace(payload)
	var ack ClickAck
	if strings.HasPrefix(payload, "[") {
		var args []json.RawMessage
		if err := json.Unmarshal([]byte(payload), &args); err != nil {
			return ClickAck{}, fmt.Errorf("%w: ACK JSON inválido: %v", ErrInvalidResponse, err)
		}
		if len(args) == 0 {
			return ClickAck{}, fmt.Errorf("%w: ACK vacío", ErrInvalidResponse)
		}
		if err := json.Unmarshal(args[0], &ack); err != nil {
			return ClickAck{}, fmt.Errorf("%w: ACK inválido: %v", ErrInvalidResponse, err)
		}
		return ack, nil
	}
	if err := json.Unmarshal([]byte(payload), &ack); err != nil {
		return ClickAck{}, fmt.Errorf("%w: ACK inválido: %v", ErrInvalidResponse, err)
	}
	return ack, nil
}

// SocketClient mantiene la conexión Socket.IO (/socket.io, websocket) y emite
// `cr` con el total absoluto en `num`, esperando el ACK `{c: code}`.
type SocketClient struct {
	opts SocketOptions

	connectMu sync.Mutex
	mu        sync.Mutex
	session   *wsSession
}

// NewSocketClient crea un cliente Socket.IO sin conectar.
func NewSocketClient(opts SocketOptions) *SocketClient {
	if strings.TrimSpace(opts.BaseURL) == "" {
		opts.BaseURL = DefaultBaseURL
	}
	if opts.Path == "" {
		opts.Path = PathSocketIO
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 10 * time.Second
	}
	if opts.Dial == nil {
		opts.Dial = defaultWSDial
	}
	return &SocketClient{opts: opts}
}

func defaultWSDial(ctx context.Context, rawURL string, header http.Header) (wsConn, *http.Response, error) {
	d := websocket.Dialer{
		HandshakeTimeout: 10 * time.Second,
		Proxy:            http.ProxyFromEnvironment,
	}
	conn, resp, err := d.DialContext(ctx, rawURL, header)
	if err != nil {
		return nil, resp, err
	}
	return conn, resp, nil
}

func (c *SocketClient) endpointURL() (string, error) {
	base := strings.TrimRight(strings.TrimSpace(c.opts.BaseURL), "/")
	switch {
	case strings.HasPrefix(base, "https://"):
		base = "wss://" + strings.TrimPrefix(base, "https://")
	case strings.HasPrefix(base, "http://"):
		base = "ws://" + strings.TrimPrefix(base, "http://")
	case strings.HasPrefix(base, "ws://"), strings.HasPrefix(base, "wss://"):
	case base == "":
		base = "wss://" + strings.TrimPrefix(DefaultBaseURL, "https://")
	default:
		return "", fmt.Errorf("api: esquema de socket no soportado: %q", c.opts.BaseURL)
	}
	u, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("api: URL de socket inválida: %w", err)
	}
	path := c.opts.Path
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	u.Path = strings.TrimRight(u.Path, "/") + path + "/"
	q := u.Query()
	q.Set("EIO", "4")
	q.Set("transport", "websocket")
	if c.opts.Token != "" {
		q.Set("token", c.opts.Token)
	}
	if c.opts.RM != "" {
		q.Set("rm", c.opts.RM)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// Connect abre la conexión y espera el CONNECT del namespace por defecto.
func (c *SocketClient) Connect(ctx context.Context) error {
	c.connectMu.Lock()
	defer c.connectMu.Unlock()

	c.mu.Lock()
	if s := c.session; s != nil {
		select {
		case <-s.closed:
			c.session = nil
		default:
			select {
			case <-s.connected:
				c.mu.Unlock()
				return nil
			default:
			}
		}
	}
	c.mu.Unlock()

	rawURL, err := c.endpointURL()
	if err != nil {
		return err
	}
	dialCtx, cancel := context.WithTimeout(ctx, c.opts.Timeout)
	defer cancel()
	conn, resp, err := c.opts.Dial(dialCtx, rawURL, http.Header{})
	if err != nil {
		if resp != nil {
			return fmt.Errorf("api: conectando socket (HTTP %d): %w", resp.StatusCode, err)
		}
		return fmt.Errorf("api: conectando socket: %w", err)
	}
	s := newWSSession(conn)
	c.mu.Lock()
	c.session = s
	c.mu.Unlock()
	go s.readLoop()

	select {
	case <-s.connected:
		return nil
	case <-s.closed:
		return fmt.Errorf("api: socket cerrado durante handshake: %w", s.closeErr())
	case <-ctx.Done():
		s.close(ctx.Err())
		return ctx.Err()
	case <-time.After(c.opts.Timeout):
		err := fmt.Errorf("api: timeout conectando socket")
		s.close(err)
		return err
	}
}

// ReportClicks emite `cr` con `{num}` absoluto y devuelve el código del ACK.
func (c *SocketClient) ReportClicks(ctx context.Context, num int64) (int, error) {
	if num < 0 {
		return 0, fmt.Errorf("api: num no puede ser negativo (%d)", num)
	}
	if err := c.Connect(ctx); err != nil {
		return 0, err
	}
	c.mu.Lock()
	s := c.session
	c.mu.Unlock()
	if s == nil {
		return 0, errors.New("api: socket no conectado")
	}
	id := s.nextAckID()
	ch := make(chan ackResult, 1)
	s.mu.Lock()
	closed := false
	select {
	case <-s.closed:
		closed = true
	default:
		s.pending[id] = ch
	}
	s.mu.Unlock()
	if closed {
		return 0, s.closeErr()
	}

	payload := fmt.Sprintf(`42%d["cr",{"num":%d}]`, id, num)
	if err := s.writeText(payload); err != nil {
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
		s.close(err)
		return 0, fmt.Errorf("api: enviando cr: %w", err)
	}

	select {
	case res := <-ch:
		if res.err != nil {
			return 0, res.err
		}
		return res.ack.Code()
	case <-s.closed:
		return 0, s.closeErr()
	case <-ctx.Done():
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
		return 0, ctx.Err()
	}
}

// Report implementa core.Syncer.
func (c *SocketClient) Report(ctx context.Context, num int64) (int, error) {
	return c.ReportClicks(ctx, num)
}

// Close cierra la conexión activa, si existe.
func (c *SocketClient) Close() error {
	c.mu.Lock()
	s := c.session
	c.session = nil
	c.mu.Unlock()
	if s == nil {
		return nil
	}
	s.close(io.EOF)
	return nil
}
