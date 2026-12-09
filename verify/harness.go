package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	impl "gsb/batch68-go-safety-sys-10"
)

const snapshotMagic = "gsb/batch68-go-safety-sys-10/protected-hardlink-gate"

// Check is one deterministic acceptance assertion.
type Check struct {
	ID     string `json:"id"`
	Story  string `json:"story"`
	Pass   bool   `json:"pass"`
	Detail string `json:"detail"`
}

func check(id, story string, pass bool, format string, args ...any) Check {
	return Check{ID: id, Story: story, Pass: pass, Detail: fmt.Sprintf(format, args...)}
}

func allPass(checks []Check) bool {
	for _, c := range checks {
		if !c.Pass {
			return false
		}
	}
	return true
}

// Code maps a gate error to a stable short code for sampling reports.
func Code(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, impl.ErrInvalidRequest):
		return "invalid_request"
	case errors.Is(err, impl.ErrDirExists):
		return "dir_exists"
	case errors.Is(err, impl.ErrDirNotFound):
		return "dir_not_found"
	case errors.Is(err, impl.ErrInodeExists):
		return "inode_exists"
	case errors.Is(err, impl.ErrInodeNotFound):
		return "inode_not_found"
	case errors.Is(err, impl.ErrNameExists):
		return "name_exists"
	case errors.Is(err, impl.ErrEntryNotFound):
		return "entry_not_found"
	case errors.Is(err, impl.ErrIsDirectory):
		return "is_directory"
	case errors.Is(err, impl.ErrCrossDevice):
		return "cross_device"
	case errors.Is(err, impl.ErrLinkLimit):
		return "link_limit"
	case errors.Is(err, impl.ErrDirBudget):
		return "dir_budget"
	case errors.Is(err, impl.ErrPermissionDenied):
		return "permission_denied"
	case errors.Is(err, impl.ErrStickyDenied):
		return "sticky_denied"
	case errors.Is(err, impl.ErrStaleJudgement):
		return "stale_judgement"
	case errors.Is(err, impl.ErrBadSnapshot):
		return "bad_snapshot"
	default:
		return "unexpected:" + err.Error()
	}
}

func cred(uid uint32, caps ...impl.CapabilityMask) impl.Credential {
	var mask impl.CapabilityMask
	for _, cap := range caps {
		mask |= cap
	}
	return impl.Credential{UID: uid, Caps: mask}
}

// lab is a small setup helper over one gate with named handles.
type lab struct {
	g      *impl.ProtectedHardlinkGate
	dirs   map[string]impl.DirID
	inodes map[string]impl.InodeID
}

func newLab(cfg impl.LinkConfig) *lab {
	return &lab{
		g:      impl.NewProtectedHardlinkGate(cfg),
		dirs:   map[string]impl.DirID{},
		inodes: map[string]impl.InodeID{},
	}
}

func (l *lab) dir(name string, owner uint32, mode uint32, sticky bool, fs string) impl.DirID {
	id, err := l.g.CreateDirectory(name, owner, mode, sticky, fs)
	if err != nil {
		panic(fmt.Sprintf("setup dir %q: %v", name, err))
	}
	l.dirs[name] = id
	return id
}

func (l *lab) inode(name string, owner uint32, mode uint32, fs string) impl.InodeID {
	id, err := l.g.CreateInode(name, owner, mode, fs)
	if err != nil {
		panic(fmt.Sprintf("setup inode %q: %v", name, err))
	}
	l.inodes[name] = id
	return id
}

func (l *lab) link(dir, inodeName, name string, caller impl.Credential) error {
	return l.g.Link(l.dirs[dir], l.inodes[inodeName], name, caller)
}

