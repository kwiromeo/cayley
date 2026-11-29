//go:build cgo

package sqlite

import (
	"database/sql"
	"strings"

	"github.com/cayleygraph/quad"

	"github.com/cayleygraph/cayley/graph"
	graphlog "github.com/cayleygraph/cayley/graph/log"
	csql "github.com/cayleygraph/cayley/graph/sql"
)

const trialChunk = 128 // At most 512 binds per statement for the trial fixture.

func trialGroups(row string, n int) string {
	return strings.Repeat(row+",", n-1) + row
}

func trialBatchTx(tx *sql.Tx, nodes []graphlog.NodeUpdate, quads []graphlog.QuadUpdate, opts graph.IgnoreOpts) error {
	if opts.IgnoreDup || len(quads) <= 1 {
		return runTxSqlite(tx, nodes, quads, opts)
	}
	// The fixture includes different node types. Group upserts by SQL column set.
	groups := make(map[csql.ValueType][][]any)
	for _, n := range nodes {
		kind, args, err := csql.NodeValues(csql.NodeHash{ValueHash: n.Hash}, n.Val)
		if err != nil {
			return err
		}
		groups[kind] = append(groups[kind], append([]any{n.RefInc}, args...))
	}
	for kind, rows := range groups {
		nargs := len(rows[0])
		row := "(" + trialGroups("?", nargs) + ")"
		for start := 0; start < len(rows); start += trialChunk {
			chunk := rows[start:min(start+trialChunk, len(rows))]
			args := make([]any, 0, len(chunk)*nargs)
			for _, values := range chunk {
				args = append(args, values...)
			}
			query := "INSERT INTO nodes(refs, hash, " + strings.Join(kind.Columns(), ",") +
				") VALUES " + trialGroups(row, len(chunk)) + " ON CONFLICT(hash) DO UPDATE SET refs = refs + excluded.refs"
			if _, err := tx.Exec(query, args...); err != nil {
				return convInsertError(err)
			}
		}
	}
	for start := 0; start < len(quads); start += trialChunk {
		chunk := quads[start:min(start+trialChunk, len(quads))]
		args := make([]any, 0, len(chunk)*len(quad.Directions))
		for _, d := range chunk {
			for _, h := range d.Quad.Dirs() {
				args = append(args, csql.NodeHash{ValueHash: h}.SQLValue())
			}
		}
		query := "INSERT INTO quads(subject_hash,predicate_hash,object_hash,label_hash,ts) VALUES " +
			trialGroups("(?,?,?,?,datetime())", len(chunk))
		if _, err := tx.Exec(query, args...); err != nil {
			return convInsertError(err)
		}
	}
	return nil
}
