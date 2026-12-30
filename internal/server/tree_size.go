package server

import (
	"cmp"
	"math/big"
	"slices"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// CostChangeTreeResult is a cost change as risers and fallers. OmittedNodeCount counts the nodes left out
// because they did not fit, the deepest and among them the smallest changes first.
type CostChangeTreeResult struct {
	costnative.CostChangeTree
	OmittedNodeCount int `json:"omittedNodeCount,omitempty"`
}

// largestNodes are the nodes that encode within room characters, at least one, in the order they came in.
// A level is kept whole before any node below it, so each node kept has the ones it stands under, and
// within the level that no longer fits the largest changes are kept.
func largestNodes(nodes []costnative.CostChangeTreeNode, room int) ([]costnative.CostChangeTreeNode, error) {
	changes := make([]*big.Rat, len(nodes))
	order := make([]int, len(nodes))
	for i, node := range nodes {
		order[i], changes[i] = i, new(big.Rat)
		if _, ok := changes[i].SetString(string(node.Change)); ok {
			changes[i].Abs(changes[i])
		}
	}
	slices.SortStableFunc(order, func(a, b int) int {
		return cmp.Or(cmp.Compare(nodes[a].Depth, nodes[b].Depth), changes[b].Cmp(changes[a]))
	})
	kept := 0
	for ; kept < len(order); kept++ {
		b, err := encoded(nodes[order[kept]])
		if err != nil {
			return nil, err
		}
		if room -= len(b) + 1; room < 0 && kept > 0 {
			break
		}
	}
	order = order[:kept]
	slices.Sort(order)
	return mapped(order, func(i int) costnative.CostChangeTreeNode { return nodes[i] }), nil
}

// fittedTree is tree with the nodes that fit in maxResultChars beside besides characters of the answer it
// stands in, and how many it left out. A command line's answer has no bound.
func (h *handlers) fittedTree(tree costnative.CostChangeTree, besides int) (costnative.CostChangeTree, int, error) {
	if h.fullPages || len(tree.Nodes) == 0 {
		return tree, 0, nil
	}
	nodes := tree.Nodes
	tree.Nodes = []costnative.CostChangeTreeNode{}
	bare, err := encoded(CostChangeTreeResult{CostChangeTree: tree, OmittedNodeCount: len(nodes)})
	if err != nil {
		return tree, 0, err
	}
	tree.Nodes, err = largestNodes(nodes, maxResultChars-len(bare)-besides)
	return tree, len(nodes) - len(tree.Nodes), err
}
