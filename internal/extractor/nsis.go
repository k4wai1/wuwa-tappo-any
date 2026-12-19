package extractor

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ulikunitz/xz/lzma"
)

const (
	nsisSignature       = "\xef\xbe\xad\xdeNullsoftInst"
	nsisFirstHeaderSize = 28
	nsisCmdEXTRACTFILE  = 20
	nsisCmdSize         = 28
	nsisMaxHeaderSize   = 64 << 20
	nsisMaxItemSize     = 1 << 30
	nsisMaxStrings      = 1 << 20
)

// nsisArchive describe la cabecera física (sin comprimir) del archivo NSIS.
type nsisArchive struct {
	flags      uint32
	headerSize uint32
	arcSize    uint32
	firstOff   int64
	dataOff    int64
	dataSize   int64
}

// findNSISArchive localiza la firma NullsoftInst y valida la cabecera física.
// childOff es el inicio del PE hijo dentro del archivo aportado.
func findNSISArchive(f *os.File, childOff, fileSize int64) (*nsisArchive, error) {
	if childOff < 0 || childOff >= fileSize {
		return nil, errors.New("extractor: offset de hijo NSIS inválido")
	}
	sig := []byte(nsisSignature)
	const chunk = 1 << 20
	buf := make([]byte, chunk+len(sig))
	pos := childOff
	for pos+nsisFirstHeaderSize <= fileSize {
		n := int64(len(buf))
		if pos+n > fileSize {
			n = fileSize - pos
		}
		readN, err := f.ReadAt(buf[:n], pos)
		if readN <= 0 {
			if err != nil && !errors.Is(err, io.EOF) {
				return nil, fmt.Errorf("extractor: buscando NSIS: %w", err)
			}
			break
		}
		data := buf[:readN]
		searchFrom := 0
		for {
			idx := bytes.Index(data[searchFrom:], sig)
			if idx < 0 {
				break
			}
			sigAt := searchFrom + idx
			searchFrom = sigAt + 1
			if sigAt < 4 {
				continue
			}
			firstOff := pos + int64(sigAt) - 4
			if firstOff < childOff || firstOff+nsisFirstHeaderSize > fileSize {
				continue
			}
			hdr, err := readNSISFirstHeader(f, firstOff, fileSize)
			if err != nil {
				continue
			}
			// Validar que los datos empiecen con propiedades LZMA1 razonables.
			var props [5]byte
			if _, err := f.ReadAt(props[:], hdr.dataOff); err != nil {
				continue
			}
			if _, err := lzma.PropertiesForCode(props[0]); err != nil {
				continue
			}
			dict := binary.LittleEndian.Uint32(props[1:5])
			if dict < 1<<12 || dict > 64<<20 {
				continue
			}
			hdr.dataSize = int64(hdr.arcSize)
			if headerHasCRC(hdr.flags) {
				hdr.dataSize -= 4
			}
			if hdr.dataSize <= 5 || hdr.dataOff+hdr.dataSize > fileSize {
				continue
			}
			return hdr, nil
		}
		if pos+chunk >= fileSize {
			break
		}
		pos += chunk
	}
	return nil, errors.New("extractor: no se encontró archivo NSIS (NullsoftInst) en el hijo")
}

func headerHasCRC(flags uint32) bool {
	// 7zip: (Flags & kForceCrc) != 0 || (Flags & kNoCrc) == 0.
	return flags&8 != 0 || flags&4 == 0
}

func readNSISFirstHeader(f *os.File, firstOff, fileSize int64) (*nsisArchive, error) {
	var rec [nsisFirstHeaderSize]byte
	if _, err := f.ReadAt(rec[:], firstOff); err != nil {
		return nil, err
	}
	if string(rec[4:20]) != nsisSignature {
		return nil, errors.New("firma NSIS inválida")
	}
	flags := binary.LittleEndian.Uint32(rec[0:4])
	headerSize := binary.LittleEndian.Uint32(rec[20:24])
	arcSize := binary.LittleEndian.Uint32(rec[24:28])
	if headerSize < 64 || headerSize > nsisMaxHeaderSize {
		return nil, errors.New("headerSize NSIS fuera de rango")
	}
	if arcSize < headerSize || int64(arcSize) > fileSize-firstOff-nsisFirstHeaderSize {
		return nil, errors.New("arcSize NSIS fuera de rango")
	}
	if flags&16 != 0 {
		// NSISBI con offsets de 64 bits no existe en 1.0.6.
		return nil, errors.New("NSISBI de 64 bits no soportado")
	}
	return &nsisArchive{
		flags:      flags,
		headerSize: headerSize,
		arcSize:    arcSize,
		firstOff:   firstOff,
		dataOff:    firstOff + nsisFirstHeaderSize,
	}, nil
}

