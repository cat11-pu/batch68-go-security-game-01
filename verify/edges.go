package main

import (
	"errors"
	"fmt"

	impl "gsb/batch68-go-safety-sys-10"
)

// RunEdges covers null/empty, duplicate, out-of-range and ordering boundaries
// through the exported API.
func RunEdges() []Check {
	var checks []Check

	// Non-positive bounds mean unlimited.
	{
		g := impl.NewProtectedHardlinkGate(impl.LinkConfig{MaxLinksPerFile: 0, MaxEntriesPerDir: 0})
		dir, _ := g.CreateDirectory("d", 1, 0o777, false, "fs-a")
		inode, _ := g.CreateInode("f", 1, 0o644, "fs-a")
		failed := ""
		for i := 0; i < 64; i++ {
			if err := g.Link(dir, inode, fmt.Sprintf("u%d", i), cred(1)); err != nil {
				failed = fmt.Sprintf("link %d: %v", i, err)
				break
			}
		}
		st, _ := g.Stat(inode)
		checks = append(checks, check("edge-unlimited-bounds", "非正阈值表示无限制且正常链接可用",
			failed == "" && st.Links == 65, "failed=%q links=%d", failed, st.Links))
	}

	// Out-of-range / zero IDs.
	{
		g := impl.NewProtectedHardlinkGate(impl.LinkConfig{MaxLinksPerFile: 8, MaxEntriesPerDir: 8})
		dir, _ := g.CreateDirectory("d", 1, 0o777, false, "fs-a")
		inode, _ := g.CreateInode("f", 1, 0o644, "fs-a")
		cases := []struct {
			name string
			err  error
			want error
		}{
			{"link zero dir", g.Link(0, inode, "a", cred(1)), impl.ErrDirNotFound},
			{"link huge dir", g.Link(100000, inode, "a", cred(1)), impl.ErrDirNotFound},
			{"link zero inode", g.Link(dir, 0, "a", cred(1)), impl.ErrInodeNotFound},
			{"link huge inode", g.Link(dir, 100000, "a", cred(1)), impl.ErrInodeNotFound},
			{"lookup zero dir", func() error { _, e := g.Lookup(0, "a"); return e }(), impl.ErrDirNotFound},
			{"lookup missing entry", func() error { _, e := g.Lookup(dir, "ghost"); return e }(), impl.ErrEntryNotFound},
			{"stat zero inode", func() error { _, e := g.Stat(0); return e }(), impl.ErrInodeNotFound},
			{"remove missing entry", g.Remove(dir, "ghost", cred(1)), impl.ErrEntryNotFound},
			{"remove empty name", g.Remove(dir, "", cred(1)), impl.ErrInvalidRequest},
			{"rename empty old", g.Rename(dir, "", "new", cred(1)), impl.ErrInvalidRequest},
			{"rename empty new", g.Rename(dir, "old", "", cred(1)), impl.ErrInvalidRequest},
			{"rename missing source", g.Rename(dir, "ghost", "g", cred(1)), impl.ErrEntryNotFound},
			{"setmode unknown", g.SetMode(999, 0o600), impl.ErrInodeNotFound},
			{"setowner unknown", g.SetOwner(999, 1), impl.ErrInodeNotFound},
		}
		ok := true
		detail := ""
		for _, tc := range cases {
			if !errors.Is(tc.err, tc.want) {
				ok = false
				detail = fmt.Sprintf("%s: got=%v want=%v", tc.name, tc.err, tc.want)
				break
			}
		}
		checks = append(checks, check("edge-out-of-range-ids", "空值/越界 ID 全部返回精确哨兵", ok, detail))
	}

	// Invalid mode never advances generation.
	{
		g := impl.NewProtectedHardlinkGate(impl.LinkConfig{MaxLinksPerFile: 8, MaxEntriesPerDir: 8})
		inode, _ := g.CreateInode("f", 1, 0o644, "fs-a")
		if err := g.SetMode(inode, 0o10000); !errors.Is(err, impl.ErrInvalidRequest) {
			checks = append(checks, check("edge-invalid-mode-gen", "非法模式拒绝", false, "err=%v", err))
		}
		st, _ := g.Stat(inode)
		checks = append(checks, check("edge-invalid-mode-gen", "非法模式不推进代际", st.Generation == 1 && st.Mode == 0o644,
			"gen=%d mode=%o", st.Generation, st.Mode))
	}

	// Rename to the same name is a successful no-op after adjudication.
	{
		g := impl.NewProtectedHardlinkGate(impl.LinkConfig{MaxLinksPerFile: 8, MaxEntriesPerDir: 8})
		dir, _ := g.CreateDirectory("d", 1, 0o777, false, "fs-a")
		inode, _ := g.CreateInode("f", 1, 0o644, "fs-a")
		if err := g.Link(dir, inode, "same", cred(1)); err != nil {
			checks = append(checks, check("edge-same-name-rename", "预置链接", false, "%v", err))
		}
		err := g.Rename(dir, "same", "same", cred(1))
		entry, lookupErr := g.Lookup(dir, "same")
		st, _ := g.Stat(inode)
		checks = append(checks, check("edge-same-name-rename", "同名改名幂等成功且计数不变",
			err == nil && lookupErr == nil && entry.ID == inode && st.Links == 2,
			"err=%v lookup=%v links=%d", err, lookupErr, st.Links))
	}

	// Snapshot round trip preserves full stats and IDs; corruption matrix.
	{
		g := impl.NewProtectedHardlinkGate(impl.LinkConfig{MaxLinksPerFile: 8, MaxEntriesPerDir: 8})
		dir, _ := g.CreateDirectory("d", 1000, 0o777, true, "fs-a")
		inode, _ := g.CreateInode("f", 1000, 0o644, "fs-a")
		if err := g.Link(dir, inode, "a", cred(1000)); err != nil {
			checks = append(checks, check("edge-snapshot-roundtrip", "预置", false, "%v", err))
		}
		before := g.Stats()
		data, err := g.Snapshot()
		if err != nil {
			checks = append(checks, check("edge-snapshot-roundtrip", "快照", false, "%v", err))
		}
		restored := impl.NewProtectedHardlinkGate(impl.LinkConfig{MaxLinksPerFile: 8, MaxEntriesPerDir: 8})
		if err := restored.Restore(data); err != nil {
			checks = append(checks, check("edge-snapshot-roundtrip", "恢复", false, "%v", err))
		}
		after := restored.Stats()
		entry, err := restored.Lookup(dir, "a")
		ok := after == before && err == nil && entry.ID == inode && entry.Links == 2 &&
			restored.Config() == g.Config()
		checks = append(checks, check("edge-snapshot-roundtrip", "快照恢复保持 ID/计数/配置", ok,
			"before=%+v after=%+v entry=%+v", before, after, entry))

		bad := [][]byte{nil, []byte(""), []byte("not-json"), []byte(`{`), []byte(`{"magic":"x","version":1}`)}
		atomicOK := true
		for i, b := range bad {
			if err := restored.Restore(b); !errors.Is(err, impl.ErrBadSnapshot) {
				atomicOK = false
				checks = append(checks, check("edge-snapshot-corrupt", fmt.Sprintf("坏快照#%d", i), false, "err=%v", err))
				break
			}
		}
		if atomicOK {
			if entry, err := restored.Lookup(dir, "a"); err != nil || entry.Links != 2 {
				atomicOK = false
			}
		}
		checks = append(checks, check("edge-snapshot-corrupt", "畸形快照拒绝且不破坏已恢复状态", atomicOK, ""))
	}

	// Sticky bit must not block Link creation itself (separate adjudication).
	{
		g := impl.NewProtectedHardlinkGate(impl.LinkConfig{MaxLinksPerFile: 8, MaxEntriesPerDir: 8})
		dir, _ := g.CreateDirectory("sticky", 1000, 0o777, true, "fs-a")
		inode, _ := g.CreateInode("f", 3000, 0o666, "fs-a")
		err := g.Link(dir, inode, "c", cred(2000)) // non-owner, target rw, dir rw
		checks = append(checks, check("edge-sticky-does-not-govern-link", "粘滞位不影响硬链接创建裁决",
			err == nil, "err=%v", err))
	}

	return checks
}
