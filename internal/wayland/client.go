//go:build linux

package wayland

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

const (
	displayID    uint32 = 1
	pointerCap   uint32 = 1
	maxShmBytes         = 128 << 20
	eventBacklog        = 256
)

// Layer y Anchor replican los enums de zwlr_layer_shell_v1.
type Layer uint32

const (
	LayerBackground Layer = 0
	LayerBottom     Layer = 1
	LayerTop        Layer = 2
	LayerOverlay    Layer = 3
)

// Anchor bits de zwlr_layer_surface_v1.set_anchor.
type Anchor uint32

const (
	AnchorTop    Anchor = 1
	AnchorBottom Anchor = 2
	AnchorLeft   Anchor = 4
	AnchorRight  Anchor = 8
)

// ParseAnchor convierte "bottom-right", "bottom-left", "top-right" o
// "top-left" en bits de anclaje.
func ParseAnchor(name string) (Anchor, error) {
	switch name {
	case "bottom-right", "":
		return AnchorBottom | AnchorRight, nil
	case "bottom-left":
		return AnchorBottom | AnchorLeft, nil
	case "top-right":
		return AnchorTop | AnchorRight, nil
	case "top-left":
		return AnchorTop | AnchorLeft, nil
	default:
		return 0, fmt.Errorf("wayland: anclaje no soportado %q", name)
	}
}

// ParseLayer convierte "background", "bottom", "top" u "overlay".
func ParseLayer(name string) (Layer, error) {
	switch name {
	case "background":
		return LayerBackground, nil
	case "bottom":
		return LayerBottom, nil
	case "top", "":
		return LayerTop, nil
	case "overlay":
		return LayerOverlay, nil
	default:
		return 0, fmt.Errorf("wayland: capa no soportada %q", name)
	}
}

// EventType identifica eventos de alto nivel del cliente.
type EventType int

const (
	EventFrame EventType = iota
	EventBufferRelease
	EventPointerEnter
	EventPointerLeave
	EventPointerMotion
	EventPointerButton
	EventPointerAxis
	EventConfigure
	EventLayerClosed
	EventError
)

// Event es un evento entregado al bucle principal de la app.
type Event struct {
	Type     EventType
	TimeMs   uint32
	Serial   uint32
	X, Y     float64
	Button   uint32
	State    uint32
	Axis     uint32
	Value    float64
	Width    int32
	Height   int32
	Message  string
	Callback uint32
}

// OverlayConfig configura la capa y el tamaño inicial en píxeles de buffer.
type OverlayConfig struct {
	Layer        Layer
	Anchor       Anchor
	Width        int32
	Height       int32
	MarginTop    int32
	MarginRight  int32
	MarginBottom int32
	MarginLeft   int32
	InputX       int32
	InputY       int32
	InputW       int32
	InputH       int32
	Namespace    string
}

// Global representa un global anunciado por wl_registry.
type Global struct {
	Name      uint32
	Interface string
	Version   uint32
}

type objKind uint8

const (
	kindRegistry objKind = iota + 1
	kindCompositor
	kindSurface
	kindRegion
	kindCallbackSync
	kindCallbackFrame
	kindShm
	kindShmPool
	kindBuffer
	kindSeat
	kindPointer
	kindLayerShell
	kindLayerSurface
)

type shmRegion struct {
	data    []byte
	buffers []*Buffer
	retired bool
	cleaned bool
}

// Buffer es un wl_buffer respaldado por wl_shm (ARGB8888 premultiplicado).
type Buffer struct {
	id        uint32
	width     int
	height    int
	stride    int
	data      []byte
	region    *shmRegion
	busy      bool
	destroyed bool
}

// Width devuelve el ancho en píxeles del buffer.
func (b *Buffer) Width() int { return b.width }

// Height devuelve el alto en píxeles del buffer.
func (b *Buffer) Height() int { return b.height }

// Stride devuelve el stride en bytes (width*4).
func (b *Buffer) Stride() int { return b.stride }

// Bytes devuelve la memoria mapeada del buffer ([B,G,R,A] premultiplicado).
func (b *Buffer) Bytes() []byte { return b.data }

