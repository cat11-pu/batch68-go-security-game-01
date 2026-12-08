package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch68-go-safety-vuln-06"
)

func patchConfig() impl.PatchConfig {
	return impl.PatchConfig{MinSimilarity: 60, MaxPairCandidates: 16, MaxBlocks: 64, MaxPatternLen: 32}
}

func newDiff(t *testing.T) *impl.BinaryPatchDiff {
	t.Helper()
	d, err := impl.NewBinaryPatchDiff(patchConfig())
	if err != nil {
		t.Fatalf("NewBinaryPatchDiff: %v", err)
	}
	return d
}

func singleFunc(name string, addr uint64, insns ...string) impl.Program {
	return impl.Program{Funcs: []impl.FuncRec{{
		Name:    name,
		Address: addr,
		Blocks:  []impl.BlockRec{{ID: 1, Address: addr, Insns: insns}},
	}}}
}

func TestConfigRejectsInvalidLimits(t *testing.T) {
	cfg := patchConfig()
	cfg.MinSimilarity = 0
	if _, err := impl.NewBinaryPatchDiff(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("NewBinaryPatchDiff with zero similarity = %v, want ErrInvalidConfig", err)
	}
	cfg = patchConfig()
	cfg.MaxPatternLen = -2
	if _, err := impl.NewBinaryPatchDiff(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("NewBinaryPatchDiff with negative pattern limit = %v, want ErrInvalidConfig", err)
	}
}

func TestLoadRejectsDuplicateNames(t *testing.T) {
	d := newDiff(t)
	program := impl.Program{Funcs: []impl.FuncRec{
		{Name: "check", Address: 0x1000, Blocks: []impl.BlockRec{{ID: 1, Address: 0x1000, Insns: []string{"mov"}}}},
		{Name: "check", Address: 0x2000, Blocks: []impl.BlockRec{{ID: 1, Address: 0x2000, Insns: []string{"mov"}}}},
	}}
	if err := d.LoadVulnerable(program); !errors.Is(err, impl.ErrBadProgram) {
		t.Fatalf("LoadVulnerable with a duplicate name = %v, want ErrBadProgram", err)
	}
}

func TestLoadRejectsEmptyProgram(t *testing.T) {
	d := newDiff(t)
	if err := d.LoadFixed(impl.Program{}); !errors.Is(err, impl.ErrEmptyProgram) {
		t.Fatalf("LoadFixed of an empty program = %v, want ErrEmptyProgram", err)
	}
}

func TestAddVulnMarkRejectsDuplicate(t *testing.T) {
	d := newDiff(t)
	if err := d.LoadVulnerable(singleFunc("check", 0x1000, "mov", "ret")); err != nil {
		t.Fatalf("LoadVulnerable: %v", err)
	}
	if err := d.LoadFixed(singleFunc("check", 0x1000, "mov", "ret")); err != nil {
		t.Fatalf("LoadFixed: %v", err)
	}
	mark := impl.VulnMark{Func: "check", Address: 0x1000, Pattern: "call gets"}
	if err := d.AddVulnMark(mark); err != nil {
		t.Fatalf("AddVulnMark: %v", err)
	}
	if err := d.AddVulnMark(mark); !errors.Is(err, impl.ErrDuplicateMark) {
		t.Fatalf("duplicate AddVulnMark = %v, want ErrDuplicateMark", err)
	}
}

func TestExactPairingByName(t *testing.T) {
	d := newDiff(t)
	if err := d.LoadVulnerable(singleFunc("check", 0x1000, "mov", "ret")); err != nil {
		t.Fatalf("LoadVulnerable: %v", err)
	}
	if err := d.LoadFixed(singleFunc("check", 0x1010, "mov", "ret")); err != nil {
		t.Fatalf("LoadFixed: %v", err)
	}
	pairs, err := d.Pair()
	if err != nil {
		t.Fatalf("Pair: %v", err)
	}
	if len(pairs) != 1 {
		t.Fatalf("pairs = %+v, want one row", pairs)
	}
	row := pairs[0]
	if row.Status != impl.PairedExact || row.Confidence != 100 {
		t.Fatalf("pair = %+v, want an exact pairing with full confidence", row)
	}
	if row.VulnAddr != 0x1000 || row.FixedAddr != 0x1010 {
		t.Fatalf("pair addresses = %+v, want the two loaded addresses", row)
	}
}

