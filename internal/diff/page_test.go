package diff

import (
	"encoding/json"
	"strconv"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestChangePage(t *testing.T) {
	var rows []ScanChange
	for i := 0; i < 43; i++ {
		rows = append(rows, ScanChange{Path: "café" + strconv.Itoa(i), Status: "added"})
	}
	for _, format := range []string{"json", "yaml"} {
		for offset := 0; offset < len(rows); {
			data, err := EncodeChanges(rows, 50, PageOptions{Offset: offset, MaxBytes: 390}, format)
			if err != nil || len(data) > 390 {
				t.Fatal(err, len(data))
			}
			var p ChangePage
			if format == "yaml" {
				err = yaml.Unmarshal(data, &p)
			} else {
				err = json.Unmarshal(data, &p)
			}
			if err != nil || p.Summary.Added != 43 || len(p.Changes) == 0 {
				t.Fatal(err, p)
			}
			for _, c := range p.Changes {
				if c.Path != rows[offset].Path {
					t.Fatal(c)
				}
				offset++
			}
			if offset < len(rows) && p.NextOffset != offset {
				t.Fatal(p)
			}
		}
	}
	for _, o := range []PageOptions{{Offset: -1}, {Offset: 44}, {MaxBytes: 2}, {Full: true, Offset: 2}} {
		if _, err := EncodeChanges(rows, 50, o, "json"); err == nil {
			t.Fatal(o)
		}
	}
}