// Client es un cliente Wayland mínimo para un overlay de capa.
type Client struct {
	conn *net.UnixConn

	writeMu sync.Mutex
	mu      sync.Mutex

	nextID  uint32
	objects map[uint32]objKind
	globals map[uint32]Global
	waiters map[uint32]chan struct{}

	events    chan Event
	done      chan struct{}
	closeOnce sync.Once
	err       error

	registryID     uint32
	compositorID   uint32
	shmID          uint32
	seatID         uint32
	pointerID      uint32
	layerShellID   uint32
	surfaceID      uint32
	layerSurfaceID uint32
	seatCaps       uint32

	bufW, bufH    int
	currentRegion *shmRegion
	regions       map[*shmRegion]bool
	buffers       map[uint32]*Buffer
	framePending  uint32
}

// SocketPath resuelve $XDG_RUNTIME_DIR/$WAYLAND_DISPLAY.
func SocketPath() (string, error) {
	display := os.Getenv("WAYLAND_DISPLAY")
	if display == "" {
		display = "wayland-0"
	}
	if filepath.IsAbs(display) {
		return display, nil
	}
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		return "", errors.New("wayland: XDG_RUNTIME_DIR vacío y WAYLAND_DISPLAY no es absoluto")
	}
	return filepath.Join(runtimeDir, display), nil
}

// Connect abre el socket Wayland por defecto y arranca el lector de eventos.
func Connect() (*Client, error) {
	path, err := SocketPath()
	if err != nil {
		return nil, err
	}
	return ConnectPath(path)
}

// ConnectPath abre un socket Wayland en path.
func ConnectPath(path string) (*Client, error) {
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("wayland: conectando %s: %w", path, err)
	}
	c := &Client{
		conn:    conn,
		nextID:  2,
		objects: make(map[uint32]objKind),
		globals: make(map[uint32]Global),
		waiters: make(map[uint32]chan struct{}),
		events:  make(chan Event, eventBacklog),
		done:    make(chan struct{}),
		regions: make(map[*shmRegion]bool),
		buffers: make(map[uint32]*Buffer),
	}
	go c.readLoop()
	return c, nil
}

// Events devuelve el canal de eventos de alto nivel.
func (c *Client) Events() <-chan Event { return c.events }

// Done se cierra cuando el cliente termina o hay un error fatal.
func (c *Client) Done() <-chan struct{} { return c.done }

// Err devuelve el error fatal, si lo hay.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Close cierra la conexión y libera las asignaciones shm.
func (c *Client) Close() error {
	c.shutdown(nil)
	return nil
}

func (c *Client) shutdown(err error) {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		if err != nil && c.err == nil {
			c.err = err
		}
		unmaps := make([][]byte, 0, len(c.regions))
		for reg := range c.regions {
			if !reg.cleaned {
				reg.cleaned = true
				unmaps = append(unmaps, reg.data)
			}
		}
		c.regions = make(map[*shmRegion]bool)
		c.mu.Unlock()
		for _, data := range unmaps {
			_ = syscall.Munmap(data)
		}
		close(c.done)
		_ = c.conn.Close()
	})
}

func (c *Client) emit(ev Event) {
	select {
	case c.events <- ev:
	case <-c.done:
	}
}

func (c *Client) newIDLocked() uint32 {
	id := c.nextID
	c.nextID++
	return id
}

func (c *Client) sendLocked(msg []byte, fd int) error {
	select {
	case <-c.done:
		return errors.New("wayland: cliente cerrado")
	default:
	}
	return c.sendRaw(msg, fd)
}

func (c *Client) sendRaw(msg []byte, fd int) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if fd >= 0 {
		oob := syscall.UnixRights(fd)
		n, oobn, err := c.conn.WriteMsgUnix(msg, oob, nil)
		if err != nil {
			return err
		}
		if oobn != len(oob) {
			return fmt.Errorf("wayland: ancillary parcial (%d de %d)", oobn, len(oob))
		}
		for n < len(msg) {
			m, err := c.conn.Write(msg[n:])
			if err != nil {
				return err
			}
			if m == 0 {
				return errors.New("wayland: escritura corta")
			}
			n += m
		}
		return nil
	}
	for len(msg) > 0 {
		n, err := c.conn.Write(msg)
		if err != nil {
			return err
		}
		if n == 0 {
			return errors.New("wayland: escritura corta")
		}
		msg = msg[n:]
	}
	return nil
}

