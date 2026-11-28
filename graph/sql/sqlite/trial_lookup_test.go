//go:build cgo

package sqlite

import (
	"context"
	"testing"

	"github.com/cayleygraph/quad"
	"github.com/stretchr/testify/require"

	"github.com/cayleygraph/cayley/graph"
	csql "github.com/cayleygraph/cayley/graph/sql"
)

type trialPage [][4]csql.NodeHash

func benchmarkTrialPage(b *testing.B, variant, path string, work trialWork) {
	count := max(1, work.size)
	page := make(trialPage, count)
	want := make([]quad.Quad, count)
	for i := range page {
		want[i] = trialQuad(i)
		for _, dir := range quad.Directions {
			page[i][dir-1] = csql.HashOf(want[i].Get(dir))
		}
	}
	if work.name == "lookup" {
		qs := trialStore(b, Type, path)
		defer qs.Close()
		value, err := qs.NameOf(page[0][2])
		require.NoError(b, err)
		require.Equal(b, want[0].Object, value)
		// Open a fresh store for each iteration to measure a Cayley cache miss.
		for b.Loop() {
			b.StopTimer()
			fresh := trialStore(b, Type, path)
			b.StartTimer()
			_, err := fresh.NameOf(page[0][2])
			b.StopTimer()
			require.NoError(b, fresh.Close())
			require.NoError(b, err)
			b.StartTimer()
		}
		return
	}

	qs := trialStore(b, Type, path)
	defer func() { qs.Close() }()
	input := make([]graph.Ref, 0, len(page)*len(quad.Directions))
	for _, row := range page {
		for _, hash := range row {
			input = append(input, hash)
		}
	}
	materialize := func() ([]quad.Quad, error) {
		if variant == "batch-lookup" {
			values, err := graph.ValuesOf(context.Background(), qs, input)
			if err != nil {
				return nil, err
			}
			out := make([]quad.Quad, len(page))
			for i := range out {
				row := values[i*4 : i*4+4]
				out[i] = quad.Quad{Subject: row[0], Predicate: row[1], Object: row[2], Label: row[3]}
			}
			return out, nil
		}
		out := make([]quad.Quad, len(page))
		for i, row := range page {
			for j, hash := range row {
				if !hash.Valid() {
					continue
				}
				value, err := qs.NameOf(hash)
				if err != nil {
					return nil, err
				}
				out[i].Set(quad.Direction(j+1), value)
			}
		}
		return out, nil
	}
	got, err := materialize()
	require.NoError(b, err)
	require.Equal(b, want, got)
	for b.Loop() {
		if work.name == "page-cold" {
			b.StopTimer()
			require.NoError(b, qs.Close())
			qs = trialStore(b, Type, path)
			b.StartTimer()
		}
		if _, err := materialize(); err != nil {
			b.Fatal(err)
		}
	}
}