type nsisBlockHeader struct {
	offset uint32
	num    uint32
}

// nsisHeaderFull es la cabecera cruda descomprimida más los bloques y la
// tabla de strings ya validados.
type nsisHeaderFull struct {
	raw      []byte
	entries  nsisBlockHeader
	strings  []byte
	numChars int
	unicode  bool
}

func (h *nsisHeaderFull) readBlock(k int) nsisBlockHeader {
	off := 4 + 8*k
	return nsisBlockHeader{
		offset: binary.LittleEndian.Uint32(h.raw[off : off+4]),
		num:    binary.LittleEndian.Uint32(h.raw[off+4 : off+8]),
	}
}

// parseNSISHeader parsea la cabecera descomprimida (sin el u32 inicial de
// HeaderSize). Soporta el layout Unicode de NSIS-3 usado por 1.0.6.
func parseNSISHeader(raw []byte) (*nsisHeaderFull, error) {
	if len(raw) < 4+8*8 {
		return nil, errors.New("extractor: cabecera NSIS truncada")
	}
	h := &nsisHeaderFull{raw: raw}
	blocks := make([]nsisBlockHeader, 8)
	for k := range blocks {
		blocks[k] = h.readBlock(k)
	}
	h.entries = blocks[2]
	strBlock := blocks[3]
	langBlock := blocks[4]
	if strBlock.offset > uint32(len(raw)) || langBlock.offset > uint32(len(raw)) || langBlock.offset < strBlock.offset {
		return nil, errors.New("extractor: offsets de strings NSIS inválidos")
	}
	stringSize := langBlock.offset - strBlock.offset
	if stringSize < 2 {
		return nil, errors.New("extractor: tabla de strings NSIS vacía")
	}
	strData := raw[strBlock.offset:langBlock.offset]
	if strData[len(strData)-1] != 0 {
		return nil, errors.New("extractor: tabla de strings NSIS sin terminador")
	}
	if strData[0] == 0 && strData[1] == 0 {
		if stringSize&1 != 0 || strData[len(strData)-2] != 0 {
			return nil, errors.New("extractor: tabla Unicode NSIS impar o corrupta")
		}
		h.unicode = true
		h.numChars = int(stringSize / 2)
	} else {
		h.unicode = false
		h.numChars = int(stringSize)
	}
	if h.numChars > nsisMaxStrings {
		return nil, errors.New("extractor: tabla de strings NSIS demasiado grande")
	}
	if uint64(h.entries.offset)+uint64(h.entries.num)*nsisCmdSize > uint64(len(raw)) {
		return nil, errors.New("extractor: tabla de comandos NSIS fuera de cabecera")
	}
	h.strings = strData
	return h, nil
}

// decodeString decodifica un string NSIS-3 (Unicode/ANSI) con códigos
// especiales de variable ($PLUGINSDIR, $_21_, etc.).
func (h *nsisHeaderFull) decodeString(pos uint32) (string, error) {
	if int(pos) >= h.numChars {
		return "", fmt.Errorf("extractor: índice de string NSIS fuera de rango: %d", pos)
	}
	var b strings.Builder
	idx := int(pos)
	units := 0
	var buf [64]byte
	for idx < h.numChars {
		units++
		if units > 1<<15 {
			return "", errors.New("extractor: string NSIS demasiado largo")
		}
		if h.unicode {
			c := binary.LittleEndian.Uint16(h.strings[idx*2 : idx*2+2])
			idx++
			if c == 0 {
				break
			}
			if c > 4 {
				n := encodeRune(buf[:0], rune(c))
				b.Write(n)
				continue
			}
			if idx >= h.numChars {
				break
			}
			nval := binary.LittleEndian.Uint16(h.strings[idx*2 : idx*2+2])
			idx++
			if nval == 0 {
				break
			}
			switch c {
			case 4: // SKIP literal
				n := encodeRune(buf[:0], rune(nval))
				b.Write(n)
			case 3: // VAR
				vi := int((nval & 0x7F) | (((nval >> 8) & 0x7F) << 7))
				b.WriteString(nsisVarName(vi))
			case 2: // SHELL
				b.WriteString("$SHELL")
			case 1: // LANG
				b.WriteString("$LANG")
			default:
				n := encodeRune(buf[:0], rune(c))
				b.Write(n)
			}
		} else {
			c := h.strings[idx]
			idx++
			if c == 0 {
				break
			}
			if c > 4 {
				b.WriteByte(c)
				continue
			}
			if idx >= h.numChars {
				break
			}
			c0 := h.strings[idx]
			idx++
			if c0 == 0 {
				break
			}
			if c == 4 {
				b.WriteByte(c0)
				continue
			}
			if idx >= h.numChars {
				break
			}
			c1 := h.strings[idx]
			idx++
			if c1 == 0 {
				break
			}
			vi := int((c0 & 0x7F) | ((c1 & 0x7F) << 7))
			switch c {
			case 3:
				b.WriteString(nsisVarName(vi))
			case 2:
				b.WriteString("$SHELL")
			default:
				b.WriteString("$LANG")
			}
		}
	}
	return b.String(), nil
}

