package task

import "encoding/json"

// MergeGroups folds one transparent group into another group of the same
// frame. The spans must overlap and the fold must stay below the merge depth
// ceiling; the combined span is the union and the combined opacity is derived
// from both groups.
func (b *BlendGroupBoard) MergeGroups(from, into string, frame uint64) (MergeView, error) {
	return MergeView{}, errNotImplemented
}

// UnmergeLast undoes the most recent fold of the current frame and restores
// the folded group to its original span, opacity and member count.
func (b *BlendGroupBoard) UnmergeLast(frame uint64) (MergeView, error) {
	return MergeView{}, errNotImplemented
}

// MergeChain reports the fold ancestry that ends at one group, root first.
// A group that never joined a fold reports only itself.
func (b *BlendGroupBoard) MergeChain(id string) ([]string, error) {
	return nil, errNotImplemented
}

// MergeCount reports how many folds the current frame recorded.
func (b *BlendGroupBoard) MergeCount() int {
	return 0
}

// ResolveOrder sorts the remaining top-level groups far to near and writes
// every drawing position. A frozen frame keeps reporting its sealed order.
func (b *BlendGroupBoard) ResolveOrder() (OrderView, error) {
	return OrderView{}, errNotImplemented
}

// OrderOf reports the drawing position of one group in the resolved order.
func (b *BlendGroupBoard) OrderOf(id string) (int, bool) {
	return 0, false
}

// Stats reports the counters of the board.
func (b *BlendGroupBoard) Stats() BoardStats {
	return BoardStats{}
}

// ExportBoard serializes the frame, groups, fold records, sealed order and
// counters as one opaque payload.
func (b *BlendGroupBoard) ExportBoard() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadBoard validates an exported payload as a whole and replaces the board
// state with it. A malformed payload leaves the board untouched.
func (b *BlendGroupBoard) LoadBoard(data []byte) error {
	return errNotImplemented
}

// boardState is the serialized form sealed inside an export payload.
type boardState struct {
	Config      BlendLimits
	Frame       uint64
	FrameState  string
	FrozenOrder []string
	Groups      []groupState
	Merges      []mergeState
	Stats       BoardStats
}

// groupState is the serialized state of one transparent group.
type groupState struct {
	View       GroupView
	Near       float64
	Far        float64
	Alpha      float64
	Fragments  int
	Members    int
	Chain      int
	MergedInto string
}

// mergeState is the serialized state of one fold record.
type mergeState struct {
	From        string
	Into        string
	Frame       uint64
	FromNear    float64
	FromFar     float64
	FromAlpha   float64
	FromMembers int
}

// marshalBoardState encodes the payload that ExportBoard seals.
func marshalBoardState(state boardState) ([]byte, error) {
	return json.Marshal(state)
}
