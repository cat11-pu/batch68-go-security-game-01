package task

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
	"time"

	impl "gsb/batch68-go-safety-sys-04"
)

func TestSnapshotRestoreRejectsTamperedCacheAndTree(t *testing.T) {
	machine := newSealMachine()
	want := []byte("snapshot-cache-verified-page")
	descriptor := sealFile(t, machine, "snapshot-tamper", want)

	raw, err := machine.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	var document map[string]any
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	file := document["files"].([]any)[0].(map[string]any)
	cache := file["cache"].(map[string]any)
	cache["0"] = base64.StdEncoding.EncodeToString([]byte("polluted-cache-page"))
	tamperedCache, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("marshal cache-tampered snapshot: %v", err)
	}

	restored := newSealMachine()
	if err := restored.Restore(tamperedCache); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore with polluted cache error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Descriptor("snapshot-tamper"); ok {
		t.Fatal("rejected snapshot replaced live state and published a descriptor")
	}
	if _, err := restored.ReadPage("snapshot-tamper", 0); !errors.Is(err, impl.ErrFileNotFound) {
		t.Fatalf("read from rejected restore = %v, want ErrFileNotFound", err)
	}

	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("re-unmarshal snapshot: %v", err)
	}
	file = document["files"].([]any)[0].(map[string]any)
	tree := file["tree"].(map[string]any)
	blocks := tree["blocks"].([]any)
	firstBlock := blocks[0].(map[string]any)
	hashes := firstBlock["hashes"].([]any)
	hashes[0] = "0000000000000000000000000000000000000000000000000000000000000000"
	tamperedTree, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("marshal tree-tampered snapshot: %v", err)
	}
	if err := restored.Restore(tamperedTree); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore with tampered tree block error = %v, want ErrBadSnapshot", err)
	}

	if err := restored.Restore(raw); err != nil {
		t.Fatalf("valid snapshot Restore failed: %v", err)
	}
	got, err := restored.ReadPage("snapshot-tamper", 0)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("restored page = %q/%v, want %q", got, err, want)
	}
	gotDescriptor, ok := restored.Descriptor("snapshot-tamper")
	if !ok || gotDescriptor.Root != descriptor.Root {
		t.Fatalf("restored descriptor = %+v/%v, want root %q", gotDescriptor, ok, descriptor.Root)
	}
}

func TestTinyBlockSizeBuildTerminates(t *testing.T) {
	machine := impl.NewFsverityPageSeal(impl.SealConfig{
		MaxFileBytes:    1 << 20,
		MaxTreeBlocks:   4096,
		MaxBlockSize:    4096,
		MaxWritableMaps: 4,
	})
	if _, err := machine.CreateFile("tiny-block", 4096, 1); err != nil {
		t.Fatalf("CreateFile with block size 1 failed: %v", err)
	}

	type buildResult struct {
		record impl.FileRecord
		err    error
	}
	done := make(chan buildResult, 1)
	go func() {
		record, err := machine.BeginBuild("tiny-block", "sha256")
		done <- buildResult{record: record, err: err}
	}()

	select {
	case result := <-done:
		if result.err != nil {
			t.Fatalf("BeginBuild with block size 1 failed: %v", result.err)
		}
		if result.record.State != impl.StateBuilding || result.record.TreeBlocks != 4096 {
			t.Fatalf("build record = %+v, want building with 4096 tree blocks", result.record)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("BeginBuild with block size 1 did not terminate")
	}
}

func TestAbortPersistedBuildReturnsToUnsealed(t *testing.T) {
	machine := newSealMachine()
	const inode = "abort-persisted"
	if _, err := machine.CreateFile(inode, 4096, 4096); err != nil {
		t.Fatalf("CreateFile failed: %v", err)
	}
	if _, err := machine.WritePage(inode, 0, []byte("before-abort")); err != nil {
		t.Fatalf("WritePage before build failed: %v", err)
	}
	if _, err := machine.BeginBuild(inode, "sha256"); err != nil {
		t.Fatalf("BeginBuild failed: %v", err)
	}
	if _, err := machine.PersistTree(inode); err != nil {
		t.Fatalf("PersistTree failed: %v", err)
	}

	record, err := machine.AbortBuild(inode)
	if err != nil {
		t.Fatalf("AbortBuild after persist failed: %v", err)
	}
	if record.State != impl.StateUnsealed || record.Sealed || record.Root != "" || record.TreeBlocks != 0 {
		t.Fatalf("record after abort = %+v, want a clean unsealed file", record)
	}
	got, err := machine.ReadPage(inode, 0)
	if err != nil || string(got) != "before-abort" {
		t.Fatalf("read after abort = %q/%v, want before-abort", got, err)
	}
	if _, err := machine.WritePage(inode, 0, []byte("after-abort")); err != nil {
		t.Fatalf("WritePage after abort failed: %v", err)
	}
	if _, err := machine.BeginBuild(inode, "sha256"); err != nil {
		t.Fatalf("rebuild after abort failed: %v", err)
	}
	if _, err := machine.PersistTree(inode); err != nil {
		t.Fatalf("re-persist after abort failed: %v", err)
	}
	descriptor, err := machine.CommitSeal(inode)
	if err != nil {
		t.Fatalf("CommitSeal after abort failed: %v", err)
	}
	got, err = machine.ReadPage(inode, 0)
	if err != nil || string(got) != "after-abort" {
		t.Fatalf("read after reseal = %q/%v, want after-abort", got, err)
	}
	if descriptor.Root == "" || descriptor.TreeBlocks <= 0 {
		t.Fatalf("descriptor after reseal = %+v", descriptor)
	}
}

func TestBlockSize32TreeHierarchyCollapses(t *testing.T) {
	machine := impl.NewFsverityPageSeal(impl.SealConfig{
		MaxFileBytes:    1 << 20,
		MaxTreeBlocks:   4096,
		MaxBlockSize:    4096,
		MaxWritableMaps: 4,
	})
	if _, err := machine.CreateFile("block-32", 4096, 32); err != nil {
		t.Fatalf("CreateFile with block size 32 failed: %v", err)
	}

	type buildResult struct {
		record impl.FileRecord
		err    error
	}
	done := make(chan buildResult, 1)
	go func() {
		record, err := machine.BeginBuild("block-32", "sha256")
		done <- buildResult{record: record, err: err}
	}()

	select {
	case result := <-done:
		if result.err != nil {
			t.Fatalf("BeginBuild with block size 32 failed: %v", result.err)
		}
		if result.record.State != impl.StateBuilding || result.record.TreeBlocks != 128 {
			t.Fatalf("build record = %+v, want building with 128 tree blocks", result.record)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("BeginBuild with block size 32 did not terminate")
	}
}
