# wal-kv

`wal-kv` is an embeddable, crash-tolerant key/value store for Go programs, plus a
small command line front end. It takes byte-slice keys and byte-slice values,
keeps the whole data set in an in-memory map for reads, and makes every mutation
durable by first appending it to a write-ahead log (WAL) on disk. On restart the
store rebuilds its state by loading the most recent snapshot file and then
replaying the WAL records that were written after that snapshot, so data written
before an unclean shutdown is not lost. Outputs are the queried value (`Get`),
a lexicographically sorted key/value stream (`Iterate`), and the on-disk
artifacts themselves: a directory of numbered WAL segments plus one snapshot
file. Every record and the snapshot body carry a CRC32 checksum, so a truncated
or bit-rotted file is reported as an error instead of being silently accepted.
The store is single-process and single-node; it is not a networked database, it
holds all live values in memory, and it does not provide transactions,
secondary indexes, or range deletes.

## Layout on disk

A database is one directory:

```
mydb/
  snapshot.snap        # gob-encoded map + trailing CRC32 (written by Compact)
  wal/
    00000001.wal       # append-only segments, rotated by size
    00000002.wal
```

Record framing inside a segment is fixed width followed by the payload:

```
[crc32 uint32 BE][length uint32 BE][payload ... length bytes]
```

## Packages

| Package | Responsibility |
| --- | --- |
| `internal/wal` | Append-only record log: framing, CRC verification, streaming reader, size-based segment rotation, corruption detection. |
| `internal/snapshot` | Serialize the full key/value map with `encoding/gob`, append a trailing CRC32, write atomically via a temp file + rename, and read it back with verification. |
| `internal/engine` | The store itself: load snapshot, replay WAL, then serve `Put` / `Get` / `Delete` / `Iterate`, and fold the log into a new snapshot with `Compact`. |

## Build and test

```bash
go build ./...
go test ./...
go vet ./...
```

Everything is standard library only, so no network access is needed.

## Command line usage

```
wal-kv --db <path> <put|get|del|compact|list> [key] [value]
```

Flags may also appear after the sub-command; they are normalised before parsing.

```bash
# write two keys
go run . --db /tmp/mydb put alpha 1
go run . --db /tmp/mydb put beta 2

# read one back
go run . --db /tmp/mydb get alpha
# -> 1

# sorted dump of everything
go run . --db /tmp/mydb list
# -> alpha	1
# -> beta	2

# delete a key
go run . --db /tmp/mydb del alpha

# fold the WAL into a fresh snapshot and truncate the log
go run . --db /tmp/mydb compact
# -> OK compact keys=1 wal_records=0 segments=1

# optional: smaller WAL segments to see rotation
go run . --db /tmp/mydb --seg 4096 put gamma 3
```

`get` exits non-zero when the key is absent. All other commands print a short
confirmation line on success and write diagnostics to stderr on failure.

## Runnable example

`example/demo` is a self-contained program that creates a temporary database,
writes records, reopens it to show WAL replay, compacts, and prints the sorted
contents:

```bash
go run ./example/demo
```

## Library usage

```go
db, err := engine.Open("/tmp/mydb")
if err != nil {
	return err
}
defer db.Close()

if err := db.Put([]byte("alpha"), []byte("1")); err != nil {
	return err
}
if v, ok := db.Get([]byte("alpha")); ok {
	fmt.Printf("alpha=%s\n", v)
}
if err := db.Compact(); err != nil {
	return err
}
err = db.Iterate(func(k, v []byte) error {
	fmt.Printf("%s=%s\n", k, v)
	return nil
})
```

## Durability notes

* `Put` and `Delete` append to the WAL before touching the in-memory map, so a
  crash after the append is recoverable and a crash before it leaves the store
  unchanged.
* `Sync` forces the active segment to stable storage; `Close` syncs and releases
  the file handle.
* `Compact` writes the snapshot first and only truncates the WAL once the
  snapshot has been renamed into place.
* A corrupt WAL record or snapshot surfaces as `wal.ErrCorruptRecord` /
  `snapshot.ErrCorruptSnapshot` from `Open`, never as a panic.

## License

MIT, see [LICENSE](LICENSE).
