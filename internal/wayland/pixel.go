//go:build linux

package wayland

import (
	"fmt"
	"image"
)

// FormatARGB8888 es WL_SHM_FORMAT_ARGB8888 (little-endian [B,G,R,A]
// premultiplicado).
const FormatARGB8888 uint32 = 0

// PutPremultipliedRGBA escribe un píxel RGBA ya premultiplicado en formato
// ARGB8888 little-endian: memoria [B, G, R, A].
func PutPremultipliedRGBA(dst []byte, r, g, b, a uint8) {
	dst[0] = b
	dst[1] = g
	dst[2] = r
	dst[3] = a
}

// ConvertNRGBAToARGB premultiplica un buffer NRGBA (no premultiplicado) y lo
// escribe como ARGB8888 little-endian en dst, con el stride en bytes indicado.
func ConvertNRGBAToARGB(dst []byte, src *image.NRGBA, dstStride int) error {
	if src == nil {
		return fmt.Errorf("wayland: imagen nil")
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if dstStride < w*4 {
		return fmt.Errorf("wayland: stride %d menor que %d", dstStride, w*4)
	}
	if len(dst) < dstStride*h {
		return fmt.Errorf("wayland: destino %d bytes, requiere %d", len(dst), dstStride*h)
	}
	for y := 0; y < h; y++ {
		srcRow := src.Pix[(y+b.Min.Y-src.Rect.Min.Y)*src.Stride+(b.Min.X-src.Rect.Min.X)*4:]
		dstRow := dst[y*dstStride:]
		for x := 0; x < w; x++ {
			r := uint32(srcRow[x*4+0])
			g := uint32(srcRow[x*4+1])
			bl := uint32(srcRow[x*4+2])
			a := uint32(srcRow[x*4+3])
			// Premultiplicado: canal * alpha / 255 redondeado.
			pr := uint8((r*a + 127) / 255)
			pg := uint8((g*a + 127) / 255)
			pb := uint8((bl*a + 127) / 255)
			PutPremultipliedRGBA(dstRow[x*4:], pr, pg, pb, uint8(a))
		}
	}
	return nil
}
