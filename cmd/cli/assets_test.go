package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestExtractAssetIDsShapes(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want []string
	}{
		{"null", `null`, nil},
		{"vacío", ``, nil},
		{"objeto id numérico", `{"id":1501,"name":"x"}`, []string{"1501"}},
		{"objeto id string", `{"id":"1501"}`, []string{"1501"}},
		{"character_id", `{"character_id":42}`, []string{"42"}},
		{"accesorio", `{"accessory_id":"7"}`, []string{"7"}},
		{"lista de objetos", `[{"id":1},{"id":2},{"id":1}]`, []string{"1", "2"}},
		{"lista de números", `[10,20]`, []string{"10", "20"}},
		{"número directo", `99`, []string{"99"}},
		{"string directo", `"abc"`, []string{"abc"}},
		{"inválido", `{`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := extractAssetIDs(json.RawMessage(c.raw))
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("extractAssetIDs(%s)=%v, quiero %v", c.raw, got, c.want)
			}
		})
	}
}

func writeTestPNG(t *testing.T, dir string, valid bool) string {
	t.Helper()
	path := filepath.Join(dir, "x.png")
	if !valid {
		if err := os.WriteFile(path, []byte("not a png"), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	img := image.NewNRGBA(image.Rect(0, 0, 13, 7))
	img.Set(0, 0, color.NRGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestVerifyImageDimensions(t *testing.T) {
	dir := t.TempDir()
	w, h, err := verifyImageDimensions(writeTestPNG(t, dir, true))
	if err != nil || w != 13 || h != 7 {
		t.Fatalf("dimensiones = %dx%d err=%v", w, h, err)
	}
	if _, _, err := verifyImageDimensions(writeTestPNG(t, dir, false)); err == nil {
		t.Fatal("imagen inválida debía fallar")
	}
	if _, _, err := verifyImageDimensions(filepath.Join(dir, "missing.png")); err == nil {
		t.Fatal("archivo inexistente debía fallar")
	}
}