func encodeRune(dst []byte, r rune) []byte {
	if r < 0 || r > 0x10FFFF {
		r = 0xFFFD
	}
	if r < 0x80 {
		return append(dst, byte(r))
	}
	// UTF-8 manual para no depender de utf8.AppendRune en versiones viejas.
	var tmp [4]byte
	n := 0
	switch {
	case r < 0x800:
		tmp[0] = 0xC0 | byte(r>>6)
		tmp[1] = 0x80 | byte(r&0x3F)
		n = 2
	case r < 0x10000:
		tmp[0] = 0xE0 | byte(r>>12)
		tmp[1] = 0x80 | byte((r>>6)&0x3F)
		tmp[2] = 0x80 | byte(r&0x3F)
		n = 3
	default:
		tmp[0] = 0xF0 | byte(r>>18)
		tmp[1] = 0x80 | byte((r>>12)&0x3F)
		tmp[2] = 0x80 | byte((r>>6)&0x3F)
		tmp[3] = 0x80 | byte(r&0x3F)
		n = 4
	}
	return append(dst, tmp[:n]...)
}

var nsisInternalVars = []string{
	"CMDLINE", "INSTDIR", "OUTDIR", "EXEDIR", "LANGUAGE", "TEMP",
	"PLUGINSDIR", "EXEPATH", "EXEFILE", "HWNDPARENT", "_CLICK", "_OUTDIR",
}