func (c *Client) sendRequest(objID uint32, opcode uint16, build func(*Builder)) error {
	b := NewRequest(objID, opcode)
	if build != nil {
		build(b)
	}
	return c.sendRaw(b.Bytes(), -1)
}

func (c *Client) sendRequestLocked(objID uint32, opcode uint16, build func(*Builder)) error {
	b := NewRequest(objID, opcode)
	if build != nil {
		build(b)
	}
	return c.sendLocked(b.Bytes(), -1)
}

func (c *Client) readLoop() {
	rbuf := make([]byte, 8192)
	obuf := make([]byte, syscall.CmsgSpace(4*4))
	var pending []byte
	for {
		n, oobn, _, _, err := c.conn.ReadMsgUnix(rbuf, obuf)
		if oobn > 0 {
			closeReceivedFds(obuf[:oobn])
		}
		if n > 0 {
			pending = append(pending, rbuf[:n]...)
			msgs, consumed, derr := DecodeStream(pending)
			if derr != nil {
				c.shutdown(derr)
				return
			}
			for _, m := range msgs {
				if herr := c.handleMessage(m); herr != nil {
					c.shutdown(herr)
					return
				}
			}
			if consumed > 0 {
				copy(pending, pending[consumed:])
				pending = pending[:len(pending)-consumed]
			}
		}
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				c.shutdown(nil)
			} else {
				c.shutdown(fmt.Errorf("wayland: leyendo socket: %w", err))
			}
			return
		}
	}
}

func closeReceivedFds(oob []byte) {
	msgs, err := syscall.ParseSocketControlMessage(oob)
	if err != nil {
		return
	}
	for i := range msgs {
		fds, err := syscall.ParseUnixRights(&msgs[i])
		if err != nil {
			continue
		}
		for _, fd := range fds {
			_ = syscall.Close(fd)
		}
	}
}

func (c *Client) handleMessage(m Message) error {
	if m.ObjectID == displayID {
		switch m.Opcode {
		case 0: // error
			d := NewDecoder(m.Payload)
			objID, _ := d.Uint32()
			code, _ := d.Uint32()
			msg, _ := d.String()
			err := fmt.Errorf("wayland: error del compositor (objeto %d, código %d): %s", objID, code, msg)
			c.emit(Event{Type: EventError, Message: err.Error()})
			return err
		case 1: // delete_id
			return nil
		}
		return nil
	}

	c.mu.Lock()
	kind, known := c.objects[m.ObjectID]
	if !known {
		c.mu.Unlock()
		return nil
	}

	switch kind {
	case kindRegistry:
		if m.Opcode == 0 { // global
			d := NewDecoder(m.Payload)
			name, err := d.Uint32()
			if err != nil {
				c.mu.Unlock()
				return err
			}
			iface, err := d.String()
			if err != nil {
				c.mu.Unlock()
				return err
			}
			version, err := d.Uint32()
			if err != nil {
				c.mu.Unlock()
				return err
			}
			c.globals[name] = Global{Name: name, Interface: iface, Version: version}
		}
		c.mu.Unlock()
		return nil

	case kindShm:
		c.mu.Unlock()
		return nil

	case kindSeat:
		if m.Opcode == 0 {
			d := NewDecoder(m.Payload)
			caps, err := d.Uint32()
			if err == nil {
				c.seatCaps = caps
			}
		}
		c.mu.Unlock()
		return nil

	case kindPointer:
		c.mu.Unlock()
		return c.handlePointer(m)

	case kindCallbackSync:
		if m.Opcode == 0 {
			ch := c.waiters[m.ObjectID]
			delete(c.waiters, m.ObjectID)
			delete(c.objects, m.ObjectID)
			if ch != nil {
				close(ch)
			}
		}
		c.mu.Unlock()
		return nil

	case kindCallbackFrame:
		if m.Opcode == 0 {
			d := NewDecoder(m.Payload)
			data, _ := d.Uint32()
			delete(c.objects, m.ObjectID)
			if c.framePending == m.ObjectID {
				c.framePending = 0
			}
			c.mu.Unlock()
			c.emit(Event{Type: EventFrame, TimeMs: data, Callback: m.ObjectID})
			return nil
		}
		c.mu.Unlock()
		return nil

	case kindBuffer:
		if m.Opcode == 0 { // release
			buf := c.buffers[m.ObjectID]
			freed := false
			if buf != nil && buf.busy {
				buf.busy = false
				freed = true
			}
			var cleanupErr error
			if buf != nil && buf.region != nil && buf.region.retired {
				cleanupErr = c.cleanupRegionLocked(buf.region)
			}
			c.mu.Unlock()
			if freed {
				c.emit(Event{Type: EventBufferRelease})
			}
			return cleanupErr
		}
		c.mu.Unlock()
		return nil

	case kindLayerSurface:
		if m.Opcode == 0 { // configure
			d := NewDecoder(m.Payload)
			serial, _ := d.Uint32()
			w, _ := d.Uint32()
			h, _ := d.Uint32()
			c.mu.Unlock()
			c.emit(Event{Type: EventConfigure, Serial: serial, Width: int32(w), Height: int32(h)})
			return nil
		}
		if m.Opcode == 1 { // closed
			c.mu.Unlock()
			c.emit(Event{Type: EventLayerClosed})
			return nil
		}
		c.mu.Unlock()
		return nil

	default:
		c.mu.Unlock()
		return nil
	}
}