// runStoryChecks replays every defect narrative from the task brief and
// verifies each symptom is impossible in the implemented gate.
func runStoryChecks() []Check {
	var checks []Check

	// S1: non-owner against a read-only / write-only target must be denied.
	{
		l := newLab(impl.LinkConfig{MaxLinksPerFile: 16, MaxEntriesPerDir: 16})
		l.dir("d", 1000, 0o777, false, "fs-a")
		l.inode("ro644", 1000, 0o644, "fs-a")
		l.inode("ro444", 1000, 0o444, "fs-a")
		l.inode("wo222", 1000, 0o222, "fs-a")
		l.inode("rw666", 1000, 0o666, "fs-a")
		for _, tc := range []struct{ inode, name string }{
			{"ro644", "k1"}, {"ro444", "k2"}, {"wo222", "k3"},
		} {
			before, _ := l.g.Stat(l.inodes[tc.inode])
			err := l.link("d", tc.inode, tc.name, cred(2000))
			after, _ := l.g.Stat(l.inodes[tc.inode])
			_, lookupErr := l.g.Lookup(l.dirs["d"], tc.name)
			checks = append(checks, check(
				"story-readwrite-required-"+tc.inode,
				"非属主对仅读/仅写目标建链必须拒绝",
				errors.Is(err, impl.ErrPermissionDenied) && after.Links == before.Links && errors.Is(lookupErr, impl.ErrEntryNotFound),
				"err=%s links %d->%d lookup=%s", Code(err), before.Links, after.Links, Code(lookupErr)))
		}
		if err := l.link("d", "rw666", "k4", cred(2000)); err != nil {
			checks = append(checks, check("story-rw-target-allowed", "同时可读可写的非属主放行", false, "unexpected %v", err))
		} else {
			st, _ := l.g.Stat(l.inodes["rw666"])
			checks = append(checks, check("story-rw-target-allowed", "同时可读可写的非属主放行", st.Links == 2, "links=%d", st.Links))
		}
	}

	// S2: every failure class leaves target link count and entries untouched.
	{
		l := newLab(impl.LinkConfig{MaxLinksPerFile: 2, MaxEntriesPerDir: 8})
		l.dir("d", 1000, 0o777, false, "fs-a")
		l.inode("secret", 1000, 0o000, "fs-a")
		l.inode("normal", 1000, 0o644, "fs-a")
		l.inode("otherfs", 1000, 0o644, "fs-b")
		l.link("d", "normal", "dup", cred(1000)) // first link fills the one allowed extra (max links=2)

		type failureCase struct {
			id     string
			dir    impl.DirID
			target impl.InodeID
			name   string
			caller impl.Credential
			want   string
			inode  impl.InodeID
		}
		cases := []failureCase{
			{"failure-permission", l.dirs["d"], l.inodes["secret"], "p", cred(2000), "permission_denied", l.inodes["secret"]},
			{"failure-duplicate", l.dirs["d"], l.inodes["normal"], "dup", cred(1000), "name_exists", l.inodes["normal"]},
			{"failure-empty-name", l.dirs["d"], l.inodes["normal"], "", cred(1000), "invalid_request", l.inodes["normal"]},
			{"failure-unknown-dir", 999, l.inodes["normal"], "x", cred(1000), "dir_not_found", l.inodes["normal"]},
			{"failure-unknown-inode", l.dirs["d"], 999, "x", cred(1000), "inode_not_found", 0},
			{"failure-cross-fs", l.dirs["d"], l.inodes["otherfs"], "cf", cred(1000), "cross_device", l.inodes["otherfs"]},
			{"failure-link-limit", l.dirs["d"], l.inodes["normal"], "over", cred(1000), "link_limit", l.inodes["normal"]},
		}
		for _, tc := range cases {
			before := 0
			if tc.inode != 0 {
				if st, err := l.g.Stat(tc.inode); err == nil {
					before = st.Links
				}
			}
			entriesBefore := l.g.Stats().Entries
			err := l.g.Link(tc.dir, tc.target, tc.name, tc.caller)
			after := 0
			if tc.inode != 0 {
				if st, err := l.g.Stat(tc.inode); err == nil {
					after = st.Links
				}
			}
			entriesAfter := l.g.Stats().Entries
			ok := Code(err) == tc.want && after == before && entriesAfter == entriesBefore
			detail := fmt.Sprintf("got=%s want=%s links=%d->%d entries=%d->%d", Code(err), tc.want, before, after, entriesBefore, entriesAfter)
			if tc.name != "" && tc.want != "name_exists" && tc.dir == l.dirs["d"] {
				if _, lookupErr := l.g.Lookup(tc.dir, tc.name); !errors.Is(lookupErr, impl.ErrEntryNotFound) {
					ok = false
					detail += " lookup=" + Code(lookupErr)
				}
			}
			checks = append(checks, check(tc.id, "失败路径整次拒绝且计数变化为0", ok, detail))
		}
	}

	// S3: sticky directory denies non-owner delete/rename; owner/dir-owner/root allowed.
	{
		l := newLab(impl.LinkConfig{MaxLinksPerFile: 16, MaxEntriesPerDir: 16})
		l.dir("sticky", 1000, 0o777, true, "fs-a")
		l.inode("f1", 1000, 0o644, "fs-a")
		l.inode("f2", 3000, 0o666, "fs-a")
		l.inode("f3", 4000, 0o666, "fs-a")
		must(l, l.link("sticky", "f1", "a", cred(1000)))
		must(l, l.link("sticky", "f2", "c", cred(3000)))
		must(l, l.link("sticky", "f3", "e", cred(0)))

		errRemove := l.g.Remove(l.dirs["sticky"], "a", cred(2000))
		errRename := l.g.Rename(l.dirs["sticky"], "a", "b", cred(2000))
		st := l.g.Stats()
		entryA, lookupErr := l.g.Lookup(l.dirs["sticky"], "a")
		checks = append(checks, check("story-sticky-deny", "粘滞目录非属主删除/改名他人文件被拒绝",
			errors.Is(errRemove, impl.ErrStickyDenied) && errors.Is(errRename, impl.ErrStickyDenied) &&
				st.StickyDenials == 2 && lookupErr == nil && entryA.ID == l.inodes["f1"] && entryA.Links == 2,
			"remove=%s rename=%s stickyDenials=%d", Code(errRemove), Code(errRename), st.StickyDenials))

		if err := l.g.Remove(l.dirs["sticky"], "a", cred(1000)); err != nil {
			checks = append(checks, check("story-sticky-file-owner", "文件属主可在粘滞目录删除", false, "%v", err))
		}
		if err := l.g.Rename(l.dirs["sticky"], "c", "d", cred(1000)); err != nil {
			checks = append(checks, check("story-sticky-dir-owner", "目录属主可在粘滞目录改名他人文件", false, "%v", err))
		} else if entry, err := l.g.Lookup(l.dirs["sticky"], "d"); err != nil || entry.ID != l.inodes["f2"] {
			checks = append(checks, check("story-sticky-dir-owner", "目录属主改名后指向不变", false, "entry=%+v err=%v", entry, err))
		}
		if err := l.g.Remove(l.dirs["sticky"], "e", cred(0)); err != nil {
			checks = append(checks, check("story-sticky-root", "uid0 可在粘滞目录删除他人文件", false, "%v", err))
		}
		checks = append(checks, check("story-sticky-all-allowed", "粘滞放行路径全部成功", true, "file-owner remove / dir-owner rename / root remove"))
	}

	// S4: directory target and cross-FS reject before any entry/count mutation.
	{
		l := newLab(impl.LinkConfig{MaxLinksPerFile: 16, MaxEntriesPerDir: 16})
		l.dir("d", 1000, 0o777, false, "fs-a")
		l.inode("f", 1000, 0o644, "fs-a")
		l.inode("x", 1000, 0o644, "fs-b")
		before, _ := l.g.Stat(l.inodes["x"])
		err := l.link("d", "x", "cf", cred(1000))
		after, _ := l.g.Stat(l.inodes["x"])
		_, lookupErr := l.g.Lookup(l.dirs["d"], "cf")
		checks = append(checks, check("story-cross-fs", "跨文件系统目标拒绝且无残留",
			errors.Is(err, impl.ErrCrossDevice) && after.Links == before.Links && errors.Is(lookupErr, impl.ErrEntryNotFound),
			"err=%s links=%d->%d", Code(err), before.Links, after.Links))

		// A directory-kind inode can only enter the gate through a validated
		// snapshot document; mutate our own snapshot kind and restore it.
		data, err := l.g.Snapshot()
		if err != nil {
			checks = append(checks, check("story-dir-target", "快照构造目录目标", false, "snapshot: %v", err))
		} else {
			var doc map[string]any
			if err := json.Unmarshal(data, &doc); err != nil {
				checks = append(checks, check("story-dir-target", "快照解析", false, "%v", err))
			} else {
				inodes, _ := doc["inodes"].([]any)
				info := inodes[0].(map[string]any)["info"].(map[string]any)
				info["Kind"] = 2 // KindDirectory
				mutated, _ := json.Marshal(doc)
				restored := impl.NewProtectedHardlinkGate(impl.LinkConfig{MaxLinksPerFile: 16, MaxEntriesPerDir: 16})
				if err := restored.Restore(mutated); err != nil {
					checks = append(checks, check("story-dir-target", "变异快照可恢复", false, "restore: %v", err))
				} else {
					dirID := l.dirs["d"]
					dirInodeID := impl.InodeID(info["ID"].(float64))
					linksBefore, _ := restored.Stat(dirInodeID)
					err := restored.Link(dirID, dirInodeID, "dir-target", cred(1000))
					linksAfter, _ := restored.Stat(dirInodeID)
					_, lookupErr := restored.Lookup(dirID, "dir-target")
					checks = append(checks, check("story-dir-target", "目录目标拒绝且不建目录项",
						errors.Is(err, impl.ErrIsDirectory) && linksAfter.Links == linksBefore.Links && errors.Is(lookupErr, impl.ErrEntryNotFound),
						"err=%s links=%d->%d lookup=%s", Code(err), linksBefore.Links, linksAfter.Links, Code(lookupErr)))
				}
			}
		}
	}

	// S5: MaxLinksPerFile is an exact hard ceiling with no residual entry.
	{
		l := newLab(impl.LinkConfig{MaxLinksPerFile: 3, MaxEntriesPerDir: 64})
		l.dir("d", 1000, 0o777, false, "fs-a")
		inode := l.inode("f", 1000, 0o644, "fs-a")
		for i := 0; i < 2; i++ { // initial Links=1, ceiling 3 -> exactly two extra links
			if err := l.g.Link(l.dirs["d"], inode, fmt.Sprintf("ok%d", i), cred(1000)); err != nil {
				checks = append(checks, check("story-limit", "上限内链接成功", false, "ok%d: %v", i, err))
			}
		}
		err := l.g.Link(l.dirs["d"], inode, "over", cred(1000))
		st, _ := l.g.Stat(inode)
		_, lookupErr := l.g.Lookup(l.dirs["d"], "over")
		stats := l.g.Stats()
		checks = append(checks, check("story-limit-exact", "达到 MaxLinksPerFile 后一律拒绝且无半创建项",
			errors.Is(err, impl.ErrLinkLimit) && st.Links == 3 && errors.Is(lookupErr, impl.ErrEntryNotFound) &&
				stats.Entries == 2 && stats.Links == 2,
			"err=%s links=%d entries=%d linkCounter=%d", Code(err), st.Links, stats.Entries, stats.Links))
	}

	// S6: directory entry budget is exact.
	{
		l := newLab(impl.LinkConfig{MaxLinksPerFile: 64, MaxEntriesPerDir: 2})
		l.dir("d", 1000, 0o777, false, "fs-a")
		f1 := l.inode("f1", 1000, 0o644, "fs-a")
		f2 := l.inode("f2", 1000, 0o644, "fs-a")
		f3 := l.inode("f3", 1000, 0o644, "fs-a")
		must(l, l.g.Link(l.dirs["d"], f1, "a", cred(1000)))
		must(l, l.g.Link(l.dirs["d"], f2, "b", cred(1000)))
		err := l.g.Link(l.dirs["d"], f3, "c", cred(1000))
		stats := l.g.Stats()
		_, lookupErr := l.g.Lookup(l.dirs["d"], "c")
		checks = append(checks, check("story-budget-exact", "MaxEntriesPerDir 满后拒绝",
			errors.Is(err, impl.ErrDirBudget) && stats.Entries == 2 && errors.Is(lookupErr, impl.ErrEntryNotFound),
			"err=%s entries=%d", Code(err), stats.Entries))
	}

	// S7: snapshot corruption matrix is atomic.
	{
		l := newLab(impl.LinkConfig{MaxLinksPerFile: 8, MaxEntriesPerDir: 8})
		l.dir("d", 1000, 0o777, false, "fs-a")
		l.inode("f", 1000, 0o600, "fs-a")
		must(l, l.link("d", "f", "a", cred(1000)))
		valid, _ := l.g.Snapshot()
		corruptions := [][]byte{nil, {}, []byte("broken"), []byte(`{"magic":"nope","version":1}`),
			[]byte(`{"magic":"` + snapshotMagic + `","version":99}`),
			append(append([]byte(nil), valid...), []byte(`{"trailing":true}`)...),
			[]byte(`{"magic":"` + snapshotMagic + `","version":1,"dirs":[],"inodes":[],"stats":{"Inodes":9}}`)}
		allAtomic := true
		var first string
		for i, bad := range corruptions {
			if err := l.g.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
				allAtomic = false
				first = fmt.Sprintf("corruption %d err=%v want ErrBadSnapshot", i, err)
				break
			}
			st, err := l.g.Stat(l.inodes["f"])
			if err != nil || st.Mode != 0o600 || st.Links != 2 {
				allAtomic = false
				first = fmt.Sprintf("corruption %d changed state: %+v %v", i, st, err)
				break
			}
		}
		if err := l.g.Restore(valid); err != nil {
			allAtomic = false
			first = "valid restore after corruptions: " + err.Error()
		}
		checks = append(checks, check("story-snapshot-corrupt-atomic", "畸形快照全部 ErrBadSnapshot 且状态不变", allAtomic, first))
	}

	// S8: zero-value gate is usable (nil/empty construction edge).
	{
		var g impl.ProtectedHardlinkGate
		id, err := g.CreateDirectory("d", 1, 0o777, false, "fs-a")
		if err != nil {
			checks = append(checks, check("story-zero-value-gate", "零值 Gate 可惰性初始化", false, "CreateDirectory: %v", err))
		} else {
			in, err := g.CreateInode("f", 1, 0o644, "fs-a")
			if err == nil {
				err = g.Link(id, in, "a", cred(1))
			}
			checks = append(checks, check("story-zero-value-gate", "零值 Gate 可完成链接", err == nil, "err=%v", err))
		}
	}

	// S9: duplicate registration sentinels.
	{
		l := newLab(impl.LinkConfig{MaxLinksPerFile: 8, MaxEntriesPerDir: 8})
		_, errD := l.g.CreateDirectory("dup", 1, 0o777, false, "fs-a")
		_, errD2 := l.g.CreateDirectory("dup", 1, 0o777, false, "fs-a")
		_, errI := l.g.CreateInode("dupf", 1, 0o644, "fs-a")
		_, errI2 := l.g.CreateInode("dupf", 1, 0o644, "fs-a")
		_ = errI
		checks = append(checks, check("story-duplicate-registration", "重名目录/索引节点注册被拒绝",
			errors.Is(errD, nil) && errors.Is(errD2, impl.ErrDirExists) && errors.Is(errI2, impl.ErrInodeExists),
			"dir=%v/%v inode=%v/%v", Code(errD), Code(errD2), Code(errI), Code(errI2)))
	}

	return checks
}