func TestLowSimilarityGoesUnknown(t *testing.T) {
	d := newDiff(t)
	vuln := impl.Program{Funcs: []impl.FuncRec{{
		Name: "check", Address: 0x1000, Calls: []string{"helper"}, Consts: []string{"A"},
		Blocks: []impl.BlockRec{{ID: 1, Address: 0x1000, Insns: []string{"mov", "ret"}}},
	}}}
	fixed := impl.Program{Funcs: []impl.FuncRec{{
		Name: "verify", Address: 0x1010, Calls: []string{"other"}, Consts: []string{"B"},
		Blocks: []impl.BlockRec{{ID: 1, Address: 0x1010, Insns: []string{"xor", "jmp"}}},
	}}}
	if err := d.LoadVulnerable(vuln); err != nil {
		t.Fatalf("LoadVulnerable: %v", err)
	}
	if err := d.LoadFixed(fixed); err != nil {
		t.Fatalf("LoadFixed: %v", err)
	}
	pairs, err := d.Pair()
	if err != nil {
		t.Fatalf("Pair: %v", err)
	}
	if len(pairs) != 1 || pairs[0].Status != impl.UnpairedLowSimilarity {
		t.Fatalf("pairs = %+v, want one low similarity row", pairs)
	}
	if pairs[0].Confidence >= 60 {
		t.Fatalf("confidence = %d, want a value below the threshold", pairs[0].Confidence)
	}
	if unknown := d.Unknown(); len(unknown) == 0 {
		t.Fatalf("Unknown() is empty, want the low similarity function recorded")
	}
}

func TestPairOrderFollowsVulnerableAddress(t *testing.T) {
	d := newDiff(t)
	vuln := impl.Program{Funcs: []impl.FuncRec{
		{Name: "beta", Address: 0x2000, Blocks: []impl.BlockRec{{ID: 1, Address: 0x2000, Insns: []string{"mov"}}}},
		{Name: "alpha", Address: 0x1000, Blocks: []impl.BlockRec{{ID: 1, Address: 0x1000, Insns: []string{"mov"}}}},
	}}
	fixed := impl.Program{Funcs: []impl.FuncRec{
		{Name: "beta", Address: 0x2000, Blocks: []impl.BlockRec{{ID: 1, Address: 0x2000, Insns: []string{"mov"}}}},
		{Name: "alpha", Address: 0x1000, Blocks: []impl.BlockRec{{ID: 1, Address: 0x1000, Insns: []string{"mov"}}}},
	}}
	if err := d.LoadVulnerable(vuln); err != nil {
		t.Fatalf("LoadVulnerable: %v", err)
	}
	if err := d.LoadFixed(fixed); err != nil {
		t.Fatalf("LoadFixed: %v", err)
	}
	pairs, err := d.Pair()
	if err != nil {
		t.Fatalf("Pair: %v", err)
	}
	if len(pairs) != 2 {
		t.Fatalf("pairs = %+v, want two rows", pairs)
	}
	if pairs[0].VulnFunc != "alpha" || pairs[0].VulnAddr != 0x1000 {
		t.Fatalf("first pair = %+v, want alpha at the lower address", pairs[0])
	}
	if pairs[1].VulnFunc != "beta" {
		t.Fatalf("second pair = %+v, want beta second", pairs[1])
	}
}

func TestDiffDetectsChangedBlock(t *testing.T) {
	d := newDiff(t)
	if err := d.LoadVulnerable(singleFunc("check", 0x1000, "mov", "add")); err != nil {
		t.Fatalf("LoadVulnerable: %v", err)
	}
	if err := d.LoadFixed(singleFunc("check", 0x1000, "mov", "sub")); err != nil {
		t.Fatalf("LoadFixed: %v", err)
	}
	changes, err := d.Diff()
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if len(changes) != 1 {
		t.Fatalf("changes = %+v, want one changed block", changes)
	}
	if changes[0].Func != "check" || changes[0].BlockID != 1 || changes[0].Address != 0x1000 {
		t.Fatalf("change = %+v, want the check block at 0x1000", changes[0])
	}
	if changes[0].Before == changes[0].After {
		t.Fatalf("change = %+v, want two different block signatures", changes[0])
	}
}

func TestDiffOfIdenticalProgramsIsEmpty(t *testing.T) {
	d := newDiff(t)
	program := singleFunc("check", 0x1000, "mov", "add", "ret")
	if err := d.LoadVulnerable(program); err != nil {
		t.Fatalf("LoadVulnerable: %v", err)
	}
	if err := d.LoadFixed(program); err != nil {
		t.Fatalf("LoadFixed: %v", err)
	}
	changes, err := d.Diff()
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if len(changes) != 0 {
		t.Fatalf("changes = %+v, want no change for identical programs", changes)
	}
}

