package task

// extentNode is one entry in a per-disk treap ordered by (start, extent ID).
// Only extents of the current, unsealed epoch live in the tree; sealed groups
// keep their extents in a sorted slice instead.
type extentNode struct {
	entry    *extentEntry
	priority uint64
	left     *extentNode
	right    *extentNode
	parent   *extentNode
}

func nodeLess(a, b *extentNode) bool {
	if a.entry.view.Start != b.entry.view.Start {
		return a.entry.view.Start < b.entry.view.Start
	}
	return a.entry.view.ExtentID < b.entry.view.ExtentID
}

func rotateLeft(root *extentNode) *extentNode {
	pivot := root.right
	root.right = pivot.left
	if root.right != nil {
		root.right.parent = root
	}
	pivot.left = root
	pivot.parent = root.parent
	root.parent = pivot
	return pivot
}

func rotateRight(root *extentNode) *extentNode {
	pivot := root.left
	root.left = pivot.right
	if root.left != nil {
		root.left.parent = root
	}
	pivot.right = root
	pivot.parent = root.parent
	root.parent = pivot
	return pivot
}

func treapInsert(root, node *extentNode) *extentNode {
	if root == nil {
		node.left = nil
		node.right = nil
		node.parent = nil
		return node
	}
	if nodeLess(node, root) {
		root.left = treapInsert(root.left, node)
		root.left.parent = root
		if root.left.priority < root.priority {
			root = rotateRight(root)
		}
	} else {
		root.right = treapInsert(root.right, node)
		root.right.parent = root
		if root.right.priority < root.priority {
			root = rotateLeft(root)
		}
	}
	return root
}

func mergeTreaps(left, right *extentNode) *extentNode {
	if left == nil {
		if right != nil {
			right.parent = nil
		}
		return right
	}
	if right == nil {
		left.parent = nil
		return left
	}
	if left.priority < right.priority {
		left.right = mergeTreaps(left.right, right)
		left.right.parent = left
		left.parent = nil
		return left
	}
	right.left = mergeTreaps(left, right.left)
	right.left.parent = right
	right.parent = nil
	return right
}

func treapErase(root, node *extentNode) *extentNode {
	if root == nil {
		return nil
	}
	switch {
	case nodeLess(node, root):
		root.left = treapErase(root.left, node)
		if root.left != nil {
			root.left.parent = root
		}
	case nodeLess(root, node):
		root.right = treapErase(root.right, node)
		if root.right != nil {
			root.right.parent = root
		}
	default:
		merged := mergeTreaps(root.left, root.right)
		root.left, root.right, root.parent = nil, nil, nil
		return merged
	}
	root.parent = nil
	return root
}

func treapLowerBoundStart(root *extentNode, start int64) *extentNode {
	var found *extentNode
	for root != nil {
		if root.entry.view.Start >= start {
			found = root
			root = root.left
		} else {
			root = root.right
		}
	}
	return found
}

func treapMax(root *extentNode) *extentNode {
	if root == nil {
		return nil
	}
	for root.right != nil {
		root = root.right
	}
	return root
}

func treapPrev(node *extentNode) *extentNode {
	if node == nil {
		return nil
	}
	if node.left != nil {
		node = node.left
		for node.right != nil {
			node = node.right
		}
		return node
	}
	for node.parent != nil && node == node.parent.left {
		node = node.parent
	}
	return node.parent
}

func treapNext(node *extentNode) *extentNode {
	if node == nil {
		return nil
	}
	if node.right != nil {
		node = node.right
		for node.left != nil {
			node = node.left
		}
		return node
	}
	for node.parent != nil && node == node.parent.right {
		node = node.parent
	}
	return node.parent
}

func treapInOrder(root *extentNode) []*extentEntry {
	entries := make([]*extentEntry, 0)
	stack := make([]*extentNode, 0)
	for root != nil || len(stack) > 0 {
		for root != nil {
			stack = append(stack, root)
			root = root.left
		}
		root = stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		entries = append(entries, root.entry)
		root = root.right
	}
	return entries
}

func splitmix64(value uint64) uint64 {
	value += 0x9e3779b97f4a7c15
	value = (value ^ (value >> 30)) * 0xbf58476d1ce4e5b9
	value = (value ^ (value >> 27)) * 0x94d049bb133111eb
	return value ^ (value >> 31)
}