func must(l *lab, err error) {
	if err != nil {
		panic(fmt.Sprintf("setup/unexpected error: %v", err))
	}
}

// StoryReport bundles story checks and a rendered table.
type StoryReport struct {
	Checks []Check `json:"checks"`
	Pass   bool    `json:"pass"`
	Table  string  `json:"table"`
}

// RunStories builds the deterministic defect-story report.
func RunStories() *StoryReport {
	checks := runStoryChecks()
	return &StoryReport{Checks: checks, Pass: allPass(checks), Table: renderCheckTable(checks)}
}

func renderCheckTable(checks []Check) string {
	rows := make([]string, 0, len(checks))
	for _, c := range checks {
		mark := "PASS"
		if !c.Pass {
			mark = "FAIL"
		}
		rows = append(rows, fmt.Sprintf("[%s] %-38s %s", mark, c.ID, c.Detail))
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i] < rows[j] })
	return stringsJoin(rows, "\n")
}

func stringsJoin(rows []string, sep string) string {
	out := ""
	for i, r := range rows {
		if i > 0 {
			out += sep
		}
		out += r
	}
	return out
}

// ---- Face 1: metered snapshot / judgement / step budget ----

type Face1Report struct {
	LinkCalls  int      `json:"linkCalls"`
	Snapshots  int64    `json:"snapshots"`
	Judgements int64    `json:"judgements"`
	MaxSteps   int      `json:"maxSteps"`
	BudgetOK   bool     `json:"budgetOk"`
	MatrixOK   bool     `json:"matrixOk"`
	Pass       bool     `json:"pass"`
	StepTable  string   `json:"stepTable"`
	Violations []string `json:"violations,omitempty"`
}