func (c *Client) handlePointer(m Message) error {
	ev := Event{}
	d := NewDecoder(m.Payload)
	switch m.Opcode {
	case 0: // enter
		ev.Type = EventPointerEnter
		ev.Serial, _ = d.Uint32()
		_, _ = d.Uint32() // surface
		ev.X, _ = d.Fixed()
		ev.Y, _ = d.Fixed()
	case 1: // leave
		ev.Type = EventPointerLeave
		ev.Serial, _ = d.Uint32()
		_, _ = d.Uint32()
	case 2: // motion
		ev.Type = EventPointerMotion
		ev.TimeMs, _ = d.Uint32()
		ev.X, _ = d.Fixed()
		ev.Y, _ = d.Fixed()
	case 3: // button
		ev.Type = EventPointerButton
		ev.Serial, _ = d.Uint32()
		ev.TimeMs, _ = d.Uint32()
		ev.Button, _ = d.Uint32()
		ev.State, _ = d.Uint32()
	case 4: // axis
		ev.Type = EventPointerAxis
		ev.TimeMs, _ = d.Uint32()
		ev.Axis, _ = d.Uint32()
		ev.Value, _ = d.Fixed()
	default:
		return nil
	}
	c.emit(ev)
	return nil
}

func (c *Client) roundtrip(ctx context.Context) error {
	c.mu.Lock()
	id := c.newIDLocked()
	c.objects[id] = kindCallbackSync
	ch := make(chan struct{})
	c.waiters[id] = ch
	err := c.sendRequestLocked(displayID, 0, func(b *Builder) { b.Uint32(id) })
	c.mu.Unlock()
	if err != nil {
		return err
	}
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		if e := c.Err(); e != nil {
			return e
		}
		return errors.New("wayland: conexión cerrada durante roundtrip")
	}
}

func (c *Client) findGlobal(iface string) (Global, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, g := range c.globals {
		if g.Interface == iface {
			return g, true
		}
	}
	return Global{}, false
}

