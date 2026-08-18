// Package config defines runtime configuration for the wal-kv engine.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// ErrInvalid is returned for invalid configuration values.
var ErrInvalid = errors.New("config: invalid")

// Config holds all tunable engine parameters.
type Config struct {
	// MaxSegmentSize is the WAL segment rotation threshold in bytes.
	MaxSegmentSize int64 `json:"max_segment_size"`
	// SyncOnWrite forces fsync after every WAL append.
	SyncOnWrite bool `json:"sync_on_write"`
	// CompactSegments triggers compaction at this segment count.
	CompactSegments int `json:"compact_segments"`
	// CompactInterval is the maximum time between compactions.
	CompactInterval time.Duration `json:"compact_interval"`
	// CacheSize is the LRU read cache capacity.
	CacheSize int `json:"cache_size"`
	// BloomExpectedKeys sizes the bloom filter.
	BloomExpectedKeys int `json:"bloom_expected_keys"`
	// BloomFPRate is the target false positive rate.
	BloomFPRate float64 `json:"bloom_fp_rate"`
	// ReadOnly opens the engine without write permission.
	ReadOnly bool `json:"read_only"`
}

// Default returns sensible production defaults.
func Default() Config {
	return Config{
		MaxSegmentSize:    32 << 20,
		SyncOnWrite:       false,
		CompactSegments:   10,
		CompactInterval:   30 * time.Minute,
		CacheSize:         4096,
		BloomExpectedKeys: 100_000,
		BloomFPRate:       0.01,
		ReadOnly:          false,
	}
}

// Validate checks field constraints.
func (c *Config) Validate() error {
	if c.MaxSegmentSize < 0 {
		return fmt.Errorf("%w: max_segment_size negative", ErrInvalid)
	}
	if c.CompactSegments < 0 {
		return fmt.Errorf("%w: compact_segments negative", ErrInvalid)
	}
	if c.CacheSize < 0 {
		return fmt.Errorf("%w: cache_size negative", ErrInvalid)
	}
	if c.BloomFPRate < 0 || c.BloomFPRate > 1 {
		return fmt.Errorf("%w: bloom_fp_rate out of [0,1]", ErrInvalid)
	}
	return nil
}

// Save writes the config as JSON to dir/config.json.
func (c *Config) Save(dir string) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "config.json"), data, 0o644)
}

// Load reads config from dir/config.json. Returns Default() if the file is
// missing.
func Load(dir string) (Config, error) {
	path := filepath.Join(dir, "config.json")
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Default(), nil
		}
		return Config{}, err
	}
	defer f.Close()
	return ReadFrom(f)
}

// ReadFrom decodes a config from a reader.
func ReadFrom(r io.Reader) (Config, error) {
	var c Config
	if err := json.NewDecoder(r).Decode(&c); err != nil {
		return Config{}, err
	}
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}
