package drive

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"
)

// Private files live under this prefix in the bucket. A firewall rule on the
// bucket's public domain blocks it, so only signed links (made by the drive)
// can read them. The drive hides the prefix: a file's "logical" key is its
// path as shown, and its "storage" key is where it actually is in R2.
const privatePrefix = "_private/"

func toLogical(storage string) (logical string, private bool) {
	if strings.HasPrefix(storage, privatePrefix) {
		return storage[len(privatePrefix):], true
	}
	return storage, false
}

func toStorage(logical string, private bool) string {
	if private {
		return privatePrefix + logical
	}
	return logical
}

// R2 lists 1,000 keys at a time, each page needing the last one's, so a big bucket
// is listed as several ranges at once. Loft names files randomly, which spreads
// them evenly over these. The drive's own data (thumbnails, mostly) is left out.
var listRanges = []KeyRange{
	{"", "8"}, {"8", "G"}, {"G", "O"}, {"O", "W"}, {"W", privatePrefix + driveDataDir},
	{privatePrefix + driveDataDir + "\U0010FFFF", "h"}, {"h", "p"}, {"p", "x"}, {"x", ""},
}

// Entry is one stored object seen through the drive.
type Entry struct {
	Logical string
	Private bool
	Object  Object // Object.Key is the storage key
}

// Index keeps the whole bucket listing in memory. Browsing, sorting and search
// happen against it (in the browser), so R2 is only listed when the copy is stale.
// Changes made through the drive update it directly; uploads from elsewhere (the
// menu bar app) show up at the next refresh.
type Index struct {
	r2 *R2

	refresh sync.Mutex // one listing at a time

	mu       sync.RWMutex
	objects  map[string]Object // by storage key
	loadedAt time.Time
	changes  int
}

func NewIndex(r2 *R2) *Index {
	return &Index{r2: r2, objects: map[string]Object{}}
}

// Refresh lists the bucket if the copy is older than maxAge.
func (ix *Index) Refresh(ctx context.Context, maxAge time.Duration) error {
	if ix.age() <= maxAge {
		return nil
	}
	ix.refresh.Lock()
	defer ix.refresh.Unlock()
	// Another request may have refreshed while this one waited.
	if ix.age() <= maxAge {
		return nil
	}
	ix.mu.RLock()
	before := ix.changes
	ix.mu.RUnlock()
	list, err := ix.r2.List(ctx, listRanges)
	if err != nil {
		return err
	}
	m := make(map[string]Object, len(list))
	for _, o := range list {
		m[o.Key] = o
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.objects, ix.loadedAt = m, time.Now()
	if ix.changes != before {
		ix.loadedAt = time.Time{} // the listing may predate a change, so don't reuse it
	}
	return nil
}

// Snapshot returns every object under its logical key, with P set for private
// ones, listing the bucket first if the copy is older than maxAge.
func (ix *Index) Snapshot(ctx context.Context, maxAge time.Duration) ([]Object, error) {
	if err := ix.Refresh(ctx, maxAge); err != nil {
		return nil, err
	}
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	out := make([]Object, 0, len(ix.objects))
	for _, o := range ix.objects {
		logical, private := toLogical(o.Key)
		if logical == "" || private && strings.HasPrefix(logical, driveDataDir) {
			continue // the private area's folder marker, and the drive's own data
		}
		o.Key, o.Private = logical, private
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (ix *Index) age() time.Duration {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	if ix.loadedAt.IsZero() {
		return time.Duration(1<<63 - 1)
	}
	return time.Since(ix.loadedAt)
}

// Find returns the objects stored for a logical key: normally one, public or private.
func (ix *Index) Find(logical string) []Entry {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	var out []Entry
	for _, private := range []bool{false, true} {
		if o, ok := ix.objects[toStorage(logical, private)]; ok {
			out = append(out, Entry{logical, private, o})
		}
	}
	return out
}

func (ix *Index) Exists(logical string) bool { return len(ix.Find(logical)) > 0 }

func (ix *Index) Put(o Object) {
	ix.mu.Lock()
	ix.objects[o.Key] = o
	ix.changes++
	ix.mu.Unlock()
}

func (ix *Index) Remove(storageKey string) {
	ix.mu.Lock()
	delete(ix.objects, storageKey)
	ix.changes++
	ix.mu.Unlock()
}

// Expand turns a selection of logical keys into stored objects: a key ending in
// "/" stands for that folder and everything in it, public and private.
func (ix *Index) Expand(keys []string) []Entry {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	seen := map[string]bool{}
	var out []Entry
	for _, k := range keys {
		var matched []Entry
		for storage, o := range ix.objects {
			logical, private := toLogical(storage)
			if logical == k || strings.HasSuffix(k, "/") && strings.HasPrefix(logical, k) {
				matched = append(matched, Entry{logical, private, o})
			}
		}
		sort.Slice(matched, func(i, j int) bool { return matched[i].Object.Key < matched[j].Object.Key })
		for _, e := range matched {
			if !seen[e.Object.Key] {
				seen[e.Object.Key] = true
				out = append(out, e)
			}
		}
	}
	return out
}

// Get looks up one object by storage key.
func (ix *Index) Get(storageKey string) (Object, bool) {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	o, ok := ix.objects[storageKey]
	return o, ok
}