func RunFace1() *Face1Report {
	g := impl.NewProtectedHardlinkGate(impl.LinkConfig{MaxLinksPerFile: 32, MaxEntriesPerDir: 64})
	dir, _ := g.CreateDirectory("d", 1000, 0o777, false, "fs-a")
	inode, _ := g.CreateInode("f", 1000, 0o644, "fs-a")

	type row struct {
		Name   string
		Caller impl.Credential
		Want   string
		Steps  int
		Err    error
	}
	rows := []row{
		{"owner", cred(1000), "ok", 2, nil},
		{"other-rw", cred(2000), "permission_denied", 3, impl.ErrPermissionDenied}, // 0644 other read-only
		{"cap", cred(2000, impl.CapFowner), "ok", 1, nil},
		{"root", cred(0), "ok", 1, nil},
	}
	// Recreate a 0666 inode for the non-owner rw success path.
	rwInode, _ := g.CreateInode("rw", 1000, 0o666, "fs-a")
	rows = append(rows, row{"other-rw-666", cred(2000), "ok", 3, nil})

	stepLines := []string{"scenario          result        steps  snapshots judgements"}
	matrixOK := true
	for i, r := range rows {
		target := inode
		if r.Name == "other-rw-666" {
			target = rwInode
		}
		linkName := fmt.Sprintf("f1-%d", i)
		err := g.Link(dir, target, linkName, r.Caller)
		got := Code(err)
		wantCode := r.Want
		if r.Want == "ok" {
			wantCode = "ok"
		}
		meter := g.Meter()
		rec := meter.Trace[len(meter.Trace)-1]
		ok := got == wantCode && rec.DecisionSteps == r.Steps && rec.Snapshots <= 1 && rec.Judgements <= 1
		if !ok {
			matrixOK = false
		}
		stepLines = append(stepLines, fmt.Sprintf("%-17s %-12s %5d  %9d %10d  (trace steps=%d)",
			r.Name, got, r.Steps, rec.Snapshots, rec.Judgements, rec.DecisionSteps))
		if !errors.Is(err, r.Err) && !(r.Err == nil && err == nil) {
			matrixOK = false
		}
	}

	meter := g.Meter()
	violations := []string{}
	for _, rec := range meter.Trace {
		if rec.Snapshots > 1 {
			violations = append(violations, fmt.Sprintf("seq %d snapshots=%d", rec.Seq, rec.Snapshots))
		}
		if rec.Judgements > 1 {
			violations = append(violations, fmt.Sprintf("seq %d judgements=%d", rec.Seq, rec.Judgements))
		}
		if rec.DecisionSteps > 3 {
			violations = append(violations, fmt.Sprintf("seq %d steps=%d", rec.Seq, rec.DecisionSteps))
		}
	}
	// Every Link in this matrix reaches adjudication, so billed totals equal calls.
	if meter.Snapshots != meter.LinkCalls || meter.Judgements != meter.LinkCalls {
		violations = append(violations, fmt.Sprintf("totals snaps=%d judg=%d calls=%d", meter.Snapshots, meter.Judgements, meter.LinkCalls))
	}
	budgetOK := len(violations) == 0 && meter.MaxDecisionSteps <= 3

	return &Face1Report{
		LinkCalls:  int(meter.LinkCalls),
		Snapshots:  meter.Snapshots,
		Judgements: meter.Judgements,
		MaxSteps:   meter.MaxDecisionSteps,
		BudgetOK:   budgetOK,
		MatrixOK:   matrixOK,
		Pass:       budgetOK && matrixOK,
		StepTable:  stringsJoin(stepLines, "\n"),
		Violations: violations,
	}
}

// ---- Face 2: high-volume randomized sampling with invariant checks ----

type CategoryStat struct {
	Samples    int `json:"samples"`
	Matched    int `json:"matched"`
	Allowances int `json:"allowances"`
}

type SampleResult struct {
	Category  string `json:"category"`
	Expected  string `json:"expected"`
	Actual    string `json:"actual"`
	Match     bool   `json:"match"`
	Invariant bool   `json:"invariant"`
	Detail    string `json:"detail,omitempty"`
}

type Face2Report struct {
	Samples             int                      `json:"samples"`
	Matched             int                      `json:"matched"`
	Allowances          int                      `json:"allowances"`
	Mismatches          int                      `json:"mismatches"`
	InvariantViolations int                      `json:"invariantViolations"`
	ElapsedMS           int64                    `json:"elapsedMs"`
	Pass                bool                     `json:"pass"`
	Categories          map[string]*CategoryStat `json:"categories"`
	FirstMismatches     []string                 `json:"firstMismatches"`
	Events              []SampleResult           `json:"-"`
}

var modePool = []uint32{0o000, 0o400, 0o200, 0o444, 0o222, 0o600, 0o644, 0o622, 0o644, 0o664, 0o662, 0o666, 0o755, 0o777}
var dirModePool = []uint32{0o777, 0o755, 0o555, 0o700, 0o777}
var fsPool = []string{"fs-a", "fs-b"}

// oracleLink is an independent re-implementation of the spec decision used
// only to classify randomly generated requests.
func oracleLink(dirOwner uint32, dirMode uint32, dirSticky bool, dirFS string,
	inOwner uint32, inMode uint32, inGen int, inLinks int, inKind impl.InodeKind, inFS string,
	nameExists bool, entries int, maxLinks, maxEntries int, caller impl.Credential, name string,
	dirExists, inExists bool) string {
	_ = dirSticky // sticky never governs Link
	if name == "" {
		return "invalid_request"
	}
	if !dirExists {
		return "dir_not_found"
	}
	if !inExists {
		return "inode_not_found"
	}
	if inKind != impl.KindFile {
		return "is_directory"
	}
	if dirFS != inFS {
		return "cross_device"
	}
	if nameExists {
		return "name_exists"
	}
	if maxLinks > 0 && inLinks >= maxLinks {
		return "link_limit"
	}
	if maxEntries > 0 && entries >= maxEntries {
		return "dir_budget"
	}
	priv := caller.UID == 0 || caller.Caps&impl.CapFowner != 0
	if !priv {
		var dirBits uint32
		if caller.UID == dirOwner {
			dirBits = (dirMode >> 6) & 0o7
		} else {
			dirBits = dirMode & 0o7
		}
		if dirBits&0o2 == 0 {
			return "permission_denied"
		}
		if caller.UID != inOwner {
			var bits uint32
			if caller.UID == inOwner {
				bits = (inMode >> 6) & 0o7
			} else {
				bits = inMode & 0o7
			}
			if bits&0o4 == 0 || bits&0o2 == 0 {
				return "permission_denied"
			}
		}
	}
	return "ok"
}