func (c *Client) bind(iface string, kind objKind, maxVersion uint32) (uint32, uint32, error) {
	g, ok := c.findGlobal(iface)
	if !ok {
		return 0, 0, fmt.Errorf("wayland: global %s no disponible", iface)
	}
	ver := g.Version
	if maxVersion > 0 && ver > maxVersion {
		ver = maxVersion
	}
	if ver == 0 {
		ver = 1
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	id := c.newIDLocked()
	c.objects[id] = kind
	err := c.sendRequestLocked(c.registryID, 0, func(b *Builder) {
		b.Uint32(g.Name).String(g.Interface).Uint32(ver).Uint32(id)
	})
	if err != nil {
		return 0, 0, err
	}
	return id, ver, nil
}

// ConfigureOverlay conecta globales, crea la capa, hace el commit inicial sin
// buffer, espera el configure y envía ack_configure. Devuelve las dimensiones
// configuradas por el compositor.
func (c *Client) ConfigureOverlay(ctx context.Context, cfg OverlayConfig) (int32, int32, error) {
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0, fmt.Errorf("wayland: tamaño inválido %dx%d", cfg.Width, cfg.Height)
	}
	if cfg.Namespace == "" {
		cfg.Namespace = "wuwa-tappo-any"
	}
	if cfg.InputW <= 0 || cfg.InputH <= 0 {
		cfg.InputX, cfg.InputY = 0, 0
		cfg.InputW, cfg.InputH = cfg.Width, cfg.Height
	}

	// Registro de globales.
	c.mu.Lock()
	regID := c.newIDLocked()
	c.registryID = regID
	c.objects[regID] = kindRegistry
	err := c.sendRequestLocked(displayID, 1, func(b *Builder) { b.Uint32(regID) })
	c.mu.Unlock()
	if err != nil {
		return 0, 0, err
	}
	if err := c.roundtrip(ctx); err != nil {
		return 0, 0, err
	}

	compID, _, err := c.bind("wl_compositor", kindCompositor, 4)
	if err != nil {
		return 0, 0, err
	}
	shmID, _, err := c.bind("wl_shm", kindShm, 1)
	if err != nil {
		return 0, 0, err
	}
	layerID, _, err := c.bind("zwlr_layer_shell_v1", kindLayerShell, 4)
	if err != nil {
		return 0, 0, err
	}
	seatID, _, err := c.bind("wl_seat", kindSeat, 1)
	if err != nil {
		return 0, 0, err
	}
	c.mu.Lock()
	c.compositorID = compID
	c.shmID = shmID
	c.layerShellID = layerID
	c.seatID = seatID
	c.mu.Unlock()
	if err := c.roundtrip(ctx); err != nil {
		return 0, 0, err
	}
	// wl_seat.get_pointer si el seat anuncia puntero.
	c.mu.Lock()
	caps := c.seatCaps
	if caps&pointerCap != 0 {
		ptrID := c.newIDLocked()
		c.pointerID = ptrID
		c.objects[ptrID] = kindPointer
		err = c.sendRequestLocked(seatID, 0, func(b *Builder) { b.Uint32(ptrID) })
	}
	c.mu.Unlock()
	if err != nil {
		return 0, 0, err
	}

	// Superficie y región inicial.
	c.mu.Lock()
	surfID := c.newIDLocked()
	c.surfaceID = surfID
	c.objects[surfID] = kindSurface
	if err := c.sendRequestLocked(compID, 0, func(b *Builder) { b.Uint32(surfID) }); err != nil {
		c.mu.Unlock()
		return 0, 0, err
	}
	laySurfID := c.newIDLocked()
	c.layerSurfaceID = laySurfID
	c.objects[laySurfID] = kindLayerSurface
	if err := c.sendRequestLocked(layerID, 0, func(b *Builder) {
		b.Uint32(laySurfID).Object(surfID).Object(0).Uint32(uint32(cfg.Layer)).String(cfg.Namespace)
	}); err != nil {
		c.mu.Unlock()
		return 0, 0, err
	}
	if err := c.sendRequestLocked(laySurfID, 0, func(b *Builder) {
		b.Uint32(uint32(cfg.Width)).Uint32(uint32(cfg.Height))
	}); err != nil {
		c.mu.Unlock()
		return 0, 0, err
	}
	if err := c.sendRequestLocked(laySurfID, 1, func(b *Builder) {
		b.Uint32(uint32(cfg.Anchor))
	}); err != nil {
		c.mu.Unlock()
		return 0, 0, err
	}
	if err := c.sendRequestLocked(laySurfID, 2, func(b *Builder) {
		b.Int32(0)
	}); err != nil {
		c.mu.Unlock()
		return 0, 0, err
	}
	if err := c.sendRequestLocked(laySurfID, 3, func(b *Builder) {
		b.Int32(cfg.MarginTop).Int32(cfg.MarginRight).Int32(cfg.MarginBottom).Int32(cfg.MarginLeft)
	}); err != nil {
		c.mu.Unlock()
		return 0, 0, err
	}
	if err := c.sendRequestLocked(laySurfID, 4, func(b *Builder) {
		b.Uint32(0) // keyboard_interactivity = none
	}); err != nil {
		c.mu.Unlock()
		return 0, 0, err
	}
	if err := c.setInputRegionLocked(cfg.InputX, cfg.InputY, cfg.InputW, cfg.InputH); err != nil {
		c.mu.Unlock()
		return 0, 0, err
	}
	if err := c.sendRequestLocked(surfID, 6, nil); err != nil { // commit inicial sin buffer
		c.mu.Unlock()
		return 0, 0, err
	}
	c.mu.Unlock()

	// Esperar configure durante el setup.
	for {
		select {
		case ev := <-c.events:
			switch ev.Type {
			case EventConfigure:
				if err := c.AckConfigure(ev.Serial); err != nil {
					return 0, 0, err
				}
				w, h := ev.Width, ev.Height
				if w <= 0 {
					w = cfg.Width
				}
				if h <= 0 {
					h = cfg.Height
				}
				return w, h, nil
			case EventError:
				return 0, 0, errors.New(ev.Message)
			case EventLayerClosed:
				return 0, 0, errors.New("wayland: layer surface cerrada durante configuración")
			}
		case <-ctx.Done():
			return 0, 0, ctx.Err()
		case <-c.done:
			if e := c.Err(); e != nil {
				return 0, 0, e
			}
			return 0, 0, errors.New("wayland: conexión cerrada durante configuración")
		}
	}
}

