//go:build cgo

package sqlite

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/cayleygraph/quad"
	"github.com/stretchr/testify/require"

	"github.com/cayleygraph/cayley/graph"
	"github.com/cayleygraph/cayley/graph/refs"
	csql "github.com/cayleygraph/cayley/graph/sql"
)

func TestBatchedNodeLookup(t *testing.T) {
	addr, opts := makeSqlite(t)
	require.NoError(t, csql.Init(Type, addr, opts))
	qs, err := csql.New(Type, addr, opts)
	require.NoError(t, err)
	t.Cleanup(func() { qs.Close() })

	ctx := context.Background()
	values := []quad.Value{
		quad.IRI("iri"), quad.BNode("blank"), quad.String("embedded\x00null"),
		quad.LangString{Value: "hello", Lang: "en"},
		quad.TypedString{Value: "opaque", Type: "urn:type"},
		quad.Int(42), quad.Bool(false), quad.Float(1.25),
		quad.Time(time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)),
	}
	// Force multiple SQL statements with distinct misses.
	for i := range 260 {
		values = append(values, quad.String(fmt.Sprintf("value-%d", i)))
	}
	quads := make([]graph.Delta, len(values))
	for i, value := range values {
		quads[i] = graph.Delta{Action: graph.Add, Quad: quad.Quad{
			Subject: quad.IRI("subject"), Predicate: quad.IRI("predicate"), Object: value,
		}}
	}
	require.NoError(t, qs.ApplyDeltas(quads, graph.IgnoreOpts{}))

	input, err := graph.RefsOf(ctx, qs, values)
	require.NoError(t, err)
	input = append(input, refs.HashOf(values[0]), csql.HashOf(quad.IRI("absent")), nil, csql.NodeHash{}, refs.PreFetched(quad.String("prefetched")))
	want := append(values, values[0], nil, nil, nil, quad.String("prefetched"))
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = graph.ValuesOf(cancelled, qs, input)
	require.ErrorIs(t, err, context.Canceled)
	got, err := graph.ValuesOf(ctx, qs, input)
	require.NoError(t, err)
	require.Equal(t, want, got)

	// Repeat in reverse order to exercise cache hits.
	for i, j := 0, len(input)-1; i < j; i, j = i+1, j-1 {
		input[i], input[j] = input[j], input[i]
		want[i], want[j] = want[j], want[i]
	}
	got, err = graph.ValuesOf(ctx, qs, input)
	require.NoError(t, err)
	require.Equal(t, want, got)
}
