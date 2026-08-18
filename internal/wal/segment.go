package wal

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Segment naming.
//
// Segments are numbered from 1 and zero padded to a fixed width so that plain
// lexicographic ordering of the file names is also numeric ordering. That lets
// the reader replay segments in write order without parsing every name.
const (
	segmentExt   = ".wal"
	segmentDigit = 8
	firstSegment = 1
)

// segmentName renders the file name for segment index idx, e.g. 00000003.wal.
func segmentName(idx int) string {
	return fmt.Sprintf("%0*d%s", segmentDigit, idx, segmentExt)
}

// segmentPath returns the absolute path of segment idx inside dir.
func segmentPath(dir string, idx int) string {
	return filepath.Join(dir, segmentName(idx))
}

// segmentIndex parses the numeric index out of a segment file name. It returns
// an error for names that do not follow the naming scheme so that unrelated
// files in the directory cannot be mistaken for log segments.
func segmentIndex(name string) (int, error) {
	if !strings.HasSuffix(name, segmentExt) {
		return 0, fmt.Errorf("wal: %q is not a segment file", name)
	}
	stem := strings.TrimSuffix(name, segmentExt)
	if stem == "" {
		return 0, fmt.Errorf("wal: %q has no segment index", name)
	}
	idx, err := strconv.Atoi(stem)
	if err != nil {
		return 0, fmt.Errorf("wal: %q has a non-numeric segment index: %w", name, err)
	}
	if idx < firstSegment {
		return 0, fmt.Errorf("wal: %q has a segment index below %d", name, firstSegment)
	}
	return idx, nil
}

// segmentFiles lists the log segments in dir, sorted in ascending write order.
// Files that do not match the segment naming scheme are ignored, and a missing
// directory yields an empty list rather than an error so that callers can treat
// "no directory yet" and "no records yet" the same way.
func segmentFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if _, err := segmentIndex(entry.Name()); err != nil {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)

	paths := make([]string, len(names))
	for i, name := range names {
		paths[i] = filepath.Join(dir, name)
	}
	return paths, nil
}

// segmentBytes sums the on-disk size of every segment in dir. It is used to
// derive the logical offset of the next record after reopening an existing log.
func segmentBytes(dir string) (int64, error) {
	paths, err := segmentFiles(dir)
	if err != nil {
		return 0, err
	}
	var total int64
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return 0, err
		}
		total += info.Size()
	}
	return total, nil
}

// highestSegment returns the index of the newest segment in dir, or
// firstSegment when the directory holds no segments yet.
func highestSegment(dir string) (int, error) {
	paths, err := segmentFiles(dir)
	if err != nil {
		return 0, err
	}
	if len(paths) == 0 {
		return firstSegment, nil
	}
	return segmentIndex(filepath.Base(paths[len(paths)-1]))
}