func nsisVarName(index int) string {
	if index < 20 {
		if index >= 10 {
			return "$R" + itoa(index-10)
		}
		return "$" + itoa(index)
	}
	if index < 20+len(nsisInternalVars) {
		return "$" + nsisInternalVars[index-20]
	}
	return "$_" + itoa(index-20-len(nsisInternalVars)) + "_"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [24]byte
	i := len(buf)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

type nsisItem struct {
	name string
	pos  uint32
}

func nsisItems(h *nsisHeaderFull) ([]nsisItem, error) {
	var items []nsisItem
	base := int(h.entries.offset)
	for i := 0; i < int(h.entries.num); i++ {
		off := base + i*nsisCmdSize
		cmd := binary.LittleEndian.Uint32(h.raw[off : off+4])
		if cmd != nsisCmdEXTRACTFILE {
			continue
		}
		namePos := binary.LittleEndian.Uint32(h.raw[off+4+4 : off+8+4])
		pos := binary.LittleEndian.Uint32(h.raw[off+4+8 : off+4+12])
		name, err := h.decodeString(namePos)
		if err != nil {
			return nil, err
		}
		items = append(items, nsisItem{name: name, pos: pos})
	}
	return items, nil
}

func isAppItemName(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "$_21_" || trimmed == "wuwa-app.exe" {
		return true
	}
	base := trimmed
	if i := strings.LastIndexAny(base, `/\`); i >= 0 {
		base = base[i+1:]
	}
	return strings.EqualFold(base, "wuwa-app.exe")
}

// extractAppFromNSIS descomprime el stream sólido LZMA del archivo NSIS hijo y
// copia únicamente el ítem de la app Tauri al archivo destino.
func extractAppFromNSIS(ctx context.Context, installerPath string, childOff int64, dst *os.File) (string, int64, error) {
	f, err := os.Open(installerPath)
	if err != nil {
		return "", 0, fmt.Errorf("extractor: abriendo instalador: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", 0, err
	}
	hdr, err := findNSISArchive(f, childOff, st.Size())
	if err != nil {
		return "", 0, err
	}
	var props [5]byte
	if _, err := f.ReadAt(props[:], hdr.dataOff); err != nil {
		return "", 0, fmt.Errorf("extractor: leyendo props LZMA: %w", err)
	}
	compLen := hdr.dataSize - 5
	if compLen <= 0 {
		return "", 0, errors.New("extractor: payload LZMA NSIS vacío")
	}
	var lzmaHdr [13]byte
	copy(lzmaHdr[:5], props[:])
	for i := 5; i < len(lzmaHdr); i++ {
		lzmaHdr[i] = 0xFF
	}
	compressed := bufio.NewReaderSize(io.NewSectionReader(f, hdr.dataOff+5, compLen), 1<<20)
	lzr, err := (lzma.ReaderConfig{DictCap: 64 << 20}).NewReader(io.MultiReader(bytes.NewReader(lzmaHdr[:]), compressed))
	if err != nil {
		return "", 0, fmt.Errorf("extractor: inicializando LZMA NSIS: %w", err)
	}
	var headerSizeBuf [4]byte
	if _, err := io.ReadFull(lzr, headerSizeBuf[:]); err != nil {
		return "", 0, fmt.Errorf("extractor: leyendo HeaderSize descomprimido: %w", err)
	}
	streamHeaderSize := binary.LittleEndian.Uint32(headerSizeBuf[:])
	if streamHeaderSize != hdr.headerSize {
		return "", 0, fmt.Errorf("extractor: HeaderSize inconsistente: stream=%d cabecera=%d", streamHeaderSize, hdr.headerSize)
	}
	rawHeader := make([]byte, hdr.headerSize)
	if _, err := io.ReadFull(lzr, rawHeader); err != nil {
		return "", 0, fmt.Errorf("extractor: leyendo cabecera NSIS descomprimida: %w", err)
	}
	parsed, err := parseNSISHeader(rawHeader)
	if err != nil {
		return "", 0, err
	}
	items, err := nsisItems(parsed)
	if err != nil {
		return "", 0, err
	}
	var appItem *nsisItem
	seen := make(map[uint32]bool)
	for i := range items {
		it := &items[i]
		if !isAppItemName(it.name) || seen[it.pos] {
			continue
		}
		seen[it.pos] = true
		if appItem == nil {
			appItem = it
		}
	}
	if appItem == nil {
		return "", 0, errors.New("extractor: no se encontró la app Tauri ($_21_/wuwa-app.exe) en el archivo NSIS")
	}
	if appItem.pos > 0 {
		if err := copyNWithContext(ctx, io.Discard, lzr, int64(appItem.pos)); err != nil {
			return "", 0, fmt.Errorf("extractor: saltando a la app en stream NSIS: %w", err)
		}
	}
	var lenBuf [4]byte
	if _, err := io.ReadFull(lzr, lenBuf[:]); err != nil {
		return "", 0, fmt.Errorf("extractor: leyendo tamaño de app NSIS: %w", err)
	}
	dataLen := binary.LittleEndian.Uint32(lenBuf[:])
	if dataLen == 0 || dataLen > nsisMaxItemSize {
		return "", 0, fmt.Errorf("extractor: tamaño de app NSIS inválido: %d", dataLen)
	}
	hasher := sha256.New()
	w := io.MultiWriter(dst, hasher)
	if err := copyNWithContext(ctx, w, lzr, int64(dataLen)); err != nil {
		return "", 0, fmt.Errorf("extractor: extrayendo app NSIS: %w", err)
	}
	return hex.EncodeToString(hasher.Sum(nil)), int64(dataLen), nil
}

// copyNWithContext copia exactamente n bytes respetando la cancelación.
func copyNWithContext(ctx context.Context, dst io.Writer, src io.Reader, n int64) error {
	buf := make([]byte, 128<<10)
	remaining := n
	for remaining > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		want := int64(len(buf))
		if remaining < want {
			want = remaining
		}
		readN, readErr := src.Read(buf[:want])
		if readN > 0 {
			written, writeErr := dst.Write(buf[:readN])
			if writeErr != nil {
				return writeErr
			}
			if written != readN {
				return io.ErrShortWrite
			}
			remaining -= int64(written)
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) && remaining > 0 {
				return io.ErrUnexpectedEOF
			}
			if !errors.Is(readErr, io.EOF) {
				return readErr
			}
		}
		if readN == 0 && readErr == nil {
			return io.ErrNoProgress
		}
	}
	return nil
}
