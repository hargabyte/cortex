package diff

import (
	"bytes"
	"encoding/json"
	"fmt"

	"gopkg.in/yaml.v3"
)

type PageOptions struct {
	Offset, MaxBytes int
	Full             bool
}

type Summary struct {
	Scanned  int `json:"files_scanned" yaml:"files_scanned"`
	Changed  int `json:"files_changed" yaml:"files_changed"`
	Added    int `json:"added" yaml:"added"`
	Modified int `json:"modified" yaml:"modified"`
	Removed  int `json:"removed" yaml:"removed"`
}

type ChangePage struct {
	Status     string       `json:"status" yaml:"status"`
	Summary    Summary      `json:"summary" yaml:"summary"`
	Changes    []ScanChange `json:"changes" yaml:"changes"`
	Omitted    int          `json:"omitted,omitempty" yaml:"omitted,omitempty"`
	NextOffset int          `json:"next_offset,omitempty" yaml:"next_offset,omitempty"`
}

// EncodeChanges computes the next page offset for file changes and counts the entire response including metadata and the newline.
// CompareScan sorts by relative path, so clients can continue an unchanged set.
func EncodeChanges(changes []ScanChange, scanned int, opt PageOptions, format string) ([]byte, error) {
	if opt.Offset < 0 || opt.Offset > len(changes) || opt.MaxBytes < 0 {
		return nil, fmt.Errorf("invalid offset or max_bytes for %d changes", len(changes))
	}
	if opt.Full && (opt.MaxBytes != 0 || opt.Offset != 0) {
		return nil, fmt.Errorf("full cannot be combined with paging")
	}
	page := ChangePage{Status: "changes detected since last scan", Summary: Summary{Scanned: scanned, Changed: len(changes)}}
	if len(changes) == 0 {
		page.Status = "no changes detected since last scan"
	}
	for _, c := range changes {
		switch c.Status {
		case "added":
			page.Summary.Added++
		case "removed":
			page.Summary.Removed++
		case "modified":
			page.Summary.Modified++
		}
	}
	encode := func(n int) ([]byte, error) {
		end := opt.Offset + n
		page.Changes = changes[opt.Offset:end]
		if page.Changes == nil {
			page.Changes = []ScanChange{}
		}
		page.Omitted = len(changes) - end
		page.NextOffset = 0
		if page.Omitted > 0 {
			page.NextOffset = end
		}
		if format == "yaml" {
			var out bytes.Buffer
			enc := yaml.NewEncoder(&out)
			enc.SetIndent(2)
			if err := enc.Encode(page); err != nil {
				return nil, err
			}
			return out.Bytes(), enc.Close()
		}
		if format != "json" && format != "jsonl" {
			return nil, fmt.Errorf("choose json or yaml for changes")
		}
		data, err := json.Marshal(page)
		return append(data, '\n'), err
	}
	if opt.Full {
		return encode(len(changes))
	}
	limit := opt.MaxBytes
	if limit == 0 {
		limit = 4096
	}
	remaining := len(changes) - opt.Offset
	lo, hi := min(1, remaining), min(remaining, limit/16)
	best, err := encode(lo)
	if err != nil {
		return nil, err
	}
	if len(best) > limit {
		return nil, fmt.Errorf("increase max_bytes to at least %d", len(best))
	}
	for lo < hi {
		mid := lo + (hi-lo+1)/2
		data, err := encode(mid)
		if err != nil {
			return nil, err
		}
		if len(data) > limit {
			hi = mid - 1
		} else {
			lo = mid
			best = data
		}
	}
	return best, nil
}