// ResizeOverlay cambia el tamaño lógico de la capa, su anclaje/márgenes y la
// región de entrada, espera el configure del compositor y lo confirma con
// ack_configure. El llamador debe recrear los buffers con EnsureBuffers y
// commitear un frame nuevo después.
func (c *Client) ResizeOverlay(ctx context.Context, width, height int32, anchor Anchor, top, right, bottom, left int32) error {
	if width <= 0 || height <= 0 {
		return fmt.Errorf("wayland: tamaño inválido %dx%d", width, height)
	}
	c.mu.Lock()
	if c.layerSurfaceID == 0 || c.surfaceID == 0 {
		c.mu.Unlock()
		return errors.New("wayland: capa no creada")
	}
	if err := c.sendRequestLocked(c.layerSurfaceID, 0, func(b *Builder) {
		b.Uint32(uint32(width)).Uint32(uint32(height))
	}); err != nil {
		c.mu.Unlock()
		return err
	}
	if err := c.sendRequestLocked(c.layerSurfaceID, 1, func(b *Builder) { b.Uint32(uint32(anchor)) }); err != nil {
		c.mu.Unlock()
		return err
	}
	if err := c.sendRequestLocked(c.layerSurfaceID, 3, func(b *Builder) {
		b.Int32(top).Int32(right).Int32(bottom).Int32(left)
	}); err != nil {
		c.mu.Unlock()
		return err
	}
	if err := c.setInputRegionLocked(0, 0, width, height); err != nil {
		c.mu.Unlock()
		return err
	}
	if err := c.sendRequestLocked(c.surfaceID, 6, nil); err != nil {
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()

	for {
		select {
		case ev := <-c.events:
			switch ev.Type {
			case EventConfigure:
				return c.AckConfigure(ev.Serial)
			case EventError:
				return errors.New(ev.Message)
			case EventLayerClosed:
				return errors.New("wayland: layer surface cerrada durante resize")
			}
		case <-ctx.Done():
			return ctx.Err()
		case <-c.done:
			if e := c.Err(); e != nil {
				return e
			}
			return errors.New("wayland: conexión cerrada durante resize")
		}
	}
}

// AckConfigure responde a un configure de layer surface.
func (c *Client) AckConfigure(serial uint32) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.layerSurfaceID == 0 {
		return errors.New("wayland: layer surface no creada")
	}
	return c.sendRequestLocked(c.layerSurfaceID, 6, func(b *Builder) { b.Uint32(serial) })
}