func RunFace2(samples int, seed int64) *Face2Report {
	start := time.Now()
	rng := rand.New(rand.NewSource(seed))
	report := &Face2Report{Categories: map[string]*CategoryStat{}}
	events := make([]SampleResult, 0, samples)
	firstMismatches := []string{}

	bump := func(cat string, matched, allowance bool) *CategoryStat {
		cs := report.Categories[cat]
		if cs == nil {
			cs = &CategoryStat{}
			report.Categories[cat] = cs
		}
		cs.Samples++
		if matched {
			cs.Matched++
		}
		if allowance {
			cs.Allowances++
		}
		return cs
	}

	for i := 0; i < samples; i++ {
		maxLinks := []int{0, 1, 2, 3, 5, 8}[rng.Intn(6)]
		maxEntries := []int{0, 1, 2, 3, 5, 8}[rng.Intn(6)]
		l := newLab(impl.LinkConfig{MaxLinksPerFile: maxLinks, MaxEntriesPerDir: maxEntries})

		dirOwner := []uint32{1000, 2000, 0}[rng.Intn(3)]
		dirMode := dirModePool[rng.Intn(len(dirModePool))]
		dirSticky := rng.Intn(2) == 1
		dirFS := fsPool[rng.Intn(2)]
		dirName := fmt.Sprintf("d%d", i)
		dirID := l.dir(dirName, dirOwner, dirMode, dirSticky, dirFS)

		inCount := 1 + rng.Intn(2)
		type inSpec struct {
			id    impl.InodeID
			owner uint32
			mode  uint32
			fs    string
			links int
		}
		inodes := make([]inSpec, 0, inCount)
		for j := 0; j < inCount; j++ {
			owner := []uint32{1000, 2000, 3000, 0}[rng.Intn(4)]
			mode := modePool[rng.Intn(len(modePool))]
			fs := fsPool[rng.Intn(2)]
			name := fmt.Sprintf("f%d-%d", i, j)
			id := l.inode(name, owner, mode, fs)
			inodes = append(inodes, inSpec{id: id, owner: owner, mode: mode, fs: fs, links: 1})
		}

		// Pre-populate a few valid entries using a privileged caller so setup
		// never perturbs the permission matrix under test.
		entryNames := map[string]bool{}
		preEntries := rng.Intn(3)
		for k := 0; k < preEntries; k++ {
			idx := rng.Intn(len(inodes))
			in := inodes[idx]
			nm := fmt.Sprintf("pre-%d-%d", i, k)
			if err := l.g.Link(dirID, in.id, nm, cred(0, impl.CapFowner)); err == nil {
				entryNames[nm] = true
				inodes[idx].links++
			}
		}
		entriesNow := len(entryNames)

		// Choose the request shape.
		targetIdx := rng.Intn(len(inodes))
		target := inodes[targetIdx]
		reqName := fmt.Sprintf("req-%d", i)
		nameExists := false
		if rng.Intn(4) == 0 && entriesNow > 0 {
			for nm := range entryNames {
				reqName = nm
				nameExists = true
				break
			}
		}
		callerUID := []uint32{1000, 2000, 3000, 0}[rng.Intn(4)]
		var caps impl.CapabilityMask
		if rng.Intn(5) == 0 {
			caps = impl.CapFowner
		}
		caller := cred(callerUID, caps)

		dirExists := true
		reqDir := dirID
		if rng.Intn(12) == 0 {
			reqDir = 999
			dirExists = false
		}
		inExists := true
		reqTarget := target.id
		if rng.Intn(12) == 0 {
			reqTarget = 999
			inExists = false
		}
		if rng.Intn(20) == 0 {
			reqName = ""
		}

		expected := oracleLink(dirOwner, dirMode, dirSticky, dirFS,
			target.owner, target.mode, 1, target.links, impl.KindFile, target.fs,
			nameExists, entriesNow, maxLinks, maxEntries, caller, reqName, dirExists, inExists)
		category := expected
		if expected == "ok" {
			category = "success"
		}

		beforeStat, _ := l.g.Stat(target.id)
		beforeEntries := l.g.Stats().Entries
		_, beforeLookupErr := l.g.Lookup(dirID, reqName)
		nameExistedBefore := beforeLookupErr == nil

		err := l.g.Link(reqDir, reqTarget, reqName, caller)
		actual := Code(err)

		afterStat, statErr := l.g.Stat(target.id)
		afterEntries := l.g.Stats().Entries

		invariant := true
		detail := ""
		if actual == "ok" {
			if err != nil || afterStat.Links != beforeStat.Links+1 || afterEntries != beforeEntries+1 {
				invariant = false
				detail = fmt.Sprintf("success count drift links %d->%d entries %d->%d", beforeStat.Links, afterStat.Links, beforeEntries, afterEntries)
			}
			if entry, lerr := l.g.Lookup(dirID, reqName); lerr != nil || entry.ID != reqTarget {
				invariant = false
				detail += " entry missing/wrong"
			}
		} else {
			if statErr == nil && afterStat.Links != beforeStat.Links {
				invariant = false
				detail = fmt.Sprintf("rejected link count changed %d->%d", beforeStat.Links, afterStat.Links)
			}
			if afterEntries != beforeEntries {
				invariant = false
				detail += fmt.Sprintf(" entries changed %d->%d", beforeEntries, afterEntries)
			}
			if nameExistedBefore {
				if _, lerr := l.g.Lookup(dirID, reqName); lerr != nil {
					invariant = false
					detail += " pre-existing entry vanished"
				}
			} else if reqName != "" && dirExists {
				if _, lerr := l.g.Lookup(dirID, reqName); !errors.Is(lerr, impl.ErrEntryNotFound) {
					invariant = false
					detail += " residual entry after rejection"
				}
			}
		}

		match := actual == expected
		allowance := expected != "ok" && actual == "ok"
		bump(category, match, allowance)
		if match {
			report.Matched++
		} else {
			report.Mismatches++
			if len(firstMismatches) < 20 {
				firstMismatches = append(firstMismatches, fmt.Sprintf("sample %d cat=%s expected=%s actual=%s %s", i, category, expected, actual, detail))
			}
		}
		if !invariant {
			report.InvariantViolations++
			if len(firstMismatches) < 20 {
				firstMismatches = append(firstMismatches, fmt.Sprintf("sample %d INVARIANT %s", i, detail))
			}
		}
		if allowance {
			report.Allowances++
		}
		events = append(events, SampleResult{Category: category, Expected: expected, Actual: actual, Match: match, Invariant: invariant, Detail: detail})
	}

	report.Samples = samples
	report.ElapsedMS = time.Since(start).Milliseconds()
	report.FirstMismatches = firstMismatches
	report.Events = events
	report.Pass = report.Mismatches == 0 && report.InvariantViolations == 0 && report.Allowances == 0
	return report
}

// ---- Concurrency stress and race scenarios ----

type StressConfig struct {
	Workers  int
	Requests int
	Seed     int64
}

