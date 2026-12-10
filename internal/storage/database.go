package storage

import (
	"context"
	"sync"
)

// Database owns shared credentials and social data and hands each title a
// Store whose gameplay data is permanently scoped to it.
type Database interface {
	ForGame(key string) Store
	// BackfillLogins gives accounts created before login ids existed the ids
	// rule derives from their name. An id another account holds stays with it.
	BackfillLogins(ctx context.Context, rule LoginRule) (int, error)
	Close()
}

type MemoryDB struct {
	mu     sync.Mutex
	games  map[string]*Memory
	shared *memShared
}

func NewMemoryDB() *MemoryDB {
	return &MemoryDB{games: map[string]*Memory{}, shared: newMemShared()}
}

func (d *MemoryDB) ForGame(key string) Store {
	if key == "" {
		panic("storage: empty game scope")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.games[key] == nil {
		d.games[key] = newMemory(key, d.shared)
		d.games[key].database = d
	}
	return d.games[key]
}

func (d *MemoryDB) BackfillLogins(_ context.Context, rule LoginRule) (int, error) {
	return d.shared.backfillLogins(rule), nil
}

func (d *MemoryDB) Close() {}

func (d *MemoryDB) deleteAccount(id uint64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.shared.deleteAccount(id)
	for _, s := range d.games {
		s.deleteGameData(id)
	}
	return nil
}
