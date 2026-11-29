package all

import (
	"strings"

	hkv "github.com/hidal-go/hidalgo/kv"

	"github.com/cayleygraph/cayley/graph"
	"github.com/cayleygraph/cayley/graph/kv"
)

func init() {
	for _, r := range hkv.List() {
		switch r.Name {
		case "bolt", "bbolt":
			continue // Cayley registers both names with its directory-based path convention.
		}
		reg := kv.Registration{
			InitFunc: func(s string, options graph.Options) (hkv.KV, error) {
				return r.OpenPath(s)
			},
			NewFunc: func(s string, options graph.Options) (hkv.KV, error) {
				return r.OpenPath(s)
			},
			IsPersistent: !r.Volatile,
		}
		name := r.Name
		// override names for backward compatibility
		// names are also nicer without the "flat." prefix
		if strings.HasPrefix(name, "flat.") && !graph.IsRegistered(name[5:]) {
			name = name[5:]
		}
		kv.Register(name, reg)
	}
}