type StressReport struct {
	Workers           int      `json:"workers"`
	Requests          int      `json:"requests"`
	TotalCalls        int64    `json:"totalCalls"`
	LinkOK            int64    `json:"linkOk"`
	LinkReject        int64    `json:"linkReject"`
	RemoveOK          int64    `json:"removeOk"`
	RenameOK          int64    `json:"renameOk"`
	AdminCalls        int64    `json:"adminCalls"`
	Unexpected        int64    `json:"unexpected"`
	UnexpectedSamples []string `json:"unexpectedSamples,omitempty"`
	ReconcileOK       bool     `json:"reconcileOk"`
	ReconcileDetail   string   `json:"reconcileDetail,omitempty"`
	InvariantOK       bool     `json:"invariantOk"`
	InvariantDetail   string   `json:"invariantDetail,omitempty"`
	ExternalOK        bool     `json:"externalOk"`
	ExternalDetail    string   `json:"externalDetail,omitempty"`
	StaleFences       int64    `json:"staleFences"`
	LatencyP50NS      int64    `json:"latencyP50Ns"`
	LatencyP95NS      int64    `json:"latencyP95Ns"`
	LatencyP99NS      int64    `json:"latencyP99Ns"`
	GoroutinesBefore  int      `json:"goroutinesBefore"`
	GoroutinesAfter   int      `json:"goroutinesAfter"`
	Pass              bool     `json:"pass"`
}

var knownCodes = map[string]bool{
	"ok": true, "invalid_request": true, "dir_exists": true, "dir_not_found": true,
	"inode_exists": true, "inode_not_found": true, "name_exists": true, "entry_not_found": true,
	"is_directory": true, "cross_device": true, "link_limit": true, "dir_budget": true,
	"permission_denied": true, "sticky_denied": true, "stale_judgement": true, "bad_snapshot": true,
}

type entryModel struct {
	mu      sync.Mutex
	entries map[impl.DirID]map[string]impl.InodeID
}

func newEntryModel() *entryModel {
	return &entryModel{entries: map[impl.DirID]map[string]impl.InodeID{}}
}

func (m *entryModel) add(dir impl.DirID, name string, inode impl.InodeID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries[dir] == nil {
		m.entries[dir] = map[string]impl.InodeID{}
	}
	m.entries[dir][name] = inode
}

func (m *entryModel) remove(dir impl.DirID, name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d := m.entries[dir]; d != nil {
		delete(d, name)
	}
}

func (m *entryModel) rename(dir impl.DirID, old, new string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d := m.entries[dir]
	if d == nil {
		return
	}
	if id, ok := d[old]; ok {
		delete(d, old)
		d[new] = id
	}
}

func (m *entryModel) snapshot() map[impl.DirID]map[string]impl.InodeID {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[impl.DirID]map[string]impl.InodeID{}
	for d, names := range m.entries {
		cp := map[string]impl.InodeID{}
		for n, id := range names {
			cp[n] = id
		}
		out[d] = cp
	}
	return out
}

func percentile(sorted []int64, p float64) int64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(float64(len(sorted)-1) * p)
	return sorted[idx]
}

// RunStress runs a mixed concurrent workload and reconciles the gate against
// the harness entry model plus per-inode link counts.
func RunStress(cfg StressConfig) *StressReport {
	if cfg.Workers <= 0 {
		cfg.Workers = 16
	}
	if cfg.Requests <= 0 {
		cfg.Requests = 4000
	}
	g := impl.NewProtectedHardlinkGate(impl.LinkConfig{MaxLinksPerFile: 100000, MaxEntriesPerDir: 100000})

	dirNames := []string{"d0", "d1", "d2", "d3"}
	dirIDs := map[string]impl.DirID{}
	dirModes := []uint32{0o777, 0o777, 0o755, 0o1777}
	for i, dn := range dirNames {
		sticky := i == 3
		id, err := g.CreateDirectory(dn, uint32(1000+i), dirModes[i], sticky, "fs-a")
		if err != nil {
			panic(err)
		}
		dirIDs[dn] = id
	}
	inodeNames := []string{"i0", "i1", "i2", "i3", "i4", "i5", "i6", "i7"}
	inodeIDs := map[string]impl.InodeID{}
	inodeOwners := []uint32{1000, 1000, 2000, 2000, 3000, 3000, 1000, 4000}
	inodeModes := []uint32{0o666, 0o644, 0o666, 0o000, 0o666, 0o222, 0o600, 0o666}
	for i, inn := range inodeNames {
		id, err := g.CreateInode(inn, inodeOwners[i], inodeModes[i], "fs-a")
		if err != nil {
			panic(err)
		}
		inodeIDs[inn] = id
	}
	namePool := make([]string, 40)
	for i := range namePool {
		namePool[i] = fmt.Sprintf("n%02d", i)
	}
	renamePool := make([]string, 24)
	for i := range renamePool {
		renamePool[i] = fmt.Sprintf("r%02d", i)
	}
	allNames := append(append([]string{}, namePool...), renamePool...)

	model := newEntryModel()
	report := &StressReport{Workers: cfg.Workers, Requests: cfg.Requests, GoroutinesBefore: countGoroutines()}
	var unexpected int64
	var unexpectedMu sync.Mutex
	samples := []string{}
	var wg sync.WaitGroup
	perWorker := cfg.Requests / cfg.Workers
	var latMu sync.Mutex
	latencies := make([]int64, 0, cfg.Requests)

	noteUnexpected := func(err error) {
		atomic.AddInt64(&unexpected, 1)
		unexpectedMu.Lock()
		if len(samples) < 12 {
			samples = append(samples, Code(err)+": "+err.Error())
		}
		unexpectedMu.Unlock()
	}

	for w := 0; w < cfg.Workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			wr := rand.New(rand.NewSource(cfg.Seed + int64(worker)*7919 + 1))
			localLat := make([]int64, 0, perWorker)
			for op := 0; op < perWorker; op++ {
				start := time.Now()
				kind := wr.Intn(100)
				dn := dirNames[wr.Intn(len(dirNames))]
				dirID := dirIDs[dn]
				inName := inodeNames[wr.Intn(len(inodeNames))]
				inID := inodeIDs[inName]
				caller := cred([]uint32{1000, 1000, 2000, 3000, 0}[wr.Intn(5)])
				if wr.Intn(8) == 0 {
					caller.Caps = impl.CapFowner
				}
				var err error
				switch {
				case kind < 45: // Link
					nm := namePool[wr.Intn(len(namePool))]
					err = g.Link(dirID, inID, nm, caller)
					code := Code(err)
					if !knownCodes[code] {
						noteUnexpected(err)
					}
					if err == nil {
						atomic.AddInt64(&report.LinkOK, 1)
						model.add(dirID, nm, inID)
					} else {
						atomic.AddInt64(&report.LinkReject, 1)
					}
					atomic.AddInt64(&report.TotalCalls, 1)
				case kind < 65: // Remove
					nm := allNames[wr.Intn(len(allNames))]
					err = g.Remove(dirID, nm, caller)
					if !knownCodes[Code(err)] {
						noteUnexpected(err)
					}
					if err == nil {
						atomic.AddInt64(&report.RemoveOK, 1)
						model.remove(dirID, nm)
					}
					atomic.AddInt64(&report.TotalCalls, 1)
				case kind < 80: // Rename
					old := namePool[wr.Intn(len(namePool))]
					nw := renamePool[wr.Intn(len(renamePool))]
					err = g.Rename(dirID, old, nw, caller)
					if !knownCodes[Code(err)] {
						noteUnexpected(err)
					}
					if err == nil {
						atomic.AddInt64(&report.RenameOK, 1)
						model.rename(dirID, old, nw)
					}
					atomic.AddInt64(&report.TotalCalls, 1)
				case kind < 90: // mode/owner rotation
					if wr.Intn(2) == 0 {
						mode := modePool[wr.Intn(len(modePool))]
						if wr.Intn(10) == 0 {
							mode = 0o10000 // invalid boundary
						}
						err = g.SetMode(inID, mode)
					} else {
						err = g.SetOwner(inID, []uint32{1000, 2000, 3000, 4000, 7777}[wr.Intn(5)])
					}
					if err != nil && !errors.Is(err, impl.ErrInvalidRequest) && !errors.Is(err, impl.ErrInodeNotFound) {
						noteUnexpected(err)
					}
					atomic.AddInt64(&report.AdminCalls, 1)
					atomic.AddInt64(&report.TotalCalls, 1)
				default: // reads
					switch wr.Intn(3) {
					case 0:
						_, err = g.Stat(inID)
					case 1:
						_, err = g.Lookup(dirID, allNames[wr.Intn(len(allNames))])
					default:
						_ = g.Stats()
						_ = g.Meter()
					}
					if err != nil && !knownCodes[Code(err)] {
						noteUnexpected(err)
					}
					atomic.AddInt64(&report.TotalCalls, 1)
				}
				localLat = append(localLat, time.Since(start).Nanoseconds())
			}
			latMu.Lock()
			latencies = append(latencies, localLat...)
			latMu.Unlock()
		}(w)
	}
	wg.Wait()
	time.Sleep(150 * time.Millisecond)

	report.Unexpected = atomic.LoadInt64(&unexpected)
	report.UnexpectedSamples = samples
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	report.LatencyP50NS = percentile(latencies, 0.50)
	report.LatencyP95NS = percentile(latencies, 0.95)
	report.LatencyP99NS = percentile(latencies, 0.99)
	report.GoroutinesAfter = countGoroutines()
	meter := g.Meter()
	report.StaleFences = meter.StaleFences

	// The shadow model is updated after each gate call returns, so its update
	// order is not linearized with the gate's locked commit order. Cross-worker
	// rename/remove interleavings can replay the same mutations in a different
	// order and make the post-hoc model diverge from a correct gate; it remains
	// as informational evidence but never decides the verdict.
	modelOK, modelDetail := reconcile(g, model, dirIDs, inodeIDs, allNames)
	report.ReconcileOK = modelOK
	report.ReconcileDetail = modelDetail
	modelTotal := 0
	for _, names := range model.snapshot() {
		modelTotal += len(names)
	}
	if stats := g.Stats(); stats.Entries != modelTotal && report.ReconcileDetail == "" {
		report.ReconcileDetail = fmt.Sprintf("shadow model total=%d vs stats.Entries=%d (non-linearized model, informational)", modelTotal, stats.Entries)
	}

	// Authoritative face-two verdict: the gate's own locked invariant audit,
	// plus an independent scan through the exported Lookup/Stat/Stats API.
	if err := g.CheckInvariants(); err != nil {
		report.InvariantOK = false
		report.InvariantDetail = err.Error()
	} else {
		report.InvariantOK = true
	}
	extOK, extDetail := externalConsistencyCheck(g, dirIDs, inodeIDs, allNames)
	report.ExternalOK = extOK
	report.ExternalDetail = extDetail

	report.Pass = report.Unexpected == 0 && report.InvariantOK && report.ExternalOK && report.StaleFences == 0
	return report
}