func TestJudgeReportsFixedWhenPatternRemoved(t *testing.T) {
	d := newDiff(t)
	vuln := impl.Program{Funcs: []impl.FuncRec{{
		Name: "check", Address: 0x1000,
		Blocks: []impl.BlockRec{{ID: 1, Address: 0x1000, Insns: []string{"cmp", "jle", "call gets"}}},
	}}}
	fixed := impl.Program{Funcs: []impl.FuncRec{{
		Name: "check", Address: 0x1000,
		Blocks: []impl.BlockRec{{ID: 1, Address: 0x1000, Insns: []string{"cmp", "jle", "call fgets"}}},
	}}}
	if err := d.LoadVulnerable(vuln); err != nil {
		t.Fatalf("LoadVulnerable: %v", err)
	}
	if err := d.LoadFixed(fixed); err != nil {
		t.Fatalf("LoadFixed: %v", err)
	}
	if err := d.AddVulnMark(impl.VulnMark{Func: "check", Address: 0x1000, Pattern: "call gets"}); err != nil {
		t.Fatalf("AddVulnMark: %v", err)
	}
	report, err := d.Judge()
	if err != nil {
		t.Fatalf("Judge: %v", err)
	}
	if len(report.Verdicts) != 1 || report.Verdicts[0].Result != impl.Fixed {
		t.Fatalf("verdicts = %+v, want one fixed verdict", report.Verdicts)
	}
	if report.Summary.Complete != true || report.Summary.Fixed != 1 {
		t.Fatalf("summary = %+v, want a complete summary with one fixed mark", report.Summary)
	}
}

func TestJudgeNotFixedWhenPatternRemains(t *testing.T) {
	d := newDiff(t)
	vuln := impl.Program{Funcs: []impl.FuncRec{{
		Name: "check", Address: 0x1000,
		Blocks: []impl.BlockRec{{ID: 1, Address: 0x1000, Insns: []string{"cmp", "jle", "call gets"}}},
	}}}
	fixed := impl.Program{Funcs: []impl.FuncRec{{
		Name: "check", Address: 0x1000,
		Blocks: []impl.BlockRec{{ID: 1, Address: 0x1000, Insns: []string{"cmp", "jle", "call gets", "nop"}}},
	}}}
	if err := d.LoadVulnerable(vuln); err != nil {
		t.Fatalf("LoadVulnerable: %v", err)
	}
	if err := d.LoadFixed(fixed); err != nil {
		t.Fatalf("LoadFixed: %v", err)
	}
	if err := d.AddVulnMark(impl.VulnMark{Func: "check", Address: 0x1000, Pattern: "call gets"}); err != nil {
		t.Fatalf("AddVulnMark: %v", err)
	}
	report, err := d.Judge()
	if err != nil {
		t.Fatalf("Judge: %v", err)
	}
	if len(report.Verdicts) != 1 || report.Verdicts[0].Result != impl.NotFixed {
		t.Fatalf("verdicts = %+v, want one not-fixed verdict", report.Verdicts)
	}
	if report.Summary.NotFixed != 1 {
		t.Fatalf("summary = %+v, want one not-fixed mark", report.Summary)
	}
}

func TestJudgeUnknownForMissingFunction(t *testing.T) {
	d := newDiff(t)
	if err := d.LoadVulnerable(singleFunc("check", 0x1000, "mov", "ret")); err != nil {
		t.Fatalf("LoadVulnerable: %v", err)
	}
	if err := d.LoadFixed(singleFunc("check", 0x1000, "mov", "ret")); err != nil {
		t.Fatalf("LoadFixed: %v", err)
	}
	if err := d.AddVulnMark(impl.VulnMark{Func: "ghost", Address: 0x2000, Pattern: "call gets"}); err != nil {
		t.Fatalf("AddVulnMark: %v", err)
	}
	report, err := d.Judge()
	if err != nil {
		t.Fatalf("Judge: %v", err)
	}
	if len(report.Verdicts) != 1 || report.Verdicts[0].Result != impl.Unknown {
		t.Fatalf("verdicts = %+v, want an unknown verdict", report.Verdicts)
	}
	if report.Summary.Complete {
		t.Fatalf("summary = %+v, want an incomplete result", report.Summary)
	}
}

