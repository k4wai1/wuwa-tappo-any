package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type pipeConn struct {
	in        <-chan []byte
	out       chan<- []byte
	closed    chan struct{}
	closeOnce sync.Once
}

func (p *pipeConn) ReadMessage() (int, []byte, error) {
	select {
	case m, ok := <-p.in:
		if !ok {
			return 0, nil, io.EOF
		}
		return websocket.TextMessage, m, nil
	case <-p.closed:
		return 0, nil, io.EOF
	}
}

func (p *pipeConn) WriteMessage(_ int, data []byte) error {
	select {
	case <-p.closed:
		return errors.New("conn cerrada")
	case p.out <- append([]byte(nil), data...):
		return nil
	}
}

func (p *pipeConn) Close() error {
	p.closeOnce.Do(func() { close(p.closed) })
	return nil
}

func (p *pipeConn) SetReadDeadline(time.Time) error { return nil }

func newSocketFixture(t *testing.T, baseURL, token, rm string) (*SocketClient, chan []byte, chan []byte, <-chan string) {
	t.Helper()
	c2s := make(chan []byte, 16)
	s2c := make(chan []byte, 16)
	closed := make(chan struct{})
	dialed := make(chan string, 1)
	client := NewSocketClient(SocketOptions{
		BaseURL: baseURL,
		Token:   token,
		RM:      rm,
		Timeout: time.Second,
		Dial: func(_ context.Context, rawURL string, _ http.Header) (wsConn, *http.Response, error) {
			dialed <- rawURL
			return &pipeConn{in: s2c, out: c2s, closed: closed}, nil, nil
		},
	})
	return client, c2s, s2c, dialed
}

func readClientMsg(t *testing.T, c2s <-chan []byte) string {
	t.Helper()
	select {
	case m := <-c2s:
		return string(m)
	case <-time.After(time.Second):
		t.Fatal("timeout esperando mensaje del cliente")
		return ""
	}
}

