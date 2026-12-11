package task

// waitGraphIndex maintains connectivity in the wait graph. Nodes are tickets
// and locks; an admitted edge links a ticket to the lock it waits for and a
// held lock links the lock to its holder ticket. Adding an edge is safe iff
// its two endpoints are currently in different components.
//
// The represented graph is a forest. A link-cut tree answers connectivity,
// link and cut in amortised O(log n), so admission never scans a wait chain.
type waitGraphIndex struct {
	left   []int
	right  []int
	parent []int
	rev    []bool
	stack  []int
	free   []int
}

func newWaitGraphIndex(capacity int) *waitGraphIndex {
	if capacity < 1 {
		capacity = 1
	}
	return &waitGraphIndex{
		left:   make([]int, 1, capacity),
		right:  make([]int, 1, capacity),
		parent: make([]int, 1, capacity),
		rev:    make([]bool, 1, capacity),
		stack:  make([]int, 0, 64),
	}
}

// addNode allocates an isolated node and returns its stable one-based index.
func (g *waitGraphIndex) addNode() int {
	if n := len(g.free); n > 0 {
		id := g.free[n-1]
		g.free = g.free[:n-1]
		g.left[id], g.right[id], g.parent[id], g.rev[id] = 0, 0, 0, false
		return id
	}
	id := len(g.left)
	g.left = append(g.left, 0)
	g.right = append(g.right, 0)
	g.parent = append(g.parent, 0)
	g.rev = append(g.rev, false)
	return id
}

// releaseNode recycles an isolated node after its ticket has been removed.
// The caller must have cut every represented edge incident to it.
func (g *waitGraphIndex) releaseNode(id int) {
	if id <= 0 || id >= len(g.left) {
		return
	}
	g.left[id], g.right[id], g.parent[id], g.rev[id] = 0, 0, 0, false
	g.free = append(g.free, id)
}

func (g *waitGraphIndex) isRoot(x int) bool {
	p := g.parent[x]
	return p == 0 || (g.left[p] != x && g.right[p] != x)
}

func (g *waitGraphIndex) push(x int) {
	if x == 0 || !g.rev[x] {
		return
	}
	g.left[x], g.right[x] = g.right[x], g.left[x]
	if g.left[x] != 0 {
		g.rev[g.left[x]] = !g.rev[g.left[x]]
	}
	if g.right[x] != 0 {
		g.rev[g.right[x]] = !g.rev[g.right[x]]
	}
	g.rev[x] = false
}

func (g *waitGraphIndex) rotate(x int) {
	y := g.parent[x]
	z := g.parent[y]
	if !g.isRoot(y) {
		if g.left[z] == y {
			g.left[z] = x
		} else {
			g.right[z] = x
		}
	}
	g.parent[x] = z

	if g.left[y] == x {
		b := g.right[x]
		g.right[x] = y
		g.parent[y] = x
		g.left[y] = b
		if b != 0 {
			g.parent[b] = y
		}
		return
	}

	b := g.left[x]
	g.left[x] = y
	g.parent[y] = x
	g.right[y] = b
	if b != 0 {
		g.parent[b] = y
	}
}

func (g *waitGraphIndex) splay(x int) {
	g.stack = g.stack[:0]
	for y := x; ; y = g.parent[y] {
		g.stack = append(g.stack, y)
		if g.isRoot(y) {
			break
		}
	}
	for i := len(g.stack) - 1; i >= 0; i-- {
		g.push(g.stack[i])
	}

	for !g.isRoot(x) {
		y := g.parent[x]
		z := g.parent[y]
		if !g.isRoot(y) {
			if (g.left[y] == x) == (g.left[z] == y) {
				g.rotate(y)
			} else {
				g.rotate(x)
			}
		}
		g.rotate(x)
	}
}

func (g *waitGraphIndex) access(x int) {
	last := 0
	for y := x; y != 0; y = g.parent[y] {
		g.splay(y)
		g.right[y] = last
		if last != 0 {
			g.parent[last] = y
		}
		last = y
	}
	g.splay(x)
}

func (g *waitGraphIndex) makeRoot(x int) {
	g.access(x)
	g.rev[x] = !g.rev[x]
}

func (g *waitGraphIndex) findRoot(x int) int {
	g.access(x)
	for {
		g.push(x)
		if g.left[x] == 0 {
			break
		}
		x = g.left[x]
	}
	g.splay(x)
	return x
}

// connected reports whether x and y are in the same represented tree.
func (g *waitGraphIndex) connected(x, y int) bool {
	if x == y {
		return true
	}
	if x == 0 || y == 0 {
		return false
	}
	g.makeRoot(x)
	return g.findRoot(y) == x
}

// link joins two nodes known to be in different represented trees.
func (g *waitGraphIndex) link(x, y int) {
	if x == 0 || y == 0 || x == y {
		return
	}
	g.makeRoot(x)
	g.parent[x] = y
}

// cut removes the direct represented edge between x and y.
func (g *waitGraphIndex) cut(x, y int) bool {
	if x == 0 || y == 0 || x == y {
		return false
	}
	g.makeRoot(x)
	g.access(y)
	if g.left[y] != x || g.right[x] != 0 {
		return false
	}
	g.left[y] = 0
	g.parent[x] = 0
	return true
}