// externalConsistencyCheck audits a quiescent gate through the exported API
// only. It scans the whole known name universe in every workload directory,
// rebuilds the entry->inode graph, and verifies the per-inode link-count
// relation together with the Stats gauges.
func externalConsistencyCheck(g *impl.ProtectedHardlinkGate, dirIDs map[string]impl.DirID, inodeIDs map[string]impl.InodeID, nameUniverse []string) (bool, string) {
	refs := map[impl.InodeID]int{}
	scannedEntries := 0
	for dirName, dirID := range dirIDs {
		for _, name := range nameUniverse {
			entry, err := g.Lookup(dirID, name)
			if err == nil {
				scannedEntries++
				refs[entry.ID]++
				continue
			}
			if !errors.Is(err, impl.ErrEntryNotFound) {
				return false, fmt.Sprintf("dir %s(%d) name %q lookup unexpected error: %s", dirName, dirID, name, Code(err))
			}
		}
	}
	for inName, inodeID := range inodeIDs {
		st, err := g.Stat(inodeID)
		if err != nil {
			return false, fmt.Sprintf("stat inode %s(%d): %s", inName, inodeID, Code(err))
		}
		wantLinks := 1 + refs[inodeID]
		if st.Links != wantLinks {
			return false, fmt.Sprintf("inode %s(%d) Links=%d want %d (scanned refs=%d)",
				inName, inodeID, st.Links, wantLinks, refs[inodeID])
		}
	}
	stats := g.Stats()
	if stats.Entries != scannedEntries {
		return false, fmt.Sprintf("stats.Entries=%d but exported-API scan found %d universe entries", stats.Entries, scannedEntries)
	}
	if stats.Inodes != len(inodeIDs) || stats.Directories != len(dirIDs) {
		return false, fmt.Sprintf("stats registry gauges inodes=%d dirs=%d want %d/%d",
			stats.Inodes, stats.Directories, len(inodeIDs), len(dirIDs))
	}
	return true, ""
}

func countGoroutines() int {
	return runtimeNumGoroutine()
}

// reconcile compares the gate's observable state against the harness model
// using only the exported API. Returns a human-readable mismatch reason.
func reconcile(g *impl.ProtectedHardlinkGate, model *entryModel, dirIDs map[string]impl.DirID, inodeIDs map[string]impl.InodeID, namePool []string) (bool, string) {
	want := model.snapshot()
	// Verify every modelled entry is visible with the right inode.
	for dirID, names := range want {
		for name, inodeID := range names {
			entry, err := g.Lookup(dirID, name)
			if err != nil {
				return false, fmt.Sprintf("modelled entry d=%d name=%q inode=%d lookup err=%s", dirID, name, inodeID, Code(err))
			}
			if entry.ID != inodeID {
				return false, fmt.Sprintf("modelled entry d=%d name=%q inode=%d but gate points to %d", dirID, name, inodeID, entry.ID)
			}
		}
	}
	// Verify no extra entries exist across the known name universe.
	for dirName, dirID := range dirIDs {
		for _, name := range namePool {
			entry, err := g.Lookup(dirID, name)
			if err == nil {
				modelledID, modelled := want[dirID][name]
				if !modelled || modelledID != entry.ID {
					return false, fmt.Sprintf("unexpected/changed entry dir=%s(%d) name=%q gateInode=%d model=%d modelled=%v", dirName, dirID, name, entry.ID, modelledID, modelled)
				}
			} else if !errors.Is(err, impl.ErrEntryNotFound) && !errors.Is(err, impl.ErrDirNotFound) {
				return false, fmt.Sprintf("unexpected lookup error dir=%d name=%q: %s", dirID, name, Code(err))
			}
		}
	}
	// Verify per-inode link counts: 1 baseline + current referencing entries.
	refs := map[impl.InodeID]int{}
	for _, names := range want {
		for _, inodeID := range names {
			refs[inodeID]++
		}
	}
	for inName, inodeID := range inodeIDs {
		st, err := g.Stat(inodeID)
		if err != nil {
			return false, fmt.Sprintf("stat inode %s(%d): %s", inName, inodeID, Code(err))
		}
		if st.Links != 1+refs[inodeID] {
			return false, fmt.Sprintf("inode %s(%d) Links=%d want %d (refs=%d)", inName, inodeID, st.Links, 1+refs[inodeID], refs[inodeID])
		}
	}
	return true, ""
}

