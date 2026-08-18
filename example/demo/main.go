// Command demo exercises the wal-kv store end to end without touching the
// network: it creates a temporary store, writes records, reopens it to show that
// the write-ahead log is replayed, compacts, writes more, reopens again and
// prints the sorted contents.
//
// Run it with:
//
//	go run ./example/demo
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"wal-kv/internal/engine"
)

func main() {
	if err := demo(); err != nil {
		fmt.Fprintln(os.Stderr, "demo:", err)
		os.Exit(1)
	}
}

func demo() error {
	root, err := os.MkdirTemp("", "wal-kv-demo-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)

	dbPath := filepath.Join(root, "mydb")
	fmt.Printf("store directory: %s\n\n", dbPath)

	seeds := map[string]string{
		"fruit:apple":  "green",
		"fruit:banana": "yellow",
		"fruit:cherry": "red",
		"veg:carrot":   "orange",
		"veg:pea":      "green",
	}

	// Phase 1: write the seed data, then close without compacting so that
	// everything still lives in the write-ahead log.
	if err := writeSeeds(dbPath, seeds); err != nil {
		return err
	}

	// Phase 2: reopen. There is no snapshot yet, so the state has to come from
	// replaying the log.
	store, err := engine.Open(dbPath)
	if err != nil {
		return err
	}
	stats := store.Stats()
	fmt.Printf("after reopen: keys=%d replayed_wal_records=%d has_snapshot=%v\n",
		stats.Keys, stats.WALRecords, stats.HasSnapshot)

	// Phase 3: fold the log into a snapshot, so the next open replays nothing.
	if err := store.Compact(); err != nil {
		store.Close()
		return err
	}
	stats = store.Stats()
	fmt.Printf("after compact: keys=%d wal_records=%d segments=%d has_snapshot=%v\n",
		stats.Keys, stats.WALRecords, stats.Segments, stats.HasSnapshot)

	// Phase 4: mutate again; these changes land in the fresh log on top of the
	// snapshot.
	if err := store.Put([]byte("veg:pea"), []byte("bright-green")); err != nil {
		store.Close()
		return err
	}
	if err := store.Delete([]byte("fruit:banana")); err != nil {
		store.Close()
		return err
	}
	stats = store.Stats()
	fmt.Printf("after 2 more mutations: keys=%d wal_records=%d\n\n",
		stats.Keys, stats.WALRecords)
	if err := store.Close(); err != nil {
		return err
	}

	// Phase 5: reopen once more and print the merged result.
	final, err := engine.Open(dbPath)
	if err != nil {
		return err
	}
	defer final.Close()

	fmt.Println("final contents, sorted by key:")
	if err := final.Iterate(func(key, value []byte) error {
		fmt.Printf("  %-14s %s\n", key, value)
		return nil
	}); err != nil {
		return err
	}

	stats = final.Stats()
	fmt.Printf("\nfinal: keys=%d replayed_wal_records=%d wal_bytes=%d\n",
		stats.Keys, stats.WALRecords, stats.WALBytes)

	if _, ok := final.Get([]byte("fruit:banana")); ok {
		return fmt.Errorf("deleted key survived recovery")
	}
	return nil
}

// writeSeeds opens the store, writes every seed record in sorted key order and
// closes it again without compacting.
func writeSeeds(dbPath string, seeds map[string]string) error {
	store, err := engine.Open(dbPath)
	if err != nil {
		return err
	}

	keys := make([]string, 0, len(seeds))
	for k := range seeds {
		keys = append(keys, k)
	}

	for _, k := range keys {
		if err := store.Put([]byte(k), []byte(seeds[k])); err != nil {
			store.Close()
			return err
		}
	}

	stats := store.Stats()
	fmt.Printf("wrote %d records, wal_records=%d has_snapshot=%v\n",
		len(keys), stats.WALRecords, stats.HasSnapshot)
	return store.Close()
}
