package extractor

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// peSection describe una sección cruda del PE (direcciones RVA y offset físico).
type peSection struct {
	Name           string
	VirtualAddress uint32
	VirtualSize    uint32
	RawPointer     uint32
	RawSize        uint32
}

// peInfo contiene lo mínimo para traducir punteros VA de la tabla de assets a
// offsets del archivo y localizar .rdata sin cargar el binario completo.
type peInfo struct {
	ImageBase uint64
	Sections  []peSection
	FileSize  int64
}

// parsePE lee cabeceras DOS/PE/optional/section de un archivo PE32 o PE32+.
func parsePE(f *os.File, base, size int64) (*peInfo, error) {
	if size < 0x40 {
		return nil, errors.New("extractor: PE demasiado pequeño")
	}
	var dos [0x40]byte
	if _, err := f.ReadAt(dos[:], base); err != nil {
		return nil, fmt.Errorf("extractor: leyendo cabecera DOS: %w", err)
	}
	if dos[0] != 'M' || dos[1] != 'Z' {
		return nil, errors.New("extractor: no es un PE (falta MZ)")
	}
	peOff := int64(binary.LittleEndian.Uint32(dos[0x3c:0x40]))
	if peOff < 0x40 || peOff > size-24 {
		return nil, fmt.Errorf("extractor: e_lfanew fuera de rango: 0x%x", peOff)
	}
	var coff [24]byte
	if _, err := f.ReadAt(coff[:], base+peOff); err != nil {
		return nil, fmt.Errorf("extractor: leyendo cabecera PE: %w", err)
	}
	if string(coff[:4]) != "PE\x00\x00" {
		return nil, errors.New("extractor: firma PE inválida")
	}
	numSections := int(binary.LittleEndian.Uint16(coff[6:8]))
	if numSections < 1 || numSections > 96 {
		return nil, fmt.Errorf("extractor: número de secciones inválido: %d", numSections)
	}
	optSize := int64(binary.LittleEndian.Uint16(coff[20:22]))
	if optSize < 2 || peOff+24+optSize > size {
		return nil, errors.New("extractor: cabecera opcional PE inválida")
	}
	opt := make([]byte, optSize)
	if _, err := f.ReadAt(opt, base+peOff+24); err != nil {
		return nil, fmt.Errorf("extractor: leyendo cabecera opcional PE: %w", err)
	}
	info := &peInfo{FileSize: size}
	switch magic := binary.LittleEndian.Uint16(opt[:2]); magic {
	case 0x20b: // PE32+
		if len(opt) < 32 {
			return nil, errors.New("extractor: cabecera PE32+ truncada")
		}
		info.ImageBase = binary.LittleEndian.Uint64(opt[24:32])
	case 0x10b: // PE32
		if len(opt) < 32 {
			return nil, errors.New("extractor: cabecera PE32 truncada")
		}
		info.ImageBase = uint64(binary.LittleEndian.Uint32(opt[28:32]))
	default:
		return nil, fmt.Errorf("extractor: magic PE opcional desconocido: 0x%x", magic)
	}
	secOff := base + peOff + 24 + optSize
	raw := make([]byte, numSections*40)
	if _, err := f.ReadAt(raw, secOff); err != nil {
		return nil, fmt.Errorf("extractor: leyendo secciones PE: %w", err)
	}
	info.Sections = make([]peSection, 0, numSections)
	for i := 0; i < numSections; i++ {
		rec := raw[i*40 : i*40+40]
		name := strings.TrimRight(string(rec[:8]), "\x00")
		info.Sections = append(info.Sections, peSection{
			Name:           name,
			VirtualSize:    binary.LittleEndian.Uint32(rec[8:12]),
			VirtualAddress: binary.LittleEndian.Uint32(rec[12:16]),
			RawSize:        binary.LittleEndian.Uint32(rec[16:20]),
			RawPointer:     binary.LittleEndian.Uint32(rec[20:24]),
		})
	}
	return info, nil
}

// fileOffset traduce un RVA a offset físico del archivo si cae en bytes
// respaldados por una sección.
func (p *peInfo) fileOffset(rva uint64) (int64, bool) {
	if p == nil {
		return 0, false
	}
	for _, s := range p.Sections {
		if s.RawSize == 0 || rva < uint64(s.VirtualAddress) {
			continue
		}
		d := rva - uint64(s.VirtualAddress)
		if d >= uint64(s.RawSize) {
			continue
		}
		off := int64(s.RawPointer) + int64(d)
		if off < 0 || off >= p.FileSize {
			return 0, false
		}
		return off, true
	}
	return 0, false
}

// rawRange devuelve el rango físico utilizable de una sección acotado al
// tamaño real del archivo (que puede estar truncado).
func (p *peInfo) rawRange(s peSection) (int64, int64, bool) {
	if p == nil || s.RawSize == 0 {
		return 0, 0, false
	}
	start := int64(s.RawPointer)
	if start < 0 || start >= p.FileSize {
		return 0, 0, false
	}
	end := start + int64(s.RawSize)
	if end > p.FileSize {
		end = p.FileSize
	}
	if end <= start {
		return 0, 0, false
	}
	return start, end, true
}

// rdataRanges devuelve el rango de .rdata o, si no existe, todas las secciones
// con datos crudos. Se usa para el escaneo de respaldo de apps truncadas.
func (p *peInfo) rdataRanges() [][2]int64 {
	if p == nil {
		return nil
	}
	var out [][2]int64
	for _, s := range p.Sections {
		if s.Name == ".rdata" {
			if a, b, ok := p.rawRange(s); ok {
				out = append(out, [2]int64{a, b})
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, s := range p.Sections {
		if a, b, ok := p.rawRange(s); ok {
			out = append(out, [2]int64{a, b})
		}
	}
	return out
}

// validatePEHeader comprueba que los primeros bytes del archivo sean un PE
// con cabecera mínima válida.
func validatePEHeader(f *os.File, size int64) error {
	if size < 0x40 {
		return errors.New("extractor: app extraída demasiado pequeña")
	}
	var buf [0x40]byte
	if _, err := io.ReadFull(io.NewSectionReader(f, 0, 0x40), buf[:]); err != nil {
		return fmt.Errorf("extractor: leyendo cabecera de app: %w", err)
	}
	if buf[0] != 'M' || buf[1] != 'Z' {
		return errors.New("extractor: la app extraída no empieza con MZ")
	}
	peOff := int64(binary.LittleEndian.Uint32(buf[0x3c:0x40]))
	if peOff < 0x40 || peOff > size-4 {
		return fmt.Errorf("extractor: e_lfanew inválido en app: 0x%x", peOff)
	}
	var sig [4]byte
	if _, err := f.ReadAt(sig[:], peOff); err != nil {
		return fmt.Errorf("extractor: leyendo firma PE de app: %w", err)
	}
	if string(sig[:]) != "PE\x00\x00" {
		return errors.New("extractor: la app extraída no tiene firma PE")
	}
	return nil
}
