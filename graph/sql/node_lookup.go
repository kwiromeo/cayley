package sql

import (
	"context"
	"strings"

	"github.com/cayleygraph/quad"

	"github.com/cayleygraph/cayley/graph/refs"
)

var _ refs.BatchNamer = (*QuadStore)(nil)

// RefsOf constructs the same hash references as ValueOf.
func (qs *QuadStore) RefsOf(_ context.Context, nodes []quad.Value) ([]refs.Ref, error) {
	out := make([]refs.Ref, len(nodes))
	for i, node := range nodes {
		out[i] = HashOf(node)
	}
	return out, nil
}

// ValuesOf resolves references in input order, fetching distinct cache misses in batches.
func (qs *QuadStore) ValuesOf(ctx context.Context, vals []refs.Ref) ([]quad.Value, error) {
	out := make([]quad.Value, len(vals))
	size := qs.flavor.NodeLookupBatchSize
	if size == 0 || len(vals) <= 1 {
		for i, ref := range vals {
			val, err := qs.nameOf(ctx, ref)
			if err != nil {
				return nil, err
			}
			out[i] = val
		}
		return out, nil
	}

	// A linked list of output positions per hash avoids allocating a slice per miss.
	type position struct {
		index int
		next  int // One-based position in positions, or zero at the end.
	}
	var (
		missing   map[NodeHash]int
		hashes    []NodeHash
		positions []position
	)
	for i, ref := range vals {
		hash, val, err := nodeLookupRef(ref)
		if err != nil {
			return nil, err
		}
		if !hash.Valid() {
			out[i] = val
			continue
		}
		if cached, ok := qs.ids.Get(string(hash.ValueHash[:])); ok {
			out[i] = cached.(quad.Value)
			continue
		}
		if missing == nil {
			missing = make(map[NodeHash]int)
		}
		head := missing[hash]
		if head == 0 {
			hashes = append(hashes, hash)
		}
		positions = append(positions, position{index: i, next: head})
		missing[hash] = len(positions)
	}
	for start := 0; start < len(hashes); start += size {
		batch := hashes[start:min(start+size, len(hashes))]
		err := qs.lookupNodeBatch(ctx, batch, func(hash NodeHash, val quad.Value) {
			for head := missing[hash]; head != 0; {
				pos := positions[head-1]
				out[pos.index] = val
				head = pos.next
			}
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (qs *QuadStore) lookupNodeBatch(ctx context.Context, hashes []NodeHash, add func(NodeHash, quad.Value)) error {
	params := make([]string, len(hashes))
	args := make([]any, len(hashes))
	for i, hash := range hashes {
		params[i] = qs.flavor.Placeholder(i + 1)
		args[i] = hash.SQLValue()
	}
	query := "SELECT hash, " + nodeValueSelect + " FROM nodes WHERE hash IN (" + strings.Join(params, ",") + ")"
	rows, err := qs.db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var hash NodeHash
		val, err := qs.scanNodeValue(rows, &hash)
		if err != nil {
			return err
		}
		if val != nil {
			qs.ids.Put(string(hash.ValueHash[:]), val)
		}
		add(hash, val)
	}
	return rows.Err()
}
