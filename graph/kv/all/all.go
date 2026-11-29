package all

import (
	// Import Hidalgo's flat backends. Cayley registers bbolt with its own path convention.
	_ "github.com/hidal-go/hidalgo/kv/flat/all"

	// Register both bolt and bbolt through the compatibility package.
	_ "github.com/cayleygraph/cayley/graph/kv/bolt"
)