func TestPairBudgetMarksRemainder(t *testing.T) {
	cfg := patchConfig()
	cfg.MinSimilarity = 50
	cfg.MaxPairCandidates = 1
	d, err := impl.NewBinaryPatchDiff(cfg)
	if err != nil {
		t.Fatalf("NewBinaryPatchDiff: %v", err)
	}
	vuln := impl.Program{Funcs: []impl.FuncRec{
		{Name: "f1", Address: 0x1000, Calls: []string{"a1"}, Blocks: []impl.BlockRec{{ID: 1, Address: 0x1000, Insns: []string{"mov", "ret"}}}},
		{Name: "f2", Address: 0x2000, Calls: []string{"a2"}, Blocks: []impl.BlockRec{{ID: 1, Address: 0x2000, Insns: []string{"mov", "ret"}}}},
	}}
	fixed := impl.Program{Funcs: []impl.FuncRec{
		{Name: "g1", Address: 0x1000, Calls: []string{"b1"}, Blocks: []impl.BlockRec{{ID: 1, Address: 0x1000, Insns: []string{"mov", "ret"}}}},
		{Name: "g2", Address: 0x2000, Calls: []string{"b2"}, Blocks: []impl.BlockRec{{ID: 1, Address: 0x2000, Insns: []string{"mov", "ret"}}}},
	}}
	if err := d.LoadVulnerable(vuln); err != nil {
		t.Fatalf("LoadVulnerable: %v", err)
	}
	if err := d.LoadFixed(fixed); err != nil {
		t.Fatalf("LoadFixed: %v", err)
	}
	pairs, err := d.Pair()
	if err != nil {
		t.Fatalf("Pair: %v", err)
	}
	if len(pairs) != 2 {
		t.Fatalf("pairs = %+v, want two rows", pairs)
	}
	if pairs[0].Status != impl.PairedSimilarity {
		t.Fatalf("first pair = %+v, want a similarity pairing", pairs[0])
	}
	if pairs[1].Status != impl.UnpairedBudget {
		t.Fatalf("second pair = %+v, want the budget status", pairs[1])
	}
	if len(d.Unknown()) == 0 {
		t.Fatalf("Unknown() is empty, want the budget remainder recorded")
	}
}

func TestSnapshotRestoreKeepsConclusions(t *testing.T) {
	d := newDiff(t)
	if err := d.LoadVulnerable(singleFunc("check", 0x1000, "cmp", "call gets")); err != nil {
		t.Fatalf("LoadVulnerable: %v", err)
	}
	if err := d.LoadFixed(singleFunc("check", 0x1000, "cmp", "call fgets")); err != nil {
		t.Fatalf("LoadFixed: %v", err)
	}
	if err := d.AddVulnMark(impl.VulnMark{Func: "check", Address: 0x1000, Pattern: "call gets"}); err != nil {
		t.Fatalf("AddVulnMark: %v", err)
	}
	report, err := d.Judge()
	if err != nil {
		t.Fatalf("Judge: %v", err)
	}
	data, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	other := newDiff(t)
	if err := other.LoadVulnerable(singleFunc("check", 0x1000, "cmp", "call gets")); err != nil {
		t.Fatalf("LoadVulnerable: %v", err)
	}
	if err := other.LoadFixed(singleFunc("check", 0x1000, "cmp", "call fgets")); err != nil {
		t.Fatalf("LoadFixed: %v", err)
	}
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if !reflect.DeepEqual(other.Summary(), report.Summary) {
		t.Fatalf("summary after restore = %+v, want %+v", other.Summary(), report.Summary)
	}
	if !reflect.DeepEqual(other.Pairs(), report.Pairs) {
		t.Fatalf("pairs after restore = %+v, want %+v", other.Pairs(), report.Pairs)
	}
}

func TestRestoreRejectsStaleSnapshot(t *testing.T) {
	d := newDiff(t)
	if err := d.LoadVulnerable(singleFunc("check", 0x1000, "mov", "ret")); err != nil {
		t.Fatalf("LoadVulnerable: %v", err)
	}
	if err := d.LoadFixed(singleFunc("check", 0x1000, "mov", "ret")); err != nil {
		t.Fatalf("LoadFixed: %v", err)
	}
	data, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if err := d.LoadFixed(singleFunc("check", 0x1000, "mov", "sub")); err != nil {
		t.Fatalf("reload LoadFixed: %v", err)
	}
	if err := d.Restore(data); !errors.Is(err, impl.ErrStaleSnapshot) {
		t.Fatalf("Restore after a reload = %v, want ErrStaleSnapshot", err)
	}
}
