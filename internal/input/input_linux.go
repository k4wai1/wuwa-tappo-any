//go:build linux

// Package input detecta actividad de teclado y ratón mediante evdev en Linux
// (X11 y Wayland, incluido mangowc). Solo observa flancos de presión
// (EV_KEY con value == 1): nunca almacena, mapea, inspecciona ni registra el
// código de tecla/botón ni caracteres.
package input

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"syscall"
	"time"
	"unsafe"
)

const (
	// EventSize32 es sizeof(struct input_event) en Linux de 32 bits.
	EventSize32 = 16
	// EventSize64 es sizeof(struct input_event) en Linux de 64 bits.
	EventSize64 = 24

	evKey = 0x01
	// keyPress es el único value que cuenta como flanco de presión.
	keyPress = 1

	evKeyByte = evKey / 8
	evKeyMask = byte(1 << (evKey % 8))

	defaultDeviceDir    = "/dev/input"
	defaultScanInterval = time.Second
	maxEpollWait        = 500 * time.Millisecond
	eventChunk          = 64
)

var (
	// ErrShortEvent indica un buffer con menos bytes que un input_event.
	ErrShortEvent = errors.New("input: buffer de evento truncado")
	// ErrInvalidEventSize indica un tamaño distinto de 16 o 24 bytes.
	ErrInvalidEventSize = errors.New("input: tamaño de evento no soportado (use 16 o 24)")
	// ErrNoKeyDevices indica que no se hallaron dispositivos con EV_KEY.
	ErrNoKeyDevices = errors.New("input: no se encontraron dispositivos /dev/input/event* con capacidad EV_KEY")
)

// PermissionError indica EACCES/EPERM al abrir un nodo /dev/input/event*.
type PermissionError struct {
	Path string
	Err  error
}

func (e *PermissionError) Error() string {
	return fmt.Sprintf(
		"input: sin permisos para leer %s (%v); añade tu usuario al grupo input con `sudo usermod -aG input $USER` y reinicia la sesión",
		e.Path, e.Err,
	)
}

func (e *PermissionError) Unwrap() error { return e.Err }

func (e *PermissionError) Is(target error) bool {
	return target == os.ErrPermission || target == syscall.EACCES || target == syscall.EPERM
}

// NativeEventSize devuelve el tamaño nativo de input_event para esta arquitectura.
func NativeEventSize() int {
	if strconv.IntSize == 64 {
		return EventSize64
	}
	return EventSize32
}

func eventOffsets(eventSize int) (typeOff, valueOff int, err error) {
	switch eventSize {
	case EventSize64:
		return 16, 20, nil
	case EventSize32:
		return 8, 12, nil
	default:
		return 0, 0, ErrInvalidEventSize
	}
}

// ParsePress interpreta un único input_event y devuelve true solo si es un
// flanco de presión (type == EV_KEY y value == 1). El campo `code` se descarta
// sin leerse: esta función no puede filtrar qué tecla o botón se pulsó.
func ParsePress(buf []byte, eventSize int) (bool, error) {
	typeOff, valueOff, err := eventOffsets(eventSize)
	if err != nil {
		return false, err
	}
	if len(buf) < eventSize {
		return false, ErrShortEvent
	}
	typ := binary.LittleEndian.Uint16(buf[typeOff : typeOff+2])
	// buf[typeOff+2 : typeOff+4] contiene `code`; se ignora deliberadamente.
	value := int32(binary.LittleEndian.Uint32(buf[valueOff : valueOff+4]))
	return typ == evKey && value == keyPress, nil
}

// CountPresses cuenta flancos de presión en un buffer formado por eventos
// completos. Devuelve ErrShortEvent si el buffer no está alineado.
func CountPresses(buf []byte, eventSize int) (int, error) {
	if eventSize != EventSize32 && eventSize != EventSize64 {
		return 0, ErrInvalidEventSize
	}
	if len(buf)%eventSize != 0 {
		return 0, ErrShortEvent
	}
	count := 0
	for off := 0; off < len(buf); off += eventSize {
		press, err := ParsePress(buf[off:off+eventSize], eventSize)
		if err != nil {
			return 0, err
		}
		if press {
			count++
		}
	}
	return count, nil
}

// Watcher descubre dispositivos /dev/input/event* con capacidad EV_KEY y
// emite OnTaps con el número de flancos de presión. Seguro para un solo Run.
type Watcher struct {
	// DeviceDir es el directorio de nodos evdev; vacío = /dev/input.
	DeviceDir string
	// ScanInterval es el periodo de sondeo para hotplug; <= 0 = 1 s.
	ScanInterval time.Duration
	// EventSize permite forzar 16/24 en pruebas; 0 = nativo.
	EventSize int
	// OnTaps se invoca con el número de pulsaciones de un lote (> 0); nunca
	// recibe códigos ni detalles de teclas.
	OnTaps func(n int)
}

type device struct {
	path string
	fd   int
}

func (w *Watcher) dir() string {
	if w.DeviceDir != "" {
		return w.DeviceDir
	}
	return defaultDeviceDir
}

func (w *Watcher) scanEvery() time.Duration {
	if w.ScanInterval > 0 {
		return w.ScanInterval
	}
	return defaultScanInterval
}

