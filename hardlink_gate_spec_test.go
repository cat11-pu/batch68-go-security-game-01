package task

import (
	"errors"
	"testing"
)

func TestProtectedLinkDecisionMatrix(t *testing.T) {
	const owner uint32 = 1000
	cases := []struct {
		name      string
		mode      uint32
		caller    Credential
		wantAllow bool
		wantSteps int
	}{
		{"owner with rw mode", 0o600, Credential{UID: owner}, true, 2},
		{"owner with read-only mode still allowed by ownership", 0o400, Credential{UID: owner}, true, 2},
		{"non-owner with read-write 0666 allowed", 0o666, Credential{UID: 2000}, true, 3},
		{"non-owner read-only 0644 denied", 0o644, Credential{UID: 2000}, false, 3},
		{"non-owner read-only 0444 denied", 0o444, Credential{UID: 2000}, false, 3},
		{"non-owner write-only other bit 022 denied", 0o022, Credential{UID: 2000}, false, 3},
		{"non-owner owner-write-only mode leaves other bits empty", 0o200, Credential{UID: 2000}, false, 3},
		{"non-owner no permissions 000 denied", 0o000, Credential{UID: 2000}, false, 3},
		{"capability holder on 000 allowed at step one", 0o000, Credential{UID: 2000, Caps: CapFowner}, true, 1},
		{"root uid zero on 000 allowed at step one", 0o000, Credential{UID: 0}, true, 1},
		{"root uid zero on read-only target allowed", 0o444, Credential{UID: 0}, true, 1},
		{"non-owner rwx other 0777 allowed", 0o777, Credential{UID: 2000}, true, 3},
		{"mode 0664 grants other only read denied", 0o664, Credential{UID: 2000}, false, 3},
		{"mode 0662 grants other only write denied", 0o662, Credential{UID: 2000}, false, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snap := linkSnapshot{targetOwner: owner, targetMode: tc.mode, targetGen: 1, dirOwner: owner, dirMode: 0o777}
			steps, ok := judgeTargetProtection(snap, tc.caller)
			if ok != tc.wantAllow || steps != tc.wantSteps {
				t.Fatalf("chain = (allow=%v steps=%d), want (allow=%v steps=%d)", ok, steps, tc.wantAllow, tc.wantSteps)
			}
			allowed, decisionSteps, err := adjudicateLink(snap, tc.caller)
			if allowed != tc.wantAllow {
				t.Fatalf("adjudicate allow=%v err=%v, want %v", allowed, err, tc.wantAllow)
			}
			if tc.wantAllow && err != nil {
				t.Fatalf("allowed case returned error: %v", err)
			}
			if !tc.wantAllow && !errors.Is(err, ErrPermissionDenied) {
				t.Fatalf("denied case error=%v, want ErrPermissionDenied", err)
			}
			if decisionSteps > 3 {
				t.Fatalf("decision steps=%d exceeds 3", decisionSteps)
			}
		})
	}
}

func TestDirectoryWriteGateAndStickyRules(t *testing.T) {
	if classHasWrite(1000, 0o555, Credential{UID: 2000}) {
		t.Fatal("other user must not write a 0555 directory")
	}
	if classHasWrite(1000, 0o555, Credential{UID: 1000}) {
		t.Fatal("owner of a 0555 directory has no write bit")
	}
	if !classHasWrite(1000, 0o777, Credential{UID: 2000}) {
		t.Fatal("other user may write a 0777 directory")
	}
	if !classHasWrite(1000, 0o555, Credential{UID: 2000, Caps: CapFowner}) {
		t.Fatal("CAP_FOWNER bypasses directory write DAC")
	}
	if !classHasWrite(1000, 0o555, Credential{UID: 0}) {
		t.Fatal("uid 0 bypasses directory write DAC")
	}

	sticky := &dirRecord{owner: 1000, mode: 0o777, sticky: true}
	fileOwner := &inodeRecord{info: InodeInfo{Owner: 3000}}
	if stickyAllows(sticky, fileOwner, Credential{UID: 2000}) {
		t.Fatal("unrelated user must be denied in sticky directory")
	}
	if !stickyAllows(sticky, fileOwner, Credential{UID: 3000}) {
		t.Fatal("file owner must be allowed in sticky directory")
	}
	if !stickyAllows(sticky, fileOwner, Credential{UID: 1000}) {
		t.Fatal("directory owner must be allowed in sticky directory")
	}
	if !stickyAllows(sticky, fileOwner, Credential{UID: 0}) {
		t.Fatal("root must be allowed in sticky directory")
	}
	if !stickyAllows(sticky, fileOwner, Credential{UID: 2000, Caps: CapFowner}) {
		t.Fatal("CAP_FOWNER must be allowed in sticky directory")
	}
}

