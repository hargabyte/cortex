package store

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// Deliberately opt-in. This creates large disposable databases and never
// adds an experimental index to a Cortex project.
func TestVectorExperiment(t *testing.T) {
	if os.Getenv("CX_VECTOR_EXPERIMENT") != "1" {
		t.Skip("set CX_VECTOR_EXPERIMENT=1 to run the storage experiment")
	}
	for _, n := range []int{10000, 100000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			root := t.TempDir()
			db, err := Open(root)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			exec := func(sql string, args ...any) {
				t.Helper()
				if _, err := db.DB().Exec(sql, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec("CREATE TABLE probe (id INT PRIMARY KEY, v VECTOR(384) NOT NULL)")
			rng := rand.New(rand.NewSource(42))
			vector := func() []float32 {
				v := make([]float32, 384)
				var sum float64
				for i := range v {
					v[i] = float32(rng.NormFloat64())
					sum += float64(v[i] * v[i])
				}
				for i := range v {
					v[i] /= float32(math.Sqrt(sum))
				}
				return v
			}
			data := make([][]float32, n)
			start := time.Now()
			for i := 0; i < n; i += 1000 {
				tx, err := db.DB().Begin()
				if err != nil {
					t.Fatal(err)
				}
				stmt, err := tx.Prepare("INSERT INTO probe VALUES (?,VEC_FromText(?))")
				if err != nil {
					tx.Rollback()
					t.Fatal(err)
				}
				for j := i; j < i+1000; j++ {
					v := vector()
					data[j] = v
					payload, _ := json.Marshal(v)
					if _, err := stmt.Exec(j, string(payload)); err != nil {
						stmt.Close()
						tx.Rollback()
						t.Fatal(err)
					}
				}
				stmt.Close()
				if err := tx.Commit(); err != nil {
					t.Fatal(err)
				}
				if i%10000 == 0 {
					t.Logf("wrote %d rows", i+1000)
				}
			}
			size := func() int64 {
				var total int64
				err := filepath.Walk(root, func(_ string, info os.FileInfo, err error) error {
					if err != nil {
						return err
					}
					total += info.Size()
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
				return total
			}
			t.Logf("insert=%v bytes=%d", time.Since(start), size())
			start = time.Now()
			exec("CREATE VECTOR INDEX probe_vec ON probe(v)")
			ref, err := db.DoltCommit("indexed")
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("index=%v bytes=%d", time.Since(start), size())
			var hits int
			var exact, indexed []time.Duration
			for k := 0; k < 30; k++ {
				v := vector()
				raw, _ := json.Marshal(v)
				// Use a literal generated exclusively from random floats, matching the
				// indexable form in this pinned engine.
				query := "SELECT id FROM probe ORDER BY VEC_DISTANCE('" + string(raw) + "', v) LIMIT 10"
				if k == 0 {
					plan, err := db.DB().Query("EXPLAIN FORMAT=TREE " + query)
					if err != nil {
						t.Fatal(err)
					}
					var indexed bool
					for plan.Next() {
						var line string
						if err := plan.Scan(&line); err != nil {
							t.Fatal(err)
						}
						if strings.Contains(line, "IndexedTableAccess") {
							indexed = true
						}
					}
					plan.Close()
					if !indexed {
						t.Fatal("index not used")
					}
				}
				start = time.Now()
				// Use in-memory exact cosine as a conservative reference, without the
				// additional JSON read and decoding costs of a cold production scan.
				var best [10]float64
				var ids [10]int
				for i := range best {
					best[i] = -2
				}
				for i, w := range data {
					score := cosineSimilarity(v, w)
					if score <= best[9] {
						continue
					}
					pos := sort.Search(10, func(j int) bool { return best[j] < score })
					copy(best[pos+1:], best[pos:])
					copy(ids[pos+1:], ids[pos:])
					best[pos] = score
					ids[pos] = i
				}
				exact = append(exact, time.Since(start))
				start = time.Now()
				rows, err := db.DB().Query(query)
				if err != nil {
					t.Fatal(err)
				}
				for rows.Next() {
					var id int
					if err := rows.Scan(&id); err != nil {
						t.Fatal(err)
					}
					for _, match := range ids {
						if match == id {
							hits++
							break
						}
					}
				}
				if err := rows.Err(); err != nil {
					t.Fatal(err)
				}
				rows.Close()
				indexed = append(indexed, time.Since(start))
			}
			p95 := func(samples []time.Duration) time.Duration {
				sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
				return samples[28]
			}
			t.Logf("n=%d recall=%.4f exactP95=%v indexP95=%v", n, float64(hits)/300, p95(exact), p95(indexed))
			start = time.Now()
			raw, _ := json.Marshal(vector())
			exec("UPDATE probe SET v=VEC_FromText(?) WHERE id=1", string(raw))
			exec("DELETE FROM probe WHERE id=0")
			var count int
			if err := db.DB().QueryRow("SELECT COUNT(*) FROM probe AS OF '" + ref + "' WHERE id=0").Scan(&count); err != nil || count != 1 {
				t.Fatal(count, err)
			}
			if err := db.DB().QueryRow("SELECT COUNT(*) FROM probe WHERE id=0").Scan(&count); err != nil || count != 0 {
				t.Fatal(count, err)
			}
			t.Logf("update, removal and history check=%v", time.Since(start))
		})
	}
}
