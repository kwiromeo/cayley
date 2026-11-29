//go:build cgo

package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"testing"

	"github.com/cayleygraph/quad"
	sqlite3 "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"

	"github.com/cayleygraph/cayley/graph"
	csql "github.com/cayleygraph/cayley/graph/sql"
)

type trialWork struct {
	name string
	size int
}

const trialGraphSize = 100_000

var trialWorkloads = []trialWork{
	{"insert-1", 1}, {"insert-100", 100}, {"insert-1000", 1000}, {"delete", 100},
	{"traverse", 0}, {"lookup", 0}, {"page-cold", 100}, {"page-warm", 100},
}

func trialQuad(i int) quad.Quad {
	q := quad.Make(quad.IRI(fmt.Sprintf("s%d", i%1000/((i%10)+1))), quad.IRI("predicate"), quad.String(fmt.Sprintf("object-%d", i)), nil)
	if i%3 == 0 {
		q.Label = quad.IRI("label")
	}
	return q
}

func trialDeltas(start, n int, action graph.Procedure) []graph.Delta {
	out := make([]graph.Delta, n)
	for i := range out {
		out[i] = graph.Delta{Quad: trialQuad(start + i), Action: action}
	}
	return out
}

func trialStore(t testing.TB, typ, path string) graph.QuadStore {
	t.Helper()
	qs, err := csql.New(typ, "file:"+path+"?_loc=UTC", nil)
	require.NoError(t, err)
	return qs
}

func trialDB(t testing.TB, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite3-regexp", "file:"+path+"?_loc=UTC")
	require.NoError(t, err)
	return db
}

func trialSeed(t *testing.T, variant string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), variant+".db")
	require.NoError(t, csql.Init(Type, "file:"+path+"?_loc=UTC", nil))
	db := trialDB(t, path)
	switch variant {
	case "no-spo":
		_, err := db.Exec("DROP INDEX spo_index")
		require.NoError(t, err)
	case "without-rowid":
		var ddl string
		require.NoError(t, db.QueryRow("SELECT sql FROM sqlite_schema WHERE name = 'nodes'").Scan(&ddl))
		_, err := db.Exec("DROP TABLE nodes")
		require.NoError(t, err)
		_, err = db.Exec(ddl + " WITHOUT ROWID")
		require.NoError(t, err)
	}
	require.NoError(t, db.Close())
	qs := trialStore(t, Type, path)
	for start := 0; start < trialGraphSize; start += 1000 {
		require.NoError(t, qs.ApplyDeltas(trialDeltas(start, 1000, graph.Add), graph.IgnoreOpts{}))
	}
	require.NoError(t, qs.Close())
	return path
}

// Run with CAYLEY_SQLITE_TRIAL=1 go test ./graph/sql/sqlite -run '^TestSQLiteTrials$' -benchtime=30x -v
// Set CAYLEY_SQLITE_CONFIRM to a candidate name to repeat its comparisons ten times.
func TestSQLiteTrials(t *testing.T) {
	if os.Getenv("CAYLEY_SQLITE_TRIAL") != "1" {
		t.Skip("set CAYLEY_SQLITE_TRIAL=1 to run the SQLite performance trials")
	}
	sqliteVersion, _, _ := sqlite3.Version()
	t.Logf("Go %s, SQLite %s", runtime.Version(), sqliteVersion)
	const batchType = "sqlite-trial-batched"
	batch := registration()
	batch.RunTx = trialBatchTx
	csql.Register(batchType, batch)
	baseline := trialSeed(t, "baseline")
	checkBatchRollback(t, baseline, batchType)

	confirm := os.Getenv("CAYLEY_SQLITE_CONFIRM")
	candidates := []struct {
		name  string
		works []trialWork
	}{
		{"no-spo", trialWorkloads[:5]},
		{"batch-write", trialWorkloads[:4]},
		{"batch-lookup", trialWorkloads[6:]},
		{"without-rowid", []trialWork{trialWorkloads[2], trialWorkloads[5], trialWorkloads[6], trialWorkloads[7]}},
	}
	repeats := 3
	if confirm != "" {
		repeats = 10
		require.Contains(t, []string{"no-spo", "batch-write", "batch-lookup", "without-rowid"}, confirm)
	}
	for _, candidate := range candidates {
		if confirm != "" && candidate.name != confirm {
			continue
		}
		seed := baseline
		if candidate.name == "no-spo" || candidate.name == "without-rowid" {
			seed = trialSeed(t, candidate.name)
			baseInfo, err := os.Stat(baseline)
			require.NoError(t, err)
			info, err := os.Stat(seed)
			require.NoError(t, err)
			t.Logf("%s database bytes %d → %d", candidate.name, baseInfo.Size(), info.Size())
		}
		works := candidate.works
		if confirm != "" {
			works = trialWorkloads
		}
		for _, work := range works {
			t.Run(candidate.name+"/"+work.name, func(t *testing.T) {
				var results [2][]testing.BenchmarkResult
				for run := range repeats {
					for offset := range results {
						index := (run + offset) % len(results)
						variant, source := "baseline", baseline
						if index == 1 {
							variant, source = candidate.name, seed
						}
						result := benchmarkTrial(t, variant, source, batchType, work)
						results[index] = append(results[index], result)
					}
				}
				base := reportTrial(t, "baseline", work, results[0])
				next := reportTrial(t, candidate.name, work, results[1])
				wins, regressions := 0, 0
				for i, baseline := range results[0] {
					ratio := float64(results[1][i].NsPerOp()) / float64(baseline.NsPerOp())
					if ratio <= 0.90 {
						wins++
					}
					if ratio > 1.05 {
						regressions++
					}
				}
				t.Logf("median change %+.1f%%, ≥10%% faster in %d/%d pairs, >5%% slower in %d/%d pairs",
					100*float64(next-base)/float64(base), wins, repeats, regressions, repeats)
			})
		}
	}
}

