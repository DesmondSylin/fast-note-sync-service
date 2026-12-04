package systemsync

import (
	"sort"
	"sync"
)

type blobKey struct {
	uid  int64
	hash string
}
type lockEntry struct {
	mutex sync.Mutex
	refs  int
}

// BlobLocks shares one lock per user and hash across upload, commit and GC.
type BlobLocks struct {
	mutex   sync.Mutex
	entries map[blobKey]*lockEntry
}

func (l *BlobLocks) Lock(uid int64, hashes []string) func() {
	unique := map[string]bool{}
	keys := []string{}
	for _, hash := range hashes {
		if !unique[hash] {
			unique[hash] = true
			keys = append(keys, hash)
		}
	}
	sort.Strings(keys)
	entries := make([]*lockEntry, len(keys))
	l.mutex.Lock()
	if l.entries == nil {
		l.entries = map[blobKey]*lockEntry{}
	}
	for i, hash := range keys {
		key := blobKey{uid, hash}
		entry := l.entries[key]
		if entry == nil {
			entry = &lockEntry{}
			l.entries[key] = entry
		}
		entry.refs++
		entries[i] = entry
	}
	l.mutex.Unlock()
	for _, entry := range entries {
		entry.mutex.Lock()
	}
	return func() {
		for i := len(entries) - 1; i >= 0; i-- {
			entries[i].mutex.Unlock()
		}
		l.mutex.Lock()
		defer l.mutex.Unlock()
		for i, hash := range keys {
			entries[i].refs--
			if entries[i].refs == 0 {
				delete(l.entries, blobKey{uid, hash})
			}
		}
	}
}
