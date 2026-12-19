package metrics

import (
	"os"
	"path/filepath"
)

// One byte per event, local and off by default. Never record task text,
// arguments, project identity, timestamps or source data.
type Event byte

const (
	Discovery Event = 'd'
	Query     Event = 'q'
	Check     Event = 'c'
	Refresh   Event = 'r'
	MCP       Event = 'm'
)
const limit = 1 << 20

func usageFile() string {
	if os.Getenv("CX_USAGE") != "1" {
		return ""
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "cortex", "usage.bin")
}

func Record(event Event) {
	file := usageFile()
	if file == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return
	}
	if st, err := os.Lstat(file); err == nil && (!st.Mode().IsRegular() || st.Size() >= limit) {
		return
	}
	out, err := os.OpenFile(file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer out.Close()
	_, _ = out.Write([]byte{byte(event)})
}

func Usage() map[string]int {
	file := usageFile()
	if file == "" {
		return nil
	}
	counts := map[string]int{}
	if st, err := os.Lstat(file); err != nil || !st.Mode().IsRegular() || st.Size() > limit {
		return counts
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return counts
	}
	names := map[Event]string{Discovery: "discovery", Query: "query", Check: "check", Refresh: "scan_or_refresh", MCP: "mcp"}
	for _, b := range data {
		if name, ok := names[Event(b)]; ok {
			counts[name]++
		}
	}
	return counts
}