func trialCopy(t testing.TB, source string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "trial.db")
	in, err := os.Open(source)
	require.NoError(t, err)
	defer in.Close()
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	require.NoError(t, err)
	defer out.Close()
	_, err = io.Copy(out, in)
	require.NoError(t, err)
	return path
}

func reportTrial(t *testing.T, variant string, work trialWork, results []testing.BenchmarkResult) int64 {
	t.Helper()
	times, memory, allocs := make([]int64, 0, len(results)), make([]int64, 0, len(results)), make([]int64, 0, len(results))
	for _, result := range results {
		times = append(times, result.NsPerOp())
		memory = append(memory, result.AllocedBytesPerOp())
		allocs = append(allocs, result.AllocsPerOp())
	}
	slices.Sort(times)
	slices.Sort(memory)
	slices.Sort(allocs)
	median := func(values []int64) int64 { return (values[len(values)/2] + values[(len(values)-1)/2]) / 2 }
	perQuad := ""
	if work.size > 0 {
		perQuad = ", " + strconv.FormatFloat(float64(median(times))/float64(work.size), 'f', 1, 64) + " ns/quad"
	}
	t.Logf("%s: %d ns/op [%d–%d], %d B/op, %d allocs/op%s",
		variant, median(times), times[0], times[len(times)-1], median(memory), median(allocs), perQuad)
	return median(times)
}

func benchmarkTrial(t *testing.T, variant, seed, batchType string, work trialWork) testing.BenchmarkResult {
	t.Helper()
	// A failed standalone Benchmark reports a zero result to its caller.
	result := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		path := trialCopy(b, seed)
		typ := Type
		if variant == "batch-write" {
			typ = batchType
		}
		switch work.name {
		case "lookup", "page-cold", "page-warm":
			benchmarkTrialPage(b, variant, path, work)
		default:
			qs := trialStore(b, typ, path)
			defer qs.Close()
			if work.name == "traverse" {
				ctx := context.Background()
				ref, err := qs.ValueOf(trialQuad(0).Subject)
				require.NoError(b, err)
				scan := func() (int, error) {
					it := qs.QuadIterator(quad.Subject, ref).Iterate()
					defer it.Close()
					count := 0
					for it.Next(ctx) {
						count++
					}
					return count, it.Err()
				}
				count, err := scan()
				require.NoError(b, err)
				want := 0
				for i := range trialGraphSize {
					if i%1000/(i%10+1) == 0 {
						want++
					}
				}
				require.Equal(b, want, count)
				for b.Loop() {
					actual, err := scan()
					if err != nil || actual != count {
						b.Fatalf("traversal returned %d quads, expected %d: %v", actual, count, err)
					}
				}
				return
			}
			start, action, reverse := trialGraphSize, graph.Add, graph.Delete
			if work.name == "delete" {
				start, action, reverse = 0, graph.Delete, graph.Add
			}
			deltas := trialDeltas(start, work.size, action)
			reset := trialDeltas(start, work.size, reverse)
			for b.Loop() {
				if err := qs.ApplyDeltas(deltas, graph.IgnoreOpts{}); err != nil {
					b.Fatal(err)
				}
				b.StopTimer()
				require.NoError(b, qs.ApplyDeltas(reset, graph.IgnoreOpts{}))
				b.StartTimer()
			}
			stats, err := qs.Stats(context.Background(), true)
			require.NoError(b, err)
			require.EqualValues(b, trialGraphSize, stats.Quads.Value)
		}
	})
	require.Positive(t, result.N, "standalone benchmark failed")
	require.Positive(t, result.NsPerOp(), "standalone benchmark produced no timing")
	return result
}

func checkBatchRollback(t *testing.T, seed, typ string) {
	path := trialCopy(t, seed)
	qs := trialStore(t, typ, path)
	defer qs.Close()
	db := trialDB(t, path)
	defer db.Close()
	var beforeNodes, beforeQuads, beforeRefs int64
	require.NoError(t, db.QueryRow("SELECT count(*), sum(refs) FROM nodes").Scan(&beforeNodes, &beforeRefs))
	require.NoError(t, db.QueryRow("SELECT count(*) FROM quads").Scan(&beforeQuads))
	deltas := append(trialDeltas(trialGraphSize, 260, graph.Add), trialDeltas(0, 1, graph.Add)...)
	err := qs.ApplyDeltas(deltas, graph.IgnoreOpts{})
	require.Equal(t, &graph.DeltaError{Err: graph.ErrQuadExists}, err)
	var afterNodes, afterQuads, afterRefs int64
	require.NoError(t, db.QueryRow("SELECT count(*), sum(refs) FROM nodes").Scan(&afterNodes, &afterRefs))
	require.NoError(t, db.QueryRow("SELECT count(*) FROM quads").Scan(&afterQuads))
	require.Equal(t, beforeNodes, afterNodes)
	require.Equal(t, beforeQuads, afterQuads)
	require.Equal(t, beforeRefs, afterRefs)
}
