// Command wal-kv is a thin command line front end for the wal-kv store.
//
// Usage:
//
//	wal-kv --db <path> <put|get|del|compact|list> [key] [value]
//
// All behaviour lives in the internal packages; this file only normalises the
// argument list, parses flags, opens the store and forwards one call.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"wal-kv/internal/engine"
)

// valueFlags are the flags that consume the following argument when they are
// written in the separated form (`--db path` rather than `--db=path`). The
// reordering pass needs to know this so it keeps a flag and its value together.
var valueFlags = map[string]bool{
	"db":  true,
	"seg": true,
}

const usageText = `wal-kv - key/value store with a write-ahead log and snapshots

Usage:
  wal-kv --db <path> <command> [args]

Commands:
  put <key> <value>   append a mutation and store the value
  get <key>           print the value for key, exit 1 if absent
  del <key>           remove key
  list                print every key and value, sorted by key
  compact             write a snapshot and truncate the write-ahead log

Flags:
  --db <path>         store directory (required, created if missing)
  --seg <bytes>       maximum WAL segment size before rotation

Flags may appear before or after the command.
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "wal-kv:", err)
		os.Exit(1)
	}
}

// run parses args, opens the store and dispatches a single command.
func run(args []string) error {
	fs := flag.NewFlagSet("wal-kv", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usageText) }

	dbPath := fs.String("db", "", "store directory")
	segSize := fs.Int64("seg", 0, "maximum WAL segment size in bytes")

	// flag.FlagSet.Parse stops at the first argument that is not a flag, so a
	// command line such as `wal-kv put k v --db /tmp/x` would leave --db unset.
	// Hoisting the known flags in front of the positional arguments first makes
	// both orderings behave the same.
	if err := fs.Parse(hoistFlags(args, valueFlags)); err != nil {
		return err
	}

	if *dbPath == "" {
		fs.Usage()
		return errors.New("missing required flag: --db <path>")
	}

	positional := fs.Args()
	if len(positional) == 0 {
		fs.Usage()
		return errors.New("missing command: expected put, get, del, list or compact")
	}
	command, commandArgs := positional[0], positional[1:]

	var opts []engine.Option
	if *segSize > 0 {
		opts = append(opts, engine.WithMaxSegmentSize(*segSize))
	}

	store, err := engine.Open(*dbPath, opts...)
	if err != nil {
		return err
	}
	defer store.Close()

	return dispatch(store, command, commandArgs)
}

// dispatch forwards one command to the store and prints its result.
func dispatch(store *engine.Engine, command string, args []string) error {
	switch command {
	case "put":
		return cmdPut(store, args)
	case "get":
		return cmdGet(store, args)
	case "del":
		return cmdDelete(store, args)
	case "list":
		return cmdList(store, args)
	case "compact":
		return cmdCompact(store, args)
	default:
		return fmt.Errorf("unknown command %q: expected put, get, del, list or compact", command)
	}
}

func cmdPut(store *engine.Engine, args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("put needs <key> <value>, got %d argument(s)", len(args))
	}
	if err := store.Put([]byte(args[0]), []byte(args[1])); err != nil {
		return err
	}
	fmt.Printf("OK put %s\n", args[0])
	return nil
}

func cmdGet(store *engine.Engine, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("get needs <key>, got %d argument(s)", len(args))
	}
	value, ok := store.Get([]byte(args[0]))
	if !ok {
		return fmt.Errorf("key not found: %s", args[0])
	}
	fmt.Printf("%s\n", value)
	return nil
}

func cmdDelete(store *engine.Engine, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("del needs <key>, got %d argument(s)", len(args))
	}
	if err := store.Delete([]byte(args[0])); err != nil {
		return err
	}
	fmt.Printf("OK del %s\n", args[0])
	return nil
}

func cmdList(store *engine.Engine, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("list takes no arguments, got %d", len(args))
	}
	return store.Iterate(func(key, value []byte) error {
		fmt.Printf("%s\t%s\n", key, value)
		return nil
	})
}

func cmdCompact(store *engine.Engine, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("compact takes no arguments, got %d", len(args))
	}
	if err := store.Compact(); err != nil {
		return err
	}
	stats := store.Stats()
	fmt.Printf("OK compact keys=%d wal_records=%d segments=%d\n",
		stats.Keys, stats.WALRecords, stats.Segments)
	return nil
}

// hoistFlags returns args reordered so that every recognised flag, together with
// its value, precedes the positional arguments. Their relative order within each
// group is preserved.
//
// Only names listed in known are treated as flags, so a positional argument that
// merely starts with a dash (a value such as "-3") stays where it is.
func hoistFlags(args []string, known map[string]bool) []string {
	flags := make([]string, 0, len(args))
	positional := make([]string, 0, len(args))

	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, hasValue, isFlag := flagName(arg)
		if !isFlag || !known[name] {
			positional = append(positional, arg)
			continue
		}

		flags = append(flags, arg)
		if !hasValue && known[name] && i+1 < len(args) {
			flags = append(flags, args[i+1])
			i++
		}
	}
	return append(flags, positional...)
}

// flagName splits an argument into its flag name and reports whether it looks
// like a flag at all and whether the value was attached with "=".
func flagName(arg string) (name string, hasValue bool, isFlag bool) {
	if len(arg) < 2 || arg[0] != '-' || arg == "--" {
		return "", false, false
	}
	trimmed := strings.TrimLeft(arg, "-")
	if trimmed == "" {
		return "", false, false
	}
	if eq := strings.IndexByte(trimmed, '='); eq >= 0 {
		return trimmed[:eq], true, true
	}
	return trimmed, false, true
}
