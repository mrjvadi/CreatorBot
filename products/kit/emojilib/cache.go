package emojilib

import (
	"container/list"
	"sync"
	"time"

	"github.com/mrjvadi/products/kit/tgfiles"
)

// A product container is small: both caches are bounded.
const (
	stickersKept   = 3000
	stickerTTL     = time.Hour
	fileCacheBytes = 4 << 20
)

type stickerEntry struct {
	s  tgfiles.Sticker
	at time.Time
}

type stickerCache struct {
	now func() time.Time
	mu  sync.Mutex
	m   map[string]stickerEntry
}

func newStickerCache(now func() time.Time) *stickerCache {
	return &stickerCache{now: now, m: map[string]stickerEntry{}}
}

func (c *stickerCache) get(id string) (tgfiles.Sticker, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[id]
	if !ok || c.now().Sub(e.at) > stickerTTL {
		return tgfiles.Sticker{}, false
	}
	return e.s, true
}

func (c *stickerCache) put(s tgfiles.Sticker) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.m) >= stickersKept {
		clear(c.m)
	}
	c.m[s.CustomEmojiID] = stickerEntry{s: s, at: c.now()}
}

// fileCache is a least-recently-used cache bounded by bytes.
type fileCache struct {
	max  int
	mu   sync.Mutex
	size int
	ll   *list.List
	m    map[string]*list.Element
}

type cached struct {
	key  string
	file File
}

func newFileCache(max int) *fileCache {
	return &fileCache{max: max, ll: list.New(), m: map[string]*list.Element{}}
}

func (c *fileCache) get(key string) (File, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.m[key]
	if !ok {
		return File{}, false
	}
	c.ll.MoveToFront(el)
	return el.Value.(cached).file, true
}

func (c *fileCache) put(key string, f File) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.m[key]; ok || len(f.Data) > c.max/2 {
		return
	}
	c.m[key] = c.ll.PushFront(cached{key: key, file: f})
	c.size += len(f.Data)
	for c.size > c.max {
		last := c.ll.Back()
		gone := c.ll.Remove(last).(cached)
		delete(c.m, gone.key)
		c.size -= len(gone.file.Data)
	}
}