// RunRaceScenarios runs deterministic single-winner / ceiling races.
func RunRaceScenarios() []Check {
	var checks []Check

	// Same name concurrent link: exactly one winner.
	{
		g := impl.NewProtectedHardlinkGate(impl.LinkConfig{MaxLinksPerFile: 10000, MaxEntriesPerDir: 10000})
		dir, _ := g.CreateDirectory("d", 1000, 0o777, false, "fs-a")
		inode, _ := g.CreateInode("f", 1000, 0o644, "fs-a")
		const n = 64
		var wg sync.WaitGroup
		var winners, losers int64
		var unexpected int64
		start := make(chan struct{})
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				err := g.Link(dir, inode, "same", cred(1000))
				switch {
				case err == nil:
					atomic.AddInt64(&winners, 1)
				case errors.Is(err, impl.ErrNameExists):
					atomic.AddInt64(&losers, 1)
				default:
					atomic.AddInt64(&unexpected, 1)
				}
			}()
		}
		close(start)
		wg.Wait()
		entry, err := g.Lookup(dir, "same")
		st, _ := g.Stat(inode)
		checks = append(checks, check("race-same-name-winner", "同名并发链接恰好一个成功",
			winners == 1 && losers == n-1 && unexpected == 0 && err == nil && entry.Links == 2 && st.Links == 2,
			"winners=%d losers=%d unexpected=%d", winners, losers, unexpected))
	}

	// Link limit race: exact ceiling under concurrent distinct names.
	{
		const maxLinks = 5
		g := impl.NewProtectedHardlinkGate(impl.LinkConfig{MaxLinksPerFile: maxLinks, MaxEntriesPerDir: 10000})
		dir, _ := g.CreateDirectory("d", 1000, 0o777, false, "fs-a")
		inode, _ := g.CreateInode("f", 1000, 0o644, "fs-a")
		const n = 128
		var wg sync.WaitGroup
		var ok, limited, unexpected int64
		start := make(chan struct{})
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				err := g.Link(dir, inode, fmt.Sprintf("n%d", i), cred(1000))
				switch {
				case err == nil:
					atomic.AddInt64(&ok, 1)
				case errors.Is(err, impl.ErrLinkLimit):
					atomic.AddInt64(&limited, 1)
				default:
					atomic.AddInt64(&unexpected, 1)
				}
			}(i)
		}
		close(start)
		wg.Wait()
		st, _ := g.Stat(inode)
		existing := 0
		for i := 0; i < n; i++ {
			if _, err := g.Lookup(dir, fmt.Sprintf("n%d", i)); err == nil {
				existing++
			}
		}
		wantOK := int64(maxLinks - 1) // baseline link counts as one
		checks = append(checks, check("race-link-limit", "并发冲 MaxLinksPerFile 精确停在阈值",
			ok == wantOK && limited == n-wantOK && unexpected == 0 && st.Links == maxLinks && existing == int(wantOK),
			"ok=%d want=%d limited=%d links=%d entries=%d", ok, wantOK, limited, st.Links, existing))
	}

	// Directory budget race.
	{
		const maxEntries = 3
		g := impl.NewProtectedHardlinkGate(impl.LinkConfig{MaxLinksPerFile: 10000, MaxEntriesPerDir: maxEntries})
		dir, _ := g.CreateDirectory("d", 1000, 0o777, false, "fs-a")
		const n = 128
		var wg sync.WaitGroup
		var ok, budget, unexpected int64
		start := make(chan struct{})
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				inode, err := g.CreateInode(fmt.Sprintf("f%d", i), 1000, 0o644, "fs-a")
				if err != nil {
					atomic.AddInt64(&unexpected, 1)
					return
				}
				<-start
				err = g.Link(dir, inode, fmt.Sprintf("e%d", i), cred(1000))
				switch {
				case err == nil:
					atomic.AddInt64(&ok, 1)
				case errors.Is(err, impl.ErrDirBudget):
					atomic.AddInt64(&budget, 1)
				default:
					atomic.AddInt64(&unexpected, 1)
				}
			}(i)
		}
		close(start)
		wg.Wait()
		stats := g.Stats()
		checks = append(checks, check("race-dir-budget", "并发冲目录预算精确停在阈值",
			ok == maxEntries && budget == n-maxEntries && unexpected == 0 && stats.Entries == maxEntries,
			"ok=%d budget=%d entries=%d", ok, budget, stats.Entries))
	}

	// Generation rotation vs Link storm: no drift and no stale fence under
	// the single-lock discipline.
	{
		g := impl.NewProtectedHardlinkGate(impl.LinkConfig{MaxLinksPerFile: 100000, MaxEntriesPerDir: 100000})
		dir, _ := g.CreateDirectory("d", 1000, 0o777, false, "fs-a")
		inodes := make([]impl.InodeID, 4)
		for i := range inodes {
			inodes[i], _ = g.CreateInode(fmt.Sprintf("g%d", i), 1000, 0o644, "fs-a")
		}
		const workers = 32
		const ops = 4000
		var wg sync.WaitGroup
		var linkOK, linkBad int64
		start := make(chan struct{})
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func(w int) {
				defer wg.Done()
				wr := rand.New(rand.NewSource(int64(w) + 99))
				<-start
				for op := 0; op < ops/workers; op++ {
					if wr.Intn(2) == 0 {
						in := inodes[wr.Intn(len(inodes))]
						if wr.Intn(2) == 0 {
							_ = g.SetMode(in, []uint32{0o600, 0o640, 0o666, 0o444}[wr.Intn(4)])
						} else {
							_ = g.SetOwner(in, []uint32{1000, 2000, 3000}[wr.Intn(3)])
						}
					} else {
						in := inodes[wr.Intn(len(inodes))]
						name := fmt.Sprintf("w%d-o%d", w, op)
						caller := cred([]uint32{1000, 2000, 0}[wr.Intn(3)])
						err := g.Link(dir, in, name, caller)
						if err == nil {
							atomic.AddInt64(&linkOK, 1)
						} else if !knownCodes[Code(err)] {
							atomic.AddInt64(&linkBad, 1)
						}
					}
				}
			}(w)
		}
		close(start)
		wg.Wait()
		meter := g.Meter()
		checks = append(checks, check("race-generation-rotation", "代际轮转与链接风暴下无异常/无陈旧判定",
			linkBad == 0 && meter.StaleFences == 0,
			"linkOK=%d unexpected=%d staleFences=%d", linkOK, linkBad, meter.StaleFences))
	}

	return checks
}