// Run escucha los dispositivos hasta que ctx se cancele. Detecta hotplug y
// desconexiones (ENODEV) con sondeo periódico y epoll, sin busy-wait.
func (w *Watcher) Run(ctx context.Context) error {
	eventSize := w.EventSize
	if eventSize == 0 {
		eventSize = NativeEventSize()
	}
	if eventSize != EventSize32 && eventSize != EventSize64 {
		return ErrInvalidEventSize
	}

	epfd, err := syscall.EpollCreate1(syscall.EPOLL_CLOEXEC)
	if err != nil {
		return fmt.Errorf("input: epoll_create1: %w", err)
	}
	defer syscall.Close(epfd)

	devices := make(map[int]*device)
	closeAll := func() {
		for fd, d := range devices {
			_ = syscall.EpollCtl(epfd, syscall.EPOLL_CTL_DEL, fd, nil)
			_ = syscall.Close(d.fd)
			delete(devices, fd)
		}
	}
	defer closeAll()

	byPath := func(path string) bool {
		for _, d := range devices {
			if d.path == path {
				return true
			}
		}
		return false
	}

	var permissionErr error
	scan := func() error {
		permissionErr = nil
		paths, err := filepath.Glob(filepath.Join(w.dir(), "event*"))
		if err != nil {
			return err
		}
		sort.Strings(paths)
		for _, path := range paths {
			if byPath(path) {
				continue
			}
			d, err := openDevice(path)
			if err != nil {
				var pe *PermissionError
				if errors.As(err, &pe) {
					permissionErr = err
				}
				// Hotplug/ENODEV/ENOTTY u otros errores de nodos no evdev se ignoran.
				continue
			}
			if d == nil {
				continue
			}
			ev := syscall.EpollEvent{
				Events: syscall.EPOLLIN | syscall.EPOLLERR | syscall.EPOLLHUP,
				Fd:     int32(d.fd),
			}
			if err := syscall.EpollCtl(epfd, syscall.EPOLL_CTL_ADD, d.fd, &ev); err != nil {
				_ = syscall.Close(d.fd)
				continue
			}
			devices[d.fd] = d
		}
		return nil
	}

	if err := scan(); err != nil {
		return err
	}
	if len(devices) == 0 {
		if permissionErr != nil {
			return permissionErr
		}
		return ErrNoKeyDevices
	}

	events := make([]syscall.EpollEvent, 16)
	buf := make([]byte, eventSize*eventChunk)
	nextScan := time.Now().Add(w.scanEvery())
	for {
		if ctx.Err() != nil {
			return nil
		}
		if !time.Now().Before(nextScan) {
			if err := scan(); err != nil {
				return err
			}
			nextScan = time.Now().Add(w.scanEvery())
		}
		wait := time.Until(nextScan)
		if wait > maxEpollWait {
			wait = maxEpollWait
		}
		if wait < 0 {
			wait = 0
		}
		n, err := syscall.EpollWait(epfd, events, int(wait/time.Millisecond))
		if err != nil {
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			return fmt.Errorf("input: epoll_wait: %w", err)
		}
		for i := 0; i < n; i++ {
			fd := int(events[i].Fd)
			d := devices[fd]
			if d == nil {
				continue
			}
			alive := w.drain(ctx, d, buf, eventSize)
			if events[i].Events&(syscall.EPOLLERR|syscall.EPOLLHUP) != 0 {
				alive = false
			}
			if !alive {
				_ = syscall.EpollCtl(epfd, syscall.EPOLL_CTL_DEL, fd, nil)
				_ = syscall.Close(d.fd)
				delete(devices, fd)
			}
		}
	}
}

// drain lee todos los eventos disponibles de un dispositivo no bloqueante.
// Devuelve false si el dispositivo se desconectó o falló.
func (w *Watcher) drain(ctx context.Context, d *device, buf []byte, eventSize int) bool {
	for {
		if ctx.Err() != nil {
			return false
		}
		n, err := syscall.Read(d.fd, buf)
		if n > 0 {
			complete := n - n%eventSize
			if complete > 0 {
				count, cerr := CountPresses(buf[:complete], eventSize)
				if cerr == nil && count > 0 && w.OnTaps != nil {
					w.OnTaps(count)
				}
			}
			if n != complete {
				// Evento parcial anómalo: se descarta el resto.
				return false
			}
		}
		if err != nil {
			if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EWOULDBLOCK) {
				return true
			}
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			return false
		}
		if n == 0 {
			return false
		}
	}
}

func openDevice(path string) (*device, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) {
			return nil, &PermissionError{Path: path, Err: err}
		}
		return nil, err
	}
	ok, err := hasEVKey(fd)
	if err != nil || !ok {
		_ = syscall.Close(fd)
		if err != nil {
			return nil, err
		}
		return nil, nil
	}
	return &device{path: path, fd: fd}, nil
}

func hasEVKey(fd int) (bool, error) {
	var bits [8]byte
	// EVIOCGBIT(0, len(bits)) = _IOC(_IOC_READ, 'E', 0x20, len(bits)).
	req := uintptr(2)<<30 | uintptr(len(bits))<<16 | uintptr('E')<<8 | 0x20
	_, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		uintptr(fd),
		req,
		uintptr(unsafe.Pointer(&bits[0])),
	)
	if errno != 0 {
		return false, errno
	}
	return bits[evKeyByte]&evKeyMask != 0, nil
}