// SetLayerGeometry actualiza tamaño, anclaje y márgenes de la capa. Debe
// acompañarse de un commit de wl_surface (esta función lo envía).
func (c *Client) SetLayerGeometry(width, height int32, anchor Anchor, top, right, bottom, left int32) error {
	if width <= 0 || height <= 0 {
		return fmt.Errorf("wayland: tamaño inválido %dx%d", width, height)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.layerSurfaceID == 0 || c.surfaceID == 0 {
		return errors.New("wayland: capa no creada")
	}
	if err := c.sendRequestLocked(c.layerSurfaceID, 0, func(b *Builder) {
		b.Uint32(uint32(width)).Uint32(uint32(height))
	}); err != nil {
		return err
	}
	if err := c.sendRequestLocked(c.layerSurfaceID, 1, func(b *Builder) {
		b.Uint32(uint32(anchor))
	}); err != nil {
		return err
	}
	if err := c.sendRequestLocked(c.layerSurfaceID, 3, func(b *Builder) {
		b.Int32(top).Int32(right).Int32(bottom).Int32(left)
	}); err != nil {
		return err
	}
	return c.sendRequestLocked(c.surfaceID, 6, nil)
}

// SetMargins actualiza solo los márgenes de la capa y commitea.
func (c *Client) SetMargins(top, right, bottom, left int32) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.layerSurfaceID == 0 || c.surfaceID == 0 {
		return errors.New("wayland: capa no creada")
	}
	if err := c.sendRequestLocked(c.layerSurfaceID, 3, func(b *Builder) {
		b.Int32(top).Int32(right).Int32(bottom).Int32(left)
	}); err != nil {
		return err
	}
	return c.sendRequestLocked(c.surfaceID, 6, nil)
}

