//go:build linux

package input

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"testing"
)

func encodeEvent(size int, typ, code uint16, value int32) []byte {
	buf := make([]byte, size)
	typeOff, valueOff := 8, 12
	if size == EventSize64 {
		typeOff, valueOff = 16, 20
	}
	binary.LittleEndian.PutUint16(buf[typeOff:typeOff+2], typ)
	binary.LittleEndian.PutUint16(buf[typeOff+2:typeOff+4], code)
	binary.LittleEndian.PutUint32(buf[valueOff:valueOff+4], uint32(value))
	return buf
}

func TestParsePress(t *testing.T) {
	cases := []struct {
		name  string
		typ   uint16
		code  uint16
		value int32
		want  bool
	}{
		{"tecla presionada", 0x01, 0x1e, 1, true},
		{"botón de ratón presionado", 0x01, 0x110, 1, true},
		{"otro código sigue contando como pulso", 0x01, 0xffff, 1, true},
		{"liberación ignorada", 0x01, 0x1e, 0, false},
		{"autorepeat ignorado", 0x01, 0x1e, 2, false},
		{"movimiento relativo ignorado", 0x02, 0, 1, false},
		{"evento absoluto ignorado", 0x03, 0, 1, false},
		{"sincronización ignorada", 0x00, 0, 1, false},
		{"valor negativo ignorado", 0x01, 0x1e, -1, false},
	}
	for _, size := range []int{EventSize32, EventSize64} {
		for _, tc := range cases {
			t.Run(fmt.Sprintf("%d/%s", size, tc.name), func(t *testing.T) {
				got, err := ParsePress(encodeEvent(size, tc.typ, tc.code, tc.value), size)
				if err != nil {
					t.Fatalf("ParsePress error: %v", err)
				}
				if got != tc.want {
					t.Fatalf("ParsePress = %v, quiero %v", got, tc.want)
				}
			})
		}
	}
}

func TestParsePressTruncated(t *testing.T) {
	for _, size := range []int{EventSize32, EventSize64} {
		for _, n := range []int{0, 1, size / 2, size - 1} {
			_, err := ParsePress(make([]byte, n), size)
			if !errors.Is(err, ErrShortEvent) {
				t.Fatalf("size=%d len=%d err=%v, quiero ErrShortEvent", size, n, err)
			}
		}
		// Un buffer mayor que un evento se acepta usando solo el primer evento.
		big := append(encodeEvent(size, 0x01, 0x1e, 1), make([]byte, 5)...)
		got, err := ParsePress(big, size)
		if err != nil || !got {
			t.Fatalf("size=%d buffer grande = (%v,%v), quiero (true,nil)", size, got, err)
		}
	}
}

func TestParsePressInvalidSize(t *testing.T) {
	for _, size := range []int{0, 8, 15, 20, 32} {
		if _, err := ParsePress(make([]byte, 64), size); !errors.Is(err, ErrInvalidEventSize) {
			t.Fatalf("size=%d err=%v, quiero ErrInvalidEventSize", size, err)
		}
	}
	if _, err := CountPresses(make([]byte, 64), 20); !errors.Is(err, ErrInvalidEventSize) {
		t.Fatalf("CountPresses size inválido err=%v", err)
	}
}

func TestCountPressesOnlyEmitsPulses(t *testing.T) {
	for _, size := range []int{EventSize32, EventSize64} {
		var stream []byte
		appendEv := func(typ, code uint16, value int32) {
			stream = append(stream, encodeEvent(size, typ, code, value)...)
		}
		appendEv(0x00, 0, 0)     // SYN
		appendEv(0x01, 0x1e, 1)  // presión A
		appendEv(0x01, 0x1e, 0)  // liberación
		appendEv(0x01, 0x1e, 2)  // autorepeat
		appendEv(0x02, 0, -5)    // movimiento relativo
		appendEv(0x03, 0, 999)   // absoluto
		appendEv(0x01, 0x2a, 1)  // presión B
		appendEv(0x01, 0x110, 1) // clic de ratón

		got, err := CountPresses(stream, size)
		if err != nil || got != 3 {
			t.Fatalf("size=%d CountPresses = (%d,%v), quiero (3,nil)", size, got, err)
		}
		if _, err := CountPresses(append(stream, 0), size); !errors.Is(err, ErrShortEvent) {
			t.Fatalf("size=%d stream truncado err=%v, quiero ErrShortEvent", size, err)
		}
	}
}

func TestNativeEventSize(t *testing.T) {
	got := NativeEventSize()
	want := EventSize32
	if strconv.IntSize == 64 {
		want = EventSize64
	}
	if got != want {
		t.Fatalf("NativeEventSize = %d, quiero %d", got, want)
	}
}

func TestWatcherRejectsInvalidEventSize(t *testing.T) {
	err := (&Watcher{EventSize: 20}).Run(context.Background())
	if !errors.Is(err, ErrInvalidEventSize) {
		t.Fatalf("err = %v, quiero ErrInvalidEventSize", err)
	}
}

func TestWatcherNoDevices(t *testing.T) {
	err := (&Watcher{DeviceDir: t.TempDir()}).Run(context.Background())
	if !errors.Is(err, ErrNoKeyDevices) {
		t.Fatalf("err = %v, quiero ErrNoKeyDevices", err)
	}
}