func TestSocketConnectURLAndReportFlow(t *testing.T) {
	client, c2s, s2c, dialed := newSocketFixture(t, "https://api.example.test", "tok en", "room/1")

	serverDone := make(chan error, 1)
	go func() {
		rawURL := <-dialed
		u, err := url.Parse(rawURL)
		if err != nil {
			serverDone <- err
			return
		}
		if u.Scheme != "wss" || u.Host != "api.example.test" || u.Path != "/socket.io/" {
			serverDone <- errors.New("URL inesperada: " + rawURL)
			return
		}
		if u.Query().Get("EIO") != "4" || u.Query().Get("transport") != "websocket" || u.Query().Get("token") != "tok en" || u.Query().Get("rm") != "room/1" {
			serverDone <- errors.New("query inesperada: " + u.RawQuery)
			return
		}
		s2c <- []byte(`0{"sid":"sid-1","pingInterval":25000,"pingTimeout":20000}`)
		if msg := readClientMsg(t, c2s); msg != "40" {
			serverDone <- errors.New("esperaba connect 40, recibí " + msg)
			return
		}
		s2c <- []byte(`40{"sid":"sid-1"}`)
		// Ping de Engine.IO.
		s2c <- []byte("2")
		for {
			msg := readClientMsg(t, c2s)
			if msg == "3" {
				break
			}
		}
		msg := readClientMsg(t, c2s)
		if !strings.HasPrefix(msg, "42") || !strings.Contains(msg, `["cr",{"num":42}]`) {
			serverDone <- errors.New("evento cr inesperado: " + msg)
			return
		}
		idEnd := strings.Index(msg, "[")
		id := msg[2:idEnd]
		if _, err := strconv.Atoi(id); err != nil {
			serverDone <- errors.New("ack id inválido: " + id)
			return
		}
		s2c <- []byte(`43` + id + `[{"c":0,"message":"ok","request_id":"r1"}]`)
		serverDone <- nil
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := client.Connect(ctx); err != nil {
		t.Fatalf("Connect error: %v", err)
	}
	code, err := client.ReportClicks(ctx, 42)
	if err != nil {
		t.Fatalf("ReportClicks error: %v", err)
	}
	if code != 0 {
		t.Fatalf("code = %d, quiero 0", code)
	}
	if err := <-serverDone; err != nil {
		t.Fatal(err)
	}
	_ = client.Close()
}

func TestSocketAck200AndRejectedCode(t *testing.T) {
	client, c2s, s2c, _ := newSocketFixture(t, "http://api.example.test", "tok", "")
	go func() {
		s2c <- []byte(`0{"sid":"s"}`)
		readClientMsg(t, c2s)
		s2c <- []byte(`40{"sid":"s"}`)
		for i := 0; i < 2; i++ {
			msg := readClientMsg(t, c2s)
			id := msg[2:strings.Index(msg, "[")]
			if i == 0 {
				s2c <- []byte(`43` + id + `[{"c":200}]`)
			} else {
				s2c <- []byte(`43` + id + `[{"c":10002,"message":"sesión"}]`)
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if code, err := client.ReportClicks(ctx, 10); err != nil || code != 200 {
		t.Fatalf("primer ack = (%d,%v)", code, err)
	}
	if code, err := client.ReportClicks(ctx, 11); err != nil || code != 10002 {
		t.Fatalf("segundo ack = (%d,%v)", code, err)
	}
	_ = client.Close()
}

func TestSocketConnectError(t *testing.T) {
	client, c2s, s2c, _ := newSocketFixture(t, "https://api.example.test", "tok", "")
	go func() {
		s2c <- []byte(`0{"sid":"s"}`)
		readClientMsg(t, c2s)
		s2c <- []byte(`44{"message":"unauthorized"}`)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := client.Connect(ctx)
	if err == nil || !strings.Contains(err.Error(), "unauthorized") {
		t.Fatalf("err = %v", err)
	}
	_ = client.Close()
}

func TestSocketAckMissingCode(t *testing.T) {
	client, c2s, s2c, _ := newSocketFixture(t, "https://api.example.test", "tok", "")
	go func() {
		s2c <- []byte(`0{"sid":"s"}`)
		readClientMsg(t, c2s)
		s2c <- []byte(`40{"sid":"s"}`)
		msg := readClientMsg(t, c2s)
		id := msg[2:strings.Index(msg, "[")]
		s2c <- []byte(`43` + id + `[{"message":"sin c"}]`)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := client.ReportClicks(ctx, 1); !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("err = %v, quiero ErrInvalidResponse", err)
	}
	_ = client.Close()
}

func TestSocketCloseDuringReport(t *testing.T) {
	client, c2s, s2c, _ := newSocketFixture(t, "https://api.example.test", "tok", "")
	go func() {
		s2c <- []byte(`0{"sid":"s"}`)
		readClientMsg(t, c2s)
		s2c <- []byte(`40{"sid":"s"}`)
		readClientMsg(t, c2s)
		close(s2c)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := client.ReportClicks(ctx, 1); err == nil {
		t.Fatal("ReportClicks debió fallar al cerrarse el socket")
	}
	_ = client.Close()
}

func TestSocketNegativeNumRejected(t *testing.T) {
	client := NewSocketClient(SocketOptions{BaseURL: "https://api.example.test"})
	if _, err := client.ReportClicks(context.Background(), -1); err == nil {
		t.Fatal("num negativo debió rechazarse")
	}
}

func TestSocketEndpointURL(t *testing.T) {
	c := NewSocketClient(SocketOptions{BaseURL: "http://127.0.0.1:9000", Token: "a b", RM: "r"})
	got, err := c.endpointURL()
	if err != nil {
		t.Fatal(err)
	}
	want := "ws://127.0.0.1:9000/socket.io/?EIO=4&rm=r&token=a+b&transport=websocket"
	if got != want {
		t.Fatalf("URL = %q, quiero %q", got, want)
	}
}
