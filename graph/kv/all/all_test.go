package all

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/cayleygraph/quad"
	"github.com/stretchr/testify/require"

	"github.com/cayleygraph/cayley/graph"
)

func TestBoltBackendAliases(t *testing.T) {
	for _, name := range []string{"badger", "btree", "leveldb"} {
		require.True(t, graph.IsRegistered(name), "backend %s", name)
	}

	path := t.TempDir()
	require.NoError(t, graph.InitQuadStore("bolt", path, nil))
	legacy, err := graph.NewQuadStore("bolt", path, nil)
	require.NoError(t, err)

	q := quad.MakeIRI("subject", "predicate", "object", "label")
	err = legacy.ApplyDeltas([]graph.Delta{{Quad: q, Action: graph.Add}}, graph.IgnoreOpts{})
	require.NoError(t, legacy.Close())
	require.NoError(t, err)
	require.FileExists(t, filepath.Join(path, "indexes.bolt"))

	db, err := graph.NewQuadStore("bbolt", path, graph.Options{"nosync": true})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	it := db.QuadsAllIterator().Iterate()
	defer it.Close()
	require.True(t, it.Next(context.Background()))
	got, err := db.Quad(it.Result())
	require.NoError(t, err)
	require.Equal(t, q, got)
	require.False(t, it.Next(context.Background()))
	require.NoError(t, it.Err())
}
