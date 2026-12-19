//go:build linux

package wayland

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"testing"
)

func TestRequestEncodingHeaderAndStringAlignment(t *testing.T) {
	msg := NewRequest(7, 3).Uint32(0x11223344).String("hi").Bytes()
	if len(msg) != 20 {
		t.Fatalf("len = %d, quiero 20", len(msg))
	}
	if got := binary.LittleEndian.Uint32(msg[0:4]); got != 7 {
		t.Fatalf("object = %d", got)
	}
	word := binary.LittleEndian.Uint32(msg[4:8])
	if size := word >> 16; size != 20 {
		t.Fatalf("size = %d", size)
	}
	if op := word & 0xffff; op != 3 {
		t.Fatalf("opcode = %d", op)
	}
	if got := binary.LittleEndian.Uint32(msg[8:12]); got != 0x11223344 {
		t.Fatalf("uint32 = %#x", got)
	}
	wantStr := []byte{3, 0, 0, 0, 'h', 'i', 0, 0}
	if !bytes.Equal(msg[12:], wantStr) {
		t.Fatalf("string = %v, quiero %v", msg[12:], wantStr)
	}
}

func TestStringPaddingMultipleOfFour(t *testing.T) {
	for _, s := range []string{"", "a", "ab", "abc", "abcd", "abcde"} {
		msg := NewRequest(1, 0).String(s).Bytes()
		if len(msg)%4 != 0 {
			t.Fatalf("string %q: tamaño %d no alineado a 4", s, len(msg))
		}
		msgs, consumed, err := DecodeStream(msg)
		if err != nil || consumed != len(msg) || len(msgs) != 1 {
			t.Fatalf("decode %q: msgs=%d consumed=%d err=%v", s, len(msgs), consumed, err)
		}
		d := NewDecoder(msgs[0].Payload)
		got, err := d.String()
		if err != nil || got != s {
			t.Fatalf("string roundtrip %q => %q err=%v", s, got, err)
		}
		if d.Remaining() != 0 {
			t.Fatalf("quedan %d bytes para %q", d.Remaining(), s)
		}
	}
}

func TestDecodeStreamFramingAndPartial(t *testing.T) {
	m1 := NewRequest(1, 1).Uint32(10).Bytes()
	m2 := NewRequest(2, 4).String("hola").Fixed(1.5).Bytes()
	stream := append(append([]byte{}, m1...), m2...)

	msgs, consumed, err := DecodeStream(stream)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 || consumed != len(stream) {
		t.Fatalf("msgs=%d consumed=%d/%d", len(msgs), consumed, len(stream))
	}
	if msgs[0].ObjectID != 1 || msgs[0].Opcode != 1 || msgs[1].ObjectID != 2 || msgs[1].Opcode != 4 {
		t.Fatalf("cabeceras inesperadas: %+v", msgs)
	}
	d := NewDecoder(msgs[1].Payload)
	s, err := d.String()
	if err != nil || s != "hola" {
		t.Fatalf("string = %q err=%v", s, err)
	}
	fx, err := d.Fixed()
	if err != nil || fx != 1.5 {
		t.Fatalf("fixed = %v err=%v", fx, err)
	}

	// Stream truncado a mitad del segundo mensaje: solo entrega el primero.
	partial := stream[:len(m1)+4]
	msgs, consumed, err = DecodeStream(partial)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || consumed != len(m1) {
		t.Fatalf("parcial: msgs=%d consumed=%d", len(msgs), consumed)
	}

	// Tamaño inválido (< header o no múltiplo de 4).
	bad := []byte{1, 0, 0, 0, 4, 0, 0, 0}
	if _, _, err := DecodeStream(bad); !errors.Is(err, ErrBadMessage) {
		t.Fatalf("size=4 err = %v", err)
	}
	bad = []byte{1, 0, 0, 0, 10, 0, 0, 0, 0, 0}
	if _, _, err := DecodeStream(bad); !errors.Is(err, ErrBadMessage) {
		t.Fatalf("size=10 err = %v", err)
	}
}

func TestDecoderShortAndBadString(t *testing.T) {
	d := NewDecoder([]byte{1, 2})
	if _, err := d.Uint32(); !errors.Is(err, ErrShortMessage) {
		t.Fatalf("uint32 corto err=%v", err)
	}
	// string sin NUL final
	payload := []byte{2, 0, 0, 0, 'a', 'b', 0, 0}
	if _, err := NewDecoder(payload).String(); !errors.Is(err, ErrBadMessage) {
		t.Fatalf("string sin NUL err=%v", err)
	}
	// string que excede el payload
	payload = []byte{9, 0, 0, 0, 'a', 0, 0, 0}
	if _, err := NewDecoder(payload).String(); !errors.Is(err, ErrShortMessage) {
		t.Fatalf("string corta err=%v", err)
	}
}

func TestFixedRoundTrip(t *testing.T) {
	msg := NewRequest(1, 0).Fixed(-2.25).Fixed(280.5).Bytes()
	d := NewDecoder(msg[8:])
	a, err := d.Fixed()
	if err != nil || a != -2.25 {
		t.Fatalf("a=%v err=%v", a, err)
	}
	b, err := d.Fixed()
	if err != nil || b != 280.5 {
		t.Fatalf("b=%v err=%v", b, err)
	}
}

func TestPremultipliedARGBCOnversion(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	src.SetNRGBA(0, 0, color.NRGBA{R: 200, G: 100, B: 50, A: 128})
	src.SetNRGBA(1, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 0})
	src.SetNRGBA(0, 1, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	src.SetNRGBA(1, 1, color.NRGBA{R: 10, G: 20, B: 30, A: 255})
	stride := 12 // 2 píxeles + 4 bytes de padding
	dst := make([]byte, stride*2)
	if err := ConvertNRGBAToARGB(dst, src, stride); err != nil {
		t.Fatal(err)
	}
	// Píxel (0,0): premul R=100? r=200*128/255=100, g=100*128/255=50, b=50*128/255=25
	// memoria [B,G,R,A]
	want := []byte{25, 50, 100, 128}
	if !bytes.Equal(dst[0:4], want) {
		t.Fatalf("(0,0) = %v, quiero %v", dst[0:4], want)
	}
	// Alpha 0 => RGB premultiplicado 0.
	if !bytes.Equal(dst[4:8], []byte{0, 0, 0, 0}) {
		t.Fatalf("(1,0) = %v", dst[4:8])
	}
	// Opaco: B,G,R,A directos.
	if !bytes.Equal(dst[stride:stride+4], []byte{255, 255, 255, 255}) {
		t.Fatalf("(0,1) = %v", dst[stride:stride+4])
	}
	if !bytes.Equal(dst[stride+4:stride+8], []byte{30, 20, 10, 255}) {
		t.Fatalf("(1,1) = %v", dst[stride+4:stride+8])
	}
	// Padding intacto.
	if !bytes.Equal(dst[8:12], []byte{0, 0, 0, 0}) {
		t.Fatalf("padding alterado: %v", dst[8:12])
	}
	if err := ConvertNRGBAToARGB(make([]byte, 4), src, 8); err == nil {
		t.Fatal("stride insuficiente debía fallar")
	}
	if err := ConvertNRGBAToARGB(make([]byte, 4), src, 12); err == nil {
		t.Fatal("destino corto debía fallar")
	}
}

func TestPutPremultipliedRGBA(t *testing.T) {
	buf := make([]byte, 4)
	PutPremultipliedRGBA(buf, 10, 20, 30, 40)
	if !bytes.Equal(buf, []byte{30, 20, 10, 40}) {
		t.Fatalf("pixel = %v", buf)
	}
}
