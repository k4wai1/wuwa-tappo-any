//go:build linux

// Package wayland implementa un cliente mínimo del protocolo Wayland en Go
// puro (sin CGO): wire protocol sobre Unix socket, wl_shm con doble buffer,
// wl_seat/wl_pointer y zwlr_layer_shell_v1 para overlays en compositores como
// mangowc/sway/wlroots.
package wayland

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

const (
	// HeaderSize es el tamaño fijo de cabecera de cada mensaje Wayland.
	HeaderSize = 8
)

var (
	// ErrShortMessage indica un mensaje truncado o con tamaño inválido.
	ErrShortMessage = errors.New("wayland: mensaje truncado")
	// ErrBadMessage indica un tamaño/alineación inválidos.
	ErrBadMessage = errors.New("wayland: mensaje malformado")
)

// Message es un mensaje Wayland ya enmarcado.
type Message struct {
	ObjectID uint32
	Opcode   uint16
	Payload  []byte
	Size     uint32
}

// Builder serializa los argumentos de una petición Wayland.
type Builder struct {
	buf []byte
}

// NewRequest inicia una petición para objectID con el opcode indicado. Los
// argumentos se añaden con Uint32/Int32/String/Fixed; Bytes finaliza el
// tamaño de la cabecera y devuelve el mensaje listo para enviar.
func NewRequest(objectID uint32, opcode uint16) *Builder {
	b := &Builder{buf: make([]byte, HeaderSize, 32)}
	binary.LittleEndian.PutUint32(b.buf[0:4], objectID)
	// La cabecera se completa en Bytes().
	b.buf[4] = byte(opcode)
	b.buf[5] = byte(opcode >> 8)
	return b
}

// Uint32 añade un argumento uint32.
func (b *Builder) Uint32(v uint32) *Builder {
	var tmp [4]byte
	binary.LittleEndian.PutUint32(tmp[:], v)
	b.buf = append(b.buf, tmp[:]...)
	return b
}

// Int32 añade un argumento int32.
func (b *Builder) Int32(v int32) *Builder {
	return b.Uint32(uint32(v))
}

// Object añade una referencia a otro objeto (uint32).
func (b *Builder) Object(id uint32) *Builder { return b.Uint32(id) }

// String añade un string Wayland: longitud incluyendo NUL + bytes + NUL +
// relleno hasta múltiplo de 4.
func (b *Builder) String(s string) *Builder {
	n := len(s) + 1
	b.Uint32(uint32(n))
	b.buf = append(b.buf, s...)
	b.buf = append(b.buf, 0)
	for len(b.buf)%4 != 0 {
		b.buf = append(b.buf, 0)
	}
	return b
}

// Fixed añade un fixed-point 24.8 de Wayland.
func (b *Builder) Fixed(f float64) *Builder {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		f = 0
	}
	v := int32(math.Round(f * 256))
	return b.Int32(v)
}

// Bytes finaliza la cabecera y devuelve el mensaje serializado.
func (b *Builder) Bytes() []byte {
	size := len(b.buf)
	word := uint32(size)<<16 | uint32(binary.LittleEndian.Uint16(b.buf[4:6]))
	binary.LittleEndian.PutUint32(b.buf[4:8], word)
	return b.buf
}

// DecodeStream extrae los mensajes completos de data y devuelve cuántos bytes
// consumió. Si data termina a mitad de un mensaje, consumed marca el inicio de
// ese mensaje pendiente (no es error). Un tamaño inválido sí devuelve error.
func DecodeStream(data []byte) (msgs []Message, consumed int, err error) {
	off := 0
	for len(data)-off >= HeaderSize {
		objID := binary.LittleEndian.Uint32(data[off : off+4])
		word := binary.LittleEndian.Uint32(data[off+4 : off+8])
		size := int(word >> 16)
		opcode := uint16(word & 0xffff)
		if size < HeaderSize || size%4 != 0 {
			return nil, off, fmt.Errorf("%w: size=%d", ErrBadMessage, size)
		}
		if size > len(data)-off {
			break
		}
		payload := data[off+HeaderSize : off+size]
		msgs = append(msgs, Message{
			ObjectID: objID,
			Opcode:   opcode,
			Payload:  payload,
			Size:     uint32(size),
		})
		off += size
	}
	if len(data)-off > 0 && len(data)-off < HeaderSize {
		// Resto parcial de cabecera: se espera más datos.
	}
	return msgs, off, nil
}

// Decoder lee argumentos del payload de un mensaje.
type Decoder struct {
	buf []byte
	off int
}

// NewDecoder crea un decoder sobre el payload de un mensaje.
func NewDecoder(payload []byte) *Decoder { return &Decoder{buf: payload} }

// Remaining devuelve los bytes sin leer.
func (d *Decoder) Remaining() int { return len(d.buf) - d.off }

// Uint32 lee un uint32.
func (d *Decoder) Uint32() (uint32, error) {
	if d.Remaining() < 4 {
		return 0, ErrShortMessage
	}
	v := binary.LittleEndian.Uint32(d.buf[d.off : d.off+4])
	d.off += 4
	return v, nil
}

// Int32 lee un int32.
func (d *Decoder) Int32() (int32, error) {
	v, err := d.Uint32()
	return int32(v), err
}

// String lee un string Wayland (longitud con NUL, alineado a 4 bytes).
func (d *Decoder) String() (string, error) {
	n, err := d.Uint32()
	if err != nil {
		return "", err
	}
	if n == 0 {
		return "", fmt.Errorf("%w: string vacío sin NUL", ErrBadMessage)
	}
	if uint64(n) > uint64(d.Remaining()) {
		return "", ErrShortMessage
	}
	raw := d.buf[d.off : d.off+int(n)]
	if raw[len(raw)-1] != 0 {
		return "", fmt.Errorf("%w: string sin NUL final", ErrBadMessage)
	}
	padded := (int(n) + 3) &^ 3
	if padded > d.Remaining() {
		return "", ErrShortMessage
	}
	d.off += padded
	return string(raw[:len(raw)-1]), nil
}

// Fixed lee un fixed-point 24.8.
func (d *Decoder) Fixed() (float64, error) {
	v, err := d.Int32()
	return float64(v) / 256.0, err
}
