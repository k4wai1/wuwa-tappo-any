package assetcache

import (
	"context"
	"fmt"
	"strings"
)

// NormalizeCharacterLayerAction replica normalizeCharacterLayerAction del
// bundle: body acepta 2/3 (resto 1); head sólo acepta 2 (resto 1).
func NormalizeCharacterLayerAction(layer string, action int) int {
	switch strings.ToLower(strings.TrimSpace(layer)) {
	case "head":
		if action == 2 {
			return 2
		}
		return 1
	case "body":
		if action == 2 || action == 3 {
			return action
		}
		return 1
	default:
		return 1
	}
}

// CharacterSkinLayer elige body1..3 o head1..2 según la acción normalizada.
func CharacterSkinLayer(e Entry, layer string, action int) (name string, l *Layer) {
	layer = strings.ToLower(strings.TrimSpace(layer))
	a := NormalizeCharacterLayerAction(layer, action)
	if layer == "head" {
		if a == 2 {
			return "head2", e.Head2
		}
		return "head1", e.Head1
	}
	switch a {
	case 2:
		return "body2", e.Body2
	case 3:
		return "body3", e.Body3
	default:
		return "body1", e.Body1
	}
}

// ResolvedLayer es una capa de character_skin ya resuelta en disco/caché.
type ResolvedLayer struct {
	Layer     string // body1/body2/body3/head1/head2
	Action    int
	URL       string
	OffsetX   float64
	OffsetY   float64
	MyOffsetX float64
	MyOffsetY float64
	Asset     Asset
}

// ResolveCharacterLayers resuelve bajo demanda SÓLO las dos capas visibles
// (cuerpo y cabeza con sus acciones). Nunca pide las 5 capas ni el catálogo
// completo. Orden: body y luego head.
func (s *Store) ResolveCharacterLayers(ctx context.Context, id string, bodyAction, headAction int) ([]ResolvedLayer, error) {
	entry, ok := s.Lookup(KindCharacter, id)
	if !ok {
		return nil, fmt.Errorf("assetcache: character_skin %q no está en el catálogo", id)
	}
	specs := []struct {
		layer  string
		action int
	}{
		{"body", bodyAction},
		{"head", headAction},
	}
	out := make([]ResolvedLayer, 0, len(specs))
	for _, sp := range specs {
		name, l := CharacterSkinLayer(entry, sp.layer, sp.action)
		if l == nil || strings.TrimSpace(l.URL) == "" {
			return nil, fmt.Errorf("assetcache: character_skin %q sin capa %s", id, name)
		}
		asset, err := s.Resolve(ctx, l.URL)
		if err != nil {
			return nil, err
		}
		out = append(out, ResolvedLayer{
			Layer:     name,
			Action:    NormalizeCharacterLayerAction(sp.layer, sp.action),
			URL:       l.URL,
			OffsetX:   l.OffsetX,
			OffsetY:   l.OffsetY,
			MyOffsetX: l.MyOffsetX,
			MyOffsetY: l.MyOffsetY,
			Asset:     asset,
		})
	}
	return out, nil
}

// ResolveAccessory resuelve el PNG estático de un accesorio bajo demanda.
func (s *Store) ResolveAccessory(ctx context.Context, id string) (Asset, Entry, error) {
	entry, ok := s.Lookup(KindAccessory, id)
	if !ok {
		return Asset{}, Entry{}, fmt.Errorf("assetcache: accessory %q no está en el catálogo", id)
	}
	u := strings.TrimSpace(entry.URL)
	if u == "" {
		return Asset{}, Entry{}, fmt.Errorf("assetcache: accessory %q sin URL", id)
	}
	asset, err := s.Resolve(ctx, u)
	if err != nil {
		return Asset{}, Entry{}, err
	}
	return asset, entry, nil
}

// ResolveEmote resuelve el PNG de un emote bajo demanda.
func (s *Store) ResolveEmote(ctx context.Context, id string) (Asset, Entry, error) {
	entry, ok := s.Lookup(KindEmote, id)
	if !ok {
		return Asset{}, Entry{}, fmt.Errorf("assetcache: emote %q no está en el catálogo", id)
	}
	u := strings.TrimSpace(entry.URL)
	if u == "" {
		return Asset{}, Entry{}, fmt.Errorf("assetcache: emote %q sin URL", id)
	}
	asset, err := s.Resolve(ctx, u)
	if err != nil {
		return Asset{}, Entry{}, err
	}
	return asset, entry, nil
}