func TestLinkFaceOneMeterBudget(t *testing.T) {
	g := NewProtectedHardlinkGate(LinkConfig{MaxLinksPerFile: 8, MaxEntriesPerDir: 16})
	dir, err := g.CreateDirectory("d", 1000, 0o777, false, "fs-a")
	if err != nil {
		t.Fatal(err)
	}
	inode, err := g.CreateInode("f", 1000, 0o644, "fs-a")
	if err != nil {
		t.Fatal(err)
	}

	scenarios := []struct {
		name   string
		caller Credential
		want   error
		steps  int
	}{
		{"owner", Credential{UID: 1000}, nil, 2},
		{"read-only non-owner", Credential{UID: 2000}, ErrPermissionDenied, 3},
		{"capability", Credential{UID: 2000, Caps: CapFowner}, nil, 1},
		{"root", Credential{UID: 0}, nil, 1},
	}
	for i, sc := range scenarios {
		name := string(rune('a' + i))
		err := g.Link(dir, inode, name, sc.caller)
		if !errors.Is(err, sc.want) {
			t.Fatalf("%s Link error=%v want %v", sc.name, err, sc.want)
		}
	}

	meter := g.Meter()
	if meter.LinkCalls != 4 || meter.LinkSuccess != 3 || meter.LinkRejected != 1 {
		t.Fatalf("meter calls/success/rejected = %d/%d/%d", meter.LinkCalls, meter.LinkSuccess, meter.LinkRejected)
	}
	if meter.Snapshots != 4 || meter.Judgements != 4 {
		t.Fatalf("snapshots=%d judgements=%d want 4/4", meter.Snapshots, meter.Judgements)
	}
	if meter.MaxDecisionSteps > 3 {
		t.Fatalf("max decision steps=%d > 3", meter.MaxDecisionSteps)
	}
	for _, rec := range meter.Trace {
		if rec.Snapshots > 1 || rec.Judgements > 1 || rec.DecisionSteps > 3 {
			t.Fatalf("trace record %+v violates face-one budget", rec)
		}
		if rec.OK && rec.DecisionSteps == 0 {
			t.Fatalf("successful record %+v missing decision steps", rec)
		}
	}

	stat, err := g.Stat(inode)
	if err != nil {
		t.Fatal(err)
	}
	if stat.Links != 4 { // initial 1 + three successful links
		t.Fatalf("Links=%d want 4", stat.Links)
	}
	stats := g.Stats()
	if stats.Entries != 3 || stats.Links != 3 || stats.Rejections != 1 {
		t.Fatalf("stats=%+v want entries=3 links=3 rejections=1", stats)
	}
}

func TestGateInternalCountInvariants(t *testing.T) {
	g := NewProtectedHardlinkGate(LinkConfig{MaxLinksPerFile: 16, MaxEntriesPerDir: 32})
	dirA, _ := g.CreateDirectory("a", 1000, 0o777, true, "fs-a")
	dirB, _ := g.CreateDirectory("b", 2000, 0o777, false, "fs-a")
	f1, _ := g.CreateInode("f1", 1000, 0o666, "fs-a")
	f2, _ := g.CreateInode("f2", 2000, 0o666, "fs-a")

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	must(g.Link(dirA, f1, "x", Credential{UID: 1000}))
	must(g.Link(dirA, f1, "y", Credential{UID: 1000}))
	must(g.Link(dirB, f2, "p", Credential{UID: 2000}))
	must(g.Rename(dirA, "x", "z", Credential{UID: 1000}))
	must(g.Remove(dirB, "p", Credential{UID: 2000}))
	_ = g.Link(dirA, f2, "cross", Credential{UID: 1000}) // f2 lives on fs-a too; allowed by owner? f2 owner 2000, caller 1000 non-owner, mode 666 other rw -> allowed

	g.mu.Lock()
	st := g.state
	refs := make(map[InodeID]int)
	entryTotal := 0
	for _, dirRec := range st.dirs {
		entryTotal += len(dirRec.entries)
		if len(dirRec.order) != len(dirRec.entries) {
			t.Fatalf("dir %d order/entries mismatch", dirRec.id)
		}
		for _, inodeID := range dirRec.entries {
			refs[inodeID]++
		}
	}
	for id, inodeRec := range st.inodes {
		wantLinks := 1 + refs[id]
		if inodeRec.info.Links != wantLinks {
			t.Fatalf("inode %d Links=%d want %d", id, inodeRec.info.Links, wantLinks)
		}
	}
	if st.stats.Entries != entryTotal {
		t.Fatalf("stats.Entries=%d want %d", st.stats.Entries, entryTotal)
	}
	if st.stats.Inodes != len(st.inodes) || st.stats.Directories != len(st.dirs) {
		t.Fatalf("registry counters mismatch")
	}
	g.mu.Unlock()
}

func TestCheckInvariantsAuditsCountGraph(t *testing.T) {
	g := NewProtectedHardlinkGate(LinkConfig{MaxLinksPerFile: 16, MaxEntriesPerDir: 32})
	dir, err := g.CreateDirectory("d", 1000, 0o777, false, "fs-a")
	if err != nil {
		t.Fatal(err)
	}
	inode, err := g.CreateInode("f", 1000, 0o666, "fs-a")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Link(dir, inode, "a", Credential{UID: 1000}); err != nil {
		t.Fatal(err)
	}
	if err := g.CheckInvariants(); err != nil {
		t.Fatalf("healthy gate failed invariant audit: %v", err)
	}

	g.mu.Lock()
	g.state.inodes[inode].info.Links += 5
	g.mu.Unlock()
	if err := g.CheckInvariants(); err == nil {
		t.Fatal("CheckInvariants must detect an inflated link count")
	}

	g.mu.Lock()
	g.state.inodes[inode].info.Links--
	g.state.stats.Entries++
	g.mu.Unlock()
	if err := g.CheckInvariants(); err == nil {
		t.Fatal("CheckInvariants must detect a stats gauge drift")
	}

	if err := g.CheckInvariants(); err == nil {
		t.Fatal("corrupted gauge state must still be reported")
	}
}
