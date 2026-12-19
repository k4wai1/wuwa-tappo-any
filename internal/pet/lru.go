package pet

import (
	"container/list"
	"image"
	"sync"
)

const (
	// DefaultMaxEntries y DefaultMaxBytes acotan la caché de imágenes
	// decodificadas en memoria (p. ej. capas y emotes visibles).
	DefaultMaxEntries = 96
	DefaultMaxBytes   = 64 << 20 // 64 MiB
)

type cacheEntry struct {
	key   string
	img   image.Image
	bytes int64
}

// Cache es una caché LRU acotada por número de entradas y por bytes. Es segura
// para uso concurrente y no decodifica imágenes por sí misma.
type Cache struct {
	mu         sync.Mutex
	maxEntries int
	maxBytes   int64
	ll         *list.List
	items      map[string]*list.Element
	bytes      int64
}

// NewCache crea una caché LRU. Límites <= 0 usan los valores por defecto.
func NewCache(maxEntries int, maxBytes int64) *Cache {
	if maxEntries <= 0 {
		maxEntries = DefaultMaxEntries
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	return &Cache{
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		ll:         list.New(),
		items:      make(map[string]*list.Element),
	}
}

// Put inserta o actualiza una imagen y la marca como usada recientemente.
// Devuelve false si la imagen es nil o supera por sí sola maxBytes.
func (c *Cache) Put(key string, img image.Image, sizeBytes int64) bool {
	if img == nil || key == "" {
		return false
	}
	if sizeBytes < 0 {
		sizeBytes = 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if sizeBytes > c.maxBytes {
		c.removeLocked(key)
		return false
	}
	if el, ok := c.items[key]; ok {
		ent := el.Value.(*cacheEntry)
		c.bytes -= ent.bytes
		ent.img = img
		ent.bytes = sizeBytes
		c.bytes += sizeBytes
		c.ll.MoveToFront(el)
	} else {
		el := c.ll.PushFront(&cacheEntry{key: key, img: img, bytes: sizeBytes})
		c.items[key] = el
		c.bytes += sizeBytes
	}
	for (c.ll.Len() > c.maxEntries || c.bytes > c.maxBytes) && c.ll.Len() > 1 {
		c.evictOldestLocked()
	}
	// Si sólo queda la entrada recién insertada y aun así excede maxBytes
	// (imposible por el chequeo inicial), se expulsa también.
	if c.bytes > c.maxBytes || c.ll.Len() > c.maxEntries {
		c.evictOldestLocked()
	}
	return true
}

// Get devuelve la imagen y la promueve a lo más reciente de la LRU.
func (c *Cache) Get(key string) (image.Image, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if !ok {
		return nil, false
	}
	c.ll.MoveToFront(el)
	return el.Value.(*cacheEntry).img, true
}

// Peek devuelve la imagen sin alterar el orden LRU.
func (c *Cache) Peek(key string) (image.Image, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if !ok {
		return nil, false
	}
	return el.Value.(*cacheEntry).img, true
}

// Remove elimina una entrada si existe.
func (c *Cache) Remove(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.removeLocked(key)
}

func (c *Cache) removeLocked(key string) {
	if el, ok := c.items[key]; ok {
		c.removeElementLocked(el)
	}
}

func (c *Cache) evictOldestLocked() {
	el := c.ll.Back()
	if el == nil {
		return
	}
	c.removeElementLocked(el)
}

func (c *Cache) removeElementLocked(el *list.Element) {
	ent := el.Value.(*cacheEntry)
	delete(c.items, ent.key)
	c.bytes -= ent.bytes
	c.ll.Remove(el)
}

// Clear vacía la caché.
func (c *Cache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ll.Init()
	c.items = make(map[string]*list.Element)
	c.bytes = 0
}

// Len devuelve el número de entradas actuales.
func (c *Cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}

// Bytes devuelve la suma de tamaños registrados.
func (c *Cache) Bytes() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bytes
}

// Limits devuelve los límites configurados.
func (c *Cache) Limits() (maxEntries int, maxBytes int64) {
	return c.maxEntries, c.maxBytes
}