// SetInputRect reemplaza la región de entrada interactiva (coordenadas de
// superficie) y commitea para aplicarla.
func (c *Client) SetInputRect(x, y, width, height int32) error {
	if width < 0 || height < 0 {
		return errors.New("wayland: hitbox negativa")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.surfaceID == 0 || c.compositorID == 0 {
		return errors.New("wayland: superficie no creada")
	}
	if err := c.setInputRegionLocked(x, y, width, height); err != nil {
		return err
	}
	return c.sendRequestLocked(c.surfaceID, 6, nil)
}

func (c *Client) setInputRegionLocked(x, y, width, height int32) error {
	if c.compositorID == 0 || c.surfaceID == 0 {
		return errors.New("wayland: superficie no creada")
	}
	regionID := c.newIDLocked()
	c.objects[regionID] = kindRegion
	if err := c.sendRequestLocked(c.compositorID, 1, func(b *Builder) { b.Uint32(regionID) }); err != nil {
		return err
	}
	if width > 0 && height > 0 {
		if err := c.sendRequestLocked(regionID, 1, func(b *Builder) {
			b.Int32(x).Int32(y).Int32(width).Int32(height)
		}); err != nil {
			return err
		}
	}
	if err := c.sendRequestLocked(c.surfaceID, 5, func(b *Builder) { b.Uint32(regionID) }); err != nil {
		return err
	}
	if err := c.sendRequestLocked(regionID, 0, nil); err != nil { // destroy
		return err
	}
	delete(c.objects, regionID)
	return nil
}

// EnsureBuffers crea (o recrea) el par de buffers wl_shm del tamaño indicado.
func (c *Client) EnsureBuffers(width, height int) error {
	if width <= 0 || height <= 0 {
		return fmt.Errorf("wayland: tamaño de buffer inválido %dx%d", width, height)
	}
	frameSize := int64(width) * int64(height) * 4
	total := frameSize * 2
	if total <= 0 || total > maxShmBytes {
		return fmt.Errorf("wayland: buffer shm demasiado grande (%d bytes)", total)
	}
	stride := width * 4

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.shmID == 0 {
		return errors.New("wayland: wl_shm no disponible")
	}
	if c.currentRegion != nil && c.bufW == width && c.bufH == height {
		return nil
	}
	if c.currentRegion != nil {
		c.currentRegion.retired = true
		if err := c.cleanupRegionLocked(c.currentRegion); err != nil {
			return err
		}
		c.currentRegion = nil
	}

	f, err := os.CreateTemp("", "wuwa-shm-*")
	if err != nil {
		return fmt.Errorf("wayland: creando shm temporal: %w", err)
	}
	fd := int(f.Fd())
	name := f.Name()
	_ = os.Remove(name)
	defer f.Close()
	if err := syscall.Ftruncate(fd, total); err != nil {
		return fmt.Errorf("wayland: ftruncate shm: %w", err)
	}
	data, err := syscall.Mmap(fd, 0, int(total), syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		return fmt.Errorf("wayland: mmap shm: %w", err)
	}

	poolID := c.newIDLocked()
	c.objects[poolID] = kindShmPool
	msg := NewRequest(c.shmID, 0).Uint32(poolID).Int32(int32(total)).Bytes()
	if err := c.sendLocked(msg, fd); err != nil {
		_ = syscall.Munmap(data)
		delete(c.objects, poolID)
		return err
	}
	region := &shmRegion{data: data}
	for i := 0; i < 2; i++ {
		bufID := c.newIDLocked()
		c.objects[bufID] = kindBuffer
		offset := int64(i) * frameSize
		if err := c.sendRequestLocked(poolID, 0, func(b *Builder) {
			b.Uint32(bufID).
				Int32(int32(offset)).
				Int32(int32(width)).
				Int32(int32(height)).
				Int32(int32(stride)).
				Uint32(FormatARGB8888)
		}); err != nil {
			delete(c.objects, bufID)
			delete(c.objects, poolID)
			_ = syscall.Munmap(data)
			return err
		}
		buf := &Buffer{
			id:     bufID,
			width:  width,
			height: height,
			stride: stride,
			data:   data[offset : offset+frameSize],
			region: region,
		}
		region.buffers = append(region.buffers, buf)
		c.buffers[bufID] = buf
	}
	// wl_shm_pool.destroy: los buffers mantienen el pool vivo.
	if err := c.sendRequestLocked(poolID, 1, nil); err != nil {
		return err
	}
	delete(c.objects, poolID)
	c.regions[region] = true
	c.currentRegion = region
	c.bufW, c.bufH = width, height
	return nil
}

// AcquireBuffer devuelve un buffer libre del tamaño actual marcándolo ocupado.
func (c *Client) AcquireBuffer() (*Buffer, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.currentRegion == nil {
		return nil, false
	}
	for _, b := range c.currentRegion.buffers {
		if !b.busy && !b.destroyed {
			b.busy = true
			return b, true
		}
	}
	return nil, false
}

// CommitBuffer adjunta el buffer, marca daño completo y commitea. Si
// requestFrame es true y no hay un frame pendiente, pide wl_surface.frame
// antes del commit para recibir el callback de presentación.
func (c *Client) CommitBuffer(buf *Buffer, requestFrame bool) error {
	if buf == nil {
		return errors.New("wayland: buffer nil")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.surfaceID == 0 {
		return errors.New("wayland: superficie no creada")
	}
	if buf.region != c.currentRegion {
		return errors.New("wayland: buffer obsoleto")
	}
	if requestFrame && c.framePending == 0 {
		cbID := c.newIDLocked()
		c.objects[cbID] = kindCallbackFrame
		c.framePending = cbID
		if err := c.sendRequestLocked(c.surfaceID, 3, func(b *Builder) { b.Uint32(cbID) }); err != nil {
			c.framePending = 0
			delete(c.objects, cbID)
			return err
		}
	}
	if err := c.sendRequestLocked(c.surfaceID, 1, func(b *Builder) {
		b.Object(buf.id).Int32(0).Int32(0)
	}); err != nil {
		return err
	}
	if err := c.sendRequestLocked(c.surfaceID, 2, func(b *Builder) {
		b.Int32(0).Int32(0).Int32(int32(buf.width)).Int32(int32(buf.height))
	}); err != nil {
		return err
	}
	return c.sendRequestLocked(c.surfaceID, 6, nil)
}

func (c *Client) cleanupRegionLocked(reg *shmRegion) error {
	if reg == nil || reg.cleaned || !reg.retired {
		return nil
	}
	for _, b := range reg.buffers {
		if b.busy {
			return nil
		}
	}
	// Todos libres: destruir buffers y desmapear.
	for _, b := range reg.buffers {
		if !b.destroyed {
			b.destroyed = true
			delete(c.buffers, b.id)
			delete(c.objects, b.id)
			if err := c.sendRequestLocked(b.id, 0, nil); err != nil {
				return err
			}
		}
	}
	reg.cleaned = true
	delete(c.regions, reg)
	return syscall.Munmap(reg.data)
}

// PointerAvailable indica si el seat anunció capacidad de puntero.
func (c *Client) PointerAvailable() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pointerID != 0
}

// FramePending indica si hay un callback wl_surface.frame en vuelo.
func (c *Client) FramePending() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.framePending != 0
}
