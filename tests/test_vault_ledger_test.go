package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-password-vault-sync"
)

func testVaultConfig() impl.Config {
	return impl.Config{
		MaxEntries:    6,
		MaxDevices:    4,
		MaxKeyHistory: 4,
		MaxStaged:     4,
		MaxScan:       32,
	}
}

func newVault(t *testing.T) *impl.VaultLedger {
	t.Helper()
	return impl.NewVaultLedger(testVaultConfig())
}

func mustPutEntry(t *testing.T, vault *impl.VaultLedger, entry string, version uint64, cipher string) impl.PutReceipt {
	t.Helper()
	receipt, err := vault.PutEntry(entry, version, vault.CurrentKeyEpoch(), []byte(cipher))
	if err != nil {
		t.Fatalf("PutEntry(%s, %d): %v", entry, version, err)
	}
	checkVaultScan(t, receipt.Scanned, vault.Config().MaxScan)
	return receipt
}

func mustRegisterDevice(t *testing.T, vault *impl.VaultLedger, device string) impl.DeviceView {
	t.Helper()
	view, err := vault.RegisterDevice(device)
	if err != nil {
		t.Fatalf("RegisterDevice(%s): %v", device, err)
	}
	return view
}

func mustBeginSync(t *testing.T, vault *impl.VaultLedger, device string, expected uint64) impl.SyncTicket {
	t.Helper()
	ticket, err := vault.BeginSync(device, expected)
	if err != nil {
		t.Fatalf("BeginSync(%s, %d): %v", device, expected, err)
	}
	return ticket
}

func mustStageEntry(t *testing.T, vault *impl.VaultLedger, ticket, entry string, version uint64, cipher string) impl.StageView {
	t.Helper()
	view, err := vault.StageEntry(ticket, entry, version, []byte(cipher))
	if err != nil {
		t.Fatalf("StageEntry(%s, %s, %d): %v", ticket, entry, version, err)
	}
	return view
}

func mustCommitSync(t *testing.T, vault *impl.VaultLedger, ticket string) impl.SyncReceipt {
	t.Helper()
	receipt, err := vault.CommitSync(ticket)
	if err != nil {
		t.Fatalf("CommitSync(%s): %v", ticket, err)
	}
	checkVaultScan(t, receipt.Scanned, vault.Config().MaxScan)
	return receipt
}

func checkVaultScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 0 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 0 and %d", scanned, max)
	}
}

func wantVaultStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewVaultReportsEmptyState(t *testing.T) {
	vault := impl.NewVaultLedger(testVaultConfig())
	if got := vault.Config(); got != testVaultConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testVaultConfig())
	}
	if got := vault.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := vault.CurrentKeyEpoch(); got != 1 {
		t.Fatalf("CurrentKeyEpoch() = %d, want 1", got)
	}
	if got := vault.KeyCount(); got != 1 {
		t.Fatalf("KeyCount() = %d, want 1", got)
	}
	if got := vault.Keys(); !slices.Equal(got, []impl.KeyView{{KeyEpoch: 1, Active: true}}) {
		t.Fatalf("Keys() = %+v, want the first epoch", got)
	}
	if view, ok := vault.KeyAt(1); !ok || !view.Active {
		t.Fatalf("KeyAt(1) = %+v/%v, want the active epoch", view, ok)
	}
	if view, ok := vault.KeyAt(2); ok || view.KeyEpoch != 0 {
		t.Fatalf("KeyAt(2) = %+v/%v, want none", view, ok)
	}
	if got := vault.EntryCount(); got != 0 {
		t.Fatalf("EntryCount() = %d, want 0", got)
	}
	if got := vault.Entries(); len(got) != 0 {
		t.Fatalf("Entries() = %v, want none", got)
	}
	if view, ok := vault.GetEntry("e1"); ok || view.Entry != "" {
		t.Fatalf("GetEntry(e1) = %+v/%v, want none", view, ok)
	}
	if got := vault.Conflicts(); len(got) != 0 {
		t.Fatalf("Conflicts() = %v, want none", got)
	}
	if got := vault.Devices(); len(got) != 0 {
		t.Fatalf("Devices() = %v, want none", got)
	}
	if view, ok := vault.Device("d1"); ok || view.Device != "" {
		t.Fatalf("Device(d1) = %+v/%v, want none", view, ok)
	}
	if got := vault.Summary(); got != (impl.Summary{Keys: 1}) {
		t.Fatalf("Summary() = %+v, want one key epoch", got)
	}
	if got := vault.Stats(); got != (impl.Stats{KeysHeld: 1}) {
		t.Fatalf("Stats() = %+v, want one held key epoch", got)
	}
	if got := vault.LastPut(); got != (impl.PutReceipt{}) {
		t.Fatalf("LastPut() = %+v, want zero", got)
	}
	if got := vault.LastSync(); got != (impl.SyncReceipt{}) {
		t.Fatalf("LastSync() = %+v, want zero", got)
	}
	if got := vault.LastRotate(); got != (impl.RotateReport{}) {
		t.Fatalf("LastRotate() = %+v, want zero", got)
	}
	if err := vault.Validate(); err != nil {
		t.Fatalf("Validate() on an empty vault: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	vault := newVault(t)
	mustRegisterDevice(t, vault, "d1")
	mustRegisterDevice(t, vault, "d2")
	tight := testVaultConfig()
	tight.MaxDevices = 1
	if err := vault.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the device count = %v, want ErrConfig", err)
	}
	if got := vault.Config(); got != testVaultConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	if err := vault.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := testVaultConfig()
	negative.MaxStaged = -1
	if err := vault.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative stage bound = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxEntries:    8,
		MaxDevices:    8,
		MaxKeyHistory: 6,
		MaxStaged:     6,
		MaxScan:       40,
	}
	if err := vault.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := vault.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := mustRegisterDevice(t, vault, "d3")
	if view != (impl.DeviceView{Device: "d3"}) {
		t.Fatalf("RegisterDevice(d3) = %+v, want a fresh device", view)
	}
	stats := vault.Stats()
	if stats.DevicesHeld != 3 || stats.Rejected != 3 || stats.Revision != 3 || stats.KeysHeld != 1 {
		t.Fatalf("Stats() = %+v, want three devices and three rejections", stats)
	}
	if got := vault.Summary(); got != (impl.Summary{Devices: 3, Keys: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want three devices", got)
	}
	if err := vault.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRotateVaultKeyIndexesEpochs(t *testing.T) {
	vault := newVault(t)
	if _, err := vault.RotateVaultKey(1); !errors.Is(err, impl.ErrKeyOrder) {
		t.Fatalf("RotateVaultKey to the current epoch = %v, want ErrKeyOrder", err)
	}
	if _, err := vault.RotateVaultKey(3); !errors.Is(err, impl.ErrKeyOrder) {
		t.Fatalf("RotateVaultKey skipping an epoch = %v, want ErrKeyOrder", err)
	}
	if _, err := vault.RotateVaultKey(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RotateVaultKey to epoch zero = %v, want ErrArgument", err)
	}
	second, err := vault.RotateVaultKey(2)
	if err != nil {
		t.Fatalf("RotateVaultKey(2): %v", err)
	}
	checkVaultScan(t, second.Scanned, vault.Config().MaxScan)
	second.Scanned = 0
	if second != (impl.RotateReport{KeyEpoch: 2, Revision: 1}) {
		t.Fatalf("RotateVaultKey(2) = %+v, want the second epoch at revision 1", second)
	}
	if _, err := vault.RotateVaultKey(2); !errors.Is(err, impl.ErrKeyOrder) {
		t.Fatalf("repeated RotateVaultKey(2) = %v, want ErrKeyOrder", err)
	}
	if _, err := vault.RotateVaultKey(3); err != nil {
		t.Fatalf("RotateVaultKey(3): %v", err)
	}
	last, err := vault.RotateVaultKey(4)
	if err != nil {
		t.Fatalf("RotateVaultKey(4): %v", err)
	}
	if _, err := vault.RotateVaultKey(5); !errors.Is(err, impl.ErrKeyHistory) {
		t.Fatalf("RotateVaultKey past the key history = %v, want ErrKeyHistory", err)
	}
	want := []impl.KeyView{
		{KeyEpoch: 1},
		{KeyEpoch: 2},
		{KeyEpoch: 3},
		{KeyEpoch: 4, Active: true},
	}
	if got := vault.Keys(); !slices.Equal(got, want) {
		t.Fatalf("Keys() = %+v, want %+v", got, want)
	}
	if view, ok := vault.KeyAt(1); !ok || view.Active {
		t.Fatalf("KeyAt(1) = %+v/%v, want it retired", view, ok)
	}
	if got := vault.CurrentKeyEpoch(); got != 4 {
		t.Fatalf("CurrentKeyEpoch() = %d, want 4", got)
	}
	if got := vault.LastRotate(); got != last {
		t.Fatalf("LastRotate() = %+v, want %+v", got, last)
	}
	stats := vault.Stats()
	if stats.Rotations != 3 || stats.Rejected != 5 || stats.KeysHeld != 4 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three rotations and five rejections", stats)
	}
	if err := vault.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPutGetAndDeleteEntry(t *testing.T) {
	vault := newVault(t)
	first, err := vault.PutEntry("e1", 1, 1, []byte("c1"))
	if err != nil {
		t.Fatalf("PutEntry(e1, 1): %v", err)
	}
	checkVaultScan(t, first.Scanned, vault.Config().MaxScan)
	first.Scanned = 0
	if first != (impl.PutReceipt{Entry: "e1", Version: 1, KeyEpoch: 1, Revision: 1}) {
		t.Fatalf("PutEntry(e1, 1) = %+v, want the first version at revision 1", first)
	}
	if view, ok := vault.GetEntry("e1"); !ok || view != (impl.EntryView{
		Entry: "e1", Version: 1, KeyEpoch: 1, Cipher: 2,
	}) {
		t.Fatalf("GetEntry(e1) = %+v/%v, want the first version", view, ok)
	}
	second, err := vault.PutEntry("e1", 2, 1, []byte("c22"))
	if err != nil {
		t.Fatalf("PutEntry(e1, 2): %v", err)
	}
	if second != (impl.PutReceipt{Entry: "e1", Version: 2, KeyEpoch: 1, Scanned: 1, Revision: 2}) {
		t.Fatalf("PutEntry(e1, 2) = %+v, want the second version at revision 2", second)
	}
	if got := vault.Entries(); !slices.Equal(got, []string{"e1"}) {
		t.Fatalf("Entries() = %v, want [e1]", got)
	}
	if view, ok := vault.KeyAt(1); !ok || view.Entries != 2 {
		t.Fatalf("KeyAt(1) = %+v/%v, want two entries on the epoch", view, ok)
	}
	tombstone, err := vault.DeleteEntry("e1", 3, 1)
	if err != nil {
		t.Fatalf("DeleteEntry(e1, 3): %v", err)
	}
	tombstone.Scanned = 0
	if tombstone != (impl.PutReceipt{Entry: "e1", Version: 3, KeyEpoch: 1, Deleted: true, Revision: 3}) {
		t.Fatalf("DeleteEntry(e1, 3) = %+v, want a tombstone at revision 3", tombstone)
	}
	if view, ok := vault.GetEntry("e1"); !ok || !view.Deleted || view.Version != 3 || view.Cipher != 0 {
		t.Fatalf("GetEntry(e1) after the delete = %+v/%v, want the tombstone", view, ok)
	}
	e2 := mustPutEntry(t, vault, "e2", 1, "x")
	if e2.Version != 1 || e2.Revision != 4 {
		t.Fatalf("PutEntry(e2) = %+v, want version one at revision 4", e2)
	}
	if got := vault.EntryCount(); got != 2 {
		t.Fatalf("EntryCount() = %d, want 2", got)
	}
	if got := vault.Summary(); got != (impl.Summary{Entries: 2, Keys: 1, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want two entries over one key", got)
	}
	stats := vault.Stats()
	if stats.Puts != 3 || stats.Deletes != 1 || stats.EntriesHeld != 2 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want three writes and one delete", stats)
	}
	if got := vault.LastPut(); got != e2 {
		t.Fatalf("LastPut() = %+v, want %+v", got, e2)
	}
	if err := vault.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMergeEntryKeepsLocalOnConflict(t *testing.T) {
	vault := newVault(t)
	mustPutEntry(t, vault, "e1", 1, "a")
	merged, err := vault.MergeEntry("e1", 3, 1, []byte("b"))
	if err != nil {
		t.Fatalf("MergeEntry(e1, 3): %v", err)
	}
	checkVaultScan(t, merged.Scanned, vault.Config().MaxScan)
	merged.Scanned = 0
	if merged != (impl.PutReceipt{Entry: "e1", Version: 3, KeyEpoch: 1, Merged: true, Revision: 2}) {
		t.Fatalf("MergeEntry(e1, 3) = %+v, want the newer remote version applied", merged)
	}
	if view, ok := vault.GetEntry("e1"); !ok || view.Version != 3 || view.Cipher != 1 {
		t.Fatalf("GetEntry(e1) after the merge = %+v/%v, want the merged version", view, ok)
	}
	noop, err := vault.MergeEntry("e1", 3, 1, []byte("b"))
	if err != nil {
		t.Fatalf("repeated MergeEntry: %v", err)
	}
	noop.Scanned = 0
	if noop != (impl.PutReceipt{Entry: "e1", Version: 3, KeyEpoch: 1, Revision: 2}) {
		t.Fatalf("identical MergeEntry = %+v, want an unchanged result", noop)
	}
	conflict, err := vault.MergeEntry("e1", 3, 1, []byte("c"))
	if err != nil {
		t.Fatalf("conflicting MergeEntry: %v", err)
	}
	conflict.Scanned = 0
	if conflict != (impl.PutReceipt{Entry: "e1", Version: 3, KeyEpoch: 1, Conflict: true, Revision: 3}) {
		t.Fatalf("conflicting MergeEntry = %+v, want a recorded conflict", conflict)
	}
	if view, ok := vault.GetEntry("e1"); !ok || view.Cipher != 1 {
		t.Fatalf("GetEntry(e1) after the conflict = %+v/%v, want the local cipher kept", view, ok)
	}
	if got := vault.Conflicts(); !slices.Equal(got, []string{"e1"}) {
		t.Fatalf("Conflicts() = %v, want [e1]", got)
	}
	if got := vault.Summary(); got != (impl.Summary{Entries: 1, Conflicts: 1, Keys: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want one conflict", got)
	}
	stats := vault.Stats()
	if stats.Puts != 1 || stats.Merges != 1 || stats.Conflicts != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one applied merge and one conflict", stats)
	}
	if got := vault.LastPut(); got != conflict {
		t.Fatalf("LastPut() = %+v, want %+v", got, conflict)
	}
	if err := vault.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTwoStepDeviceSyncAppliesBatch(t *testing.T) {
	vault := newVault(t)
	device := mustRegisterDevice(t, vault, "d1")
	if device != (impl.DeviceView{Device: "d1"}) {
		t.Fatalf("RegisterDevice(d1) = %+v, want a fresh device", device)
	}
	ticket := mustBeginSync(t, vault, "d1", 1)
	if ticket != (impl.SyncTicket{Ticket: "sync-1", Device: "d1", KeyEpoch: 1, Base: 1}) {
		t.Fatalf("BeginSync(d1) = %+v, want the first ticket", ticket)
	}
	first := mustStageEntry(t, vault, ticket.Ticket, "e1", 2, "ca")
	if first != (impl.StageView{Ticket: "sync-1", Entry: "e1", Version: 2, KeyEpoch: 1}) {
		t.Fatalf("StageEntry(e1) = %+v, want version two on the ticket epoch", first)
	}
	mustStageEntry(t, vault, ticket.Ticket, "e2", 1, "cb")
	receipt := mustCommitSync(t, vault, ticket.Ticket)
	receipt.Scanned = 0
	if receipt != (impl.SyncReceipt{Device: "d1", Applied: 2, Revision: 2}) {
		t.Fatalf("CommitSync = %+v, want two applied entries at revision 2", receipt)
	}
	if view, ok := vault.GetEntry("e1"); !ok || view.Version != 2 || view.KeyEpoch != 1 {
		t.Fatalf("GetEntry(e1) after the sync = %+v/%v, want the staged version", view, ok)
	}
	if view, ok := vault.GetEntry("e2"); !ok || view.Version != 1 {
		t.Fatalf("GetEntry(e2) after the sync = %+v/%v, want the staged entry", view, ok)
	}
	if view, ok := vault.Device("d1"); !ok || view != (impl.DeviceView{Device: "d1", Syncs: 1, Epoch: 1}) {
		t.Fatalf("Device(d1) = %+v/%v, want one completed sync", view, ok)
	}
	second := mustBeginSync(t, vault, "d1", 1)
	if second.Ticket != "sync-2" || second.Base != 2 {
		t.Fatalf("second BeginSync = %+v, want sync-2 over revision 2", second)
	}
	mustStageEntry(t, vault, second.Ticket, "e1", 3, "c3")
	third := mustCommitSync(t, vault, second.Ticket)
	if third.Applied != 1 || third.Revision != 3 {
		t.Fatalf("second CommitSync = %+v, want one entry at revision 3", third)
	}
	if got := vault.Summary(); got != (impl.Summary{Entries: 2, Devices: 1, Keys: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want two entries over one device", got)
	}
	stats := vault.Stats()
	if stats.Syncs != 2 || stats.Stages != 3 || stats.Rejected != 0 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want two syncs and three stages", stats)
	}
	if got := vault.LastSync(); got != third {
		t.Fatalf("LastSync() = %+v, want %+v", got, third)
	}
	if err := vault.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedArguments(t *testing.T) {
	vault := newVault(t)
	if _, err := vault.PutEntry("", 1, 1, []byte("c")); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PutEntry with an empty entry = %v, want ErrArgument", err)
	}
	if _, err := vault.PutEntry("e1", 0, 1, []byte("c")); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PutEntry with version zero = %v, want ErrArgument", err)
	}
	if _, err := vault.PutEntry("e1", 1, 2, []byte("c")); !errors.Is(err, impl.ErrKeyEpoch) {
		t.Fatalf("PutEntry on the wrong key epoch = %v, want ErrKeyEpoch", err)
	}
	if _, err := vault.PutEntry("e1", 1, 1, nil); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PutEntry without ciphertext = %v, want ErrArgument", err)
	}
	mustPutEntry(t, vault, "e1", 1, "c1")
	if _, err := vault.PutEntry("e1", 1, 1, []byte("c2")); !errors.Is(err, impl.ErrVersion) {
		t.Fatalf("PutEntry at the held version = %v, want ErrVersion", err)
	}
	if _, err := vault.RegisterDevice(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterDevice with an empty device = %v, want ErrArgument", err)
	}
	mustRegisterDevice(t, vault, "d1")
	if _, err := vault.RegisterDevice("d1"); !errors.Is(err, impl.ErrDuplicateDevice) {
		t.Fatalf("repeated RegisterDevice = %v, want ErrDuplicateDevice", err)
	}
	if _, err := vault.BeginSync("ghost", 1); !errors.Is(err, impl.ErrUnknownDevice) {
		t.Fatalf("BeginSync for an unknown device = %v, want ErrUnknownDevice", err)
	}
	if _, err := vault.BeginSync("d1", 2); !errors.Is(err, impl.ErrKeyEpoch) {
		t.Fatalf("BeginSync with a stale epoch = %v, want ErrKeyEpoch", err)
	}
	ticket := mustBeginSync(t, vault, "d1", 1)
	if _, err := vault.StageEntry("ghost", "e1", 2, []byte("c")); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("StageEntry on an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	if _, err := vault.StageEntry(ticket.Ticket, "", 1, []byte("c")); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("StageEntry with an empty entry = %v, want ErrArgument", err)
	}
	if _, err := vault.StageEntry(ticket.Ticket, "e1", 0, []byte("c")); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("StageEntry with version zero = %v, want ErrArgument", err)
	}
	if _, err := vault.StageEntry(ticket.Ticket, "e1", 1, nil); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("StageEntry without ciphertext = %v, want ErrArgument", err)
	}
	mustStageEntry(t, vault, ticket.Ticket, "e1", 2, "c2")
	commit := mustCommitSync(t, vault, ticket.Ticket)
	if commit.Applied != 1 || commit.Revision != 3 {
		t.Fatalf("CommitSync = %+v, want one entry at revision 3", commit)
	}
	if _, err := vault.StageEntry(ticket.Ticket, "e1", 3, []byte("c3")); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("StageEntry on a closed ticket = %v, want ErrTicketClosed", err)
	}
	if err := vault.AbortSync(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("AbortSync on a closed ticket = %v, want ErrTicketClosed", err)
	}
	if _, err := vault.CommitSync("ghost"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CommitSync on an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	stats := vault.Stats()
	if stats.Rejected != 16 || stats.Puts != 1 || stats.Stages != 1 || stats.Syncs != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want sixteen rejections at revision 3", stats)
	}
	if view, ok := vault.GetEntry("e1"); !ok || view.Version != 2 {
		t.Fatalf("GetEntry(e1) = %+v/%v, want the committed version", view, ok)
	}
	if err := vault.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEntryDeviceAndKeyQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxEntries:    2,
		MaxDevices:    2,
		MaxKeyHistory: 2,
		MaxStaged:     2,
		MaxScan:       16,
	}
	vault := impl.NewVaultLedger(cfg)
	mustPutEntry(t, vault, "e1", 1, "a")
	mustPutEntry(t, vault, "e2", 1, "b")
	if _, err := vault.PutEntry("e3", 1, 1, []byte("c")); !errors.Is(err, impl.ErrEntryLimit) {
		t.Fatalf("PutEntry past the entry capacity = %v, want ErrEntryLimit", err)
	}
	mustRegisterDevice(t, vault, "d1")
	mustRegisterDevice(t, vault, "d2")
	if _, err := vault.RegisterDevice("d3"); !errors.Is(err, impl.ErrDeviceLimit) {
		t.Fatalf("RegisterDevice past the device capacity = %v, want ErrDeviceLimit", err)
	}
	ticket := mustBeginSync(t, vault, "d1", 1)
	mustStageEntry(t, vault, ticket.Ticket, "e1", 2, "a2")
	mustStageEntry(t, vault, ticket.Ticket, "e2", 2, "b2")
	if _, err := vault.StageEntry(ticket.Ticket, "e3", 2, []byte("c2")); !errors.Is(err, impl.ErrStageLimit) {
		t.Fatalf("StageEntry past the stage capacity = %v, want ErrStageLimit", err)
	}
	if err := vault.AbortSync(ticket.Ticket); err != nil {
		t.Fatalf("AbortSync(%s): %v", ticket.Ticket, err)
	}
	if _, err := vault.RotateVaultKey(2); err != nil {
		t.Fatalf("RotateVaultKey(2): %v", err)
	}
	if _, err := vault.RotateVaultKey(3); !errors.Is(err, impl.ErrKeyHistory) {
		t.Fatalf("RotateVaultKey past the key history = %v, want ErrKeyHistory", err)
	}
	tightEntries := cfg
	tightEntries.MaxEntries = 1
	if err := vault.Configure(tightEntries); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the entry count = %v, want ErrConfig", err)
	}
	tightDevices := cfg
	tightDevices.MaxDevices = 1
	if err := vault.Configure(tightDevices); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the device count = %v, want ErrConfig", err)
	}
	tightKeys := cfg
	tightKeys.MaxKeyHistory = 1
	if err := vault.Configure(tightKeys); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the key count = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxEntries:    4,
		MaxDevices:    4,
		MaxKeyHistory: 4,
		MaxStaged:     3,
		MaxScan:       24,
	}
	if err := vault.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustPutEntry(t, vault, "e3", 1, "c")
	mustRegisterDevice(t, vault, "d3")
	if got := vault.Summary(); got != (impl.Summary{Entries: 3, Devices: 3, Keys: 2, Revision: 7}) {
		t.Fatalf("Summary() = %+v, want three entries over two keys", got)
	}
	stats := vault.Stats()
	if stats.Puts != 3 || stats.Rotations != 1 || stats.Rejected != 7 || stats.EntriesHeld != 3 || stats.DevicesHeld != 3 {
		t.Fatalf("Stats() = %+v, want three puts and seven rejections", stats)
	}
	if err := vault.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSyncAndRotationScanBudget(t *testing.T) {
	cfg := impl.Config{
		MaxEntries:    6,
		MaxDevices:    4,
		MaxKeyHistory: 4,
		MaxStaged:     4,
		MaxScan:       8,
	}
	vault := impl.NewVaultLedger(cfg)
	mustPutEntry(t, vault, "e1", 1, "a")
	mustPutEntry(t, vault, "e2", 1, "b")
	mustPutEntry(t, vault, "e3", 1, "c")
	mustRegisterDevice(t, vault, "d1")
	ticket := mustBeginSync(t, vault, "d1", 1)
	mustStageEntry(t, vault, ticket.Ticket, "e1", 2, "a2")
	mustStageEntry(t, vault, ticket.Ticket, "e2", 2, "b2")
	receipt := mustCommitSync(t, vault, ticket.Ticket)
	checkVaultScan(t, receipt.Scanned, vault.Config().MaxScan)
	rotation, err := vault.RotateVaultKey(2)
	if err != nil {
		t.Fatalf("RotateVaultKey(2): %v", err)
	}
	checkVaultScan(t, rotation.Scanned, vault.Config().MaxScan)
	if got := vault.Stats().Scanned; got < 0 || got > vault.Config().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 0 and %d", got, vault.Config().MaxScan)
	}
	if got := vault.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := vault.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsVault(t *testing.T) {
	source := newVault(t)
	mustPutEntry(t, source, "e1", 1, "a")
	mustPutEntry(t, source, "e2", 1, "b")
	mustRegisterDevice(t, source, "d1")
	ticket := mustBeginSync(t, source, "d1", 1)
	mustStageEntry(t, source, ticket.Ticket, "e1", 2, "a2")
	mustCommitSync(t, source, ticket.Ticket)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewVaultLedger(impl.Config{
		MaxEntries:    10,
		MaxDevices:    10,
		MaxKeyHistory: 8,
		MaxStaged:     8,
		MaxScan:       48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testVaultConfig() {
		t.Fatalf("Config() after restore = %+v, want %+v", got, testVaultConfig())
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() after restore = %d, want 4", got)
	}
	if got := fresh.CurrentKeyEpoch(); got != 1 {
		t.Fatalf("CurrentKeyEpoch() after restore = %d, want 1", got)
	}
	if got := fresh.KeyCount(); got != 1 {
		t.Fatalf("KeyCount() after restore = %d, want 1", got)
	}
	if got := fresh.EntryCount(); got != 2 {
		t.Fatalf("EntryCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.GetEntry("e1"); !ok || view.Version != 2 || view.KeyEpoch != 1 {
		t.Fatalf("GetEntry(e1) after restore = %+v/%v, want the synced version", view, ok)
	}
	if view, ok := fresh.GetEntry("e2"); !ok || view.Version != 1 {
		t.Fatalf("GetEntry(e2) after restore = %+v/%v, want the first version", view, ok)
	}
	if view, ok := fresh.Device("d1"); !ok || view.Syncs != 1 || view.Epoch != 1 {
		t.Fatalf("Device(d1) after restore = %+v/%v, want one completed sync", view, ok)
	}
	if got := fresh.Summary(); got != (impl.Summary{Entries: 2, Devices: 1, Keys: 1, Revision: 4}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if _, err := fresh.RotateVaultKey(2); err != nil {
		t.Fatalf("RotateVaultKey(2) after restore: %v", err)
	}
	written, err := fresh.PutEntry("e3", 1, 2, []byte("c"))
	if err != nil {
		t.Fatalf("PutEntry(e3) after restore: %v", err)
	}
	if written.Revision != 6 {
		t.Fatalf("PutEntry(e3) = %+v, want revision 6", written)
	}
	if view, ok := fresh.GetEntry("e3"); !ok || view.KeyEpoch != 2 {
		t.Fatalf("GetEntry(e3) = %+v/%v, want the second epoch", view, ok)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectedRestoreLeavesVaultIntact(t *testing.T) {
	vault := newVault(t)
	mustPutEntry(t, vault, "e1", 1, "a")
	mustPutEntry(t, vault, "e2", 1, "b")
	mustRegisterDevice(t, vault, "d1")
	data, err := vault.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-vault-snapshot"), data[:len(data)/2]} {
		if err := vault.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := vault.Generation(); got != 3 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 3", i, got)
		}
		if got := vault.EntryCount(); got != 2 {
			t.Fatalf("EntryCount() after rejected payload %d = %d, want 2", i, got)
		}
		if view, ok := vault.GetEntry("e1"); !ok || view.Version != 1 || view.Deleted {
			t.Fatalf("GetEntry(e1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := vault.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if err := vault.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelWritesOnDistinctEntries(t *testing.T) {
	vault := newVault(t)
	entries := []string{"e0", "e1", "e2", "e3", "e4", "e5"}
	var wg sync.WaitGroup
	failures := make(chan error, len(entries))
	for _, entry := range entries {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := vault.PutEntry(id, 1, 1, []byte("cipher-"+id)); err != nil {
				failures <- err
			}
		}(entry)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel PutEntry: %v", err)
	}
	if got := vault.EntryCount(); got != 6 {
		t.Fatalf("EntryCount() = %d, want 6", got)
	}
	for _, entry := range entries {
		if view, ok := vault.GetEntry(entry); !ok || view.Version != 1 || view.Deleted {
			t.Fatalf("GetEntry(%s) = %+v/%v, want one live entry", entry, view, ok)
		}
	}
	if got := vault.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	stats := vault.Stats()
	if stats.Puts != 6 || stats.Rejected != 0 || stats.EntriesHeld != 6 {
		t.Fatalf("Stats() = %+v, want six puts", stats)
	}
	if got := vault.Summary(); got != (impl.Summary{Entries: 6, Keys: 1, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want six entries over one key", got)
	}
	if err := vault.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectVersionAndEpochWrites(t *testing.T) {
	vault := newVault(t)
	if _, err := vault.PutEntry("e1", 2, 2, []byte("c")); !errors.Is(err, impl.ErrKeyEpoch) {
		t.Fatalf("PutEntry on a future epoch = %v, want ErrKeyEpoch", err)
	}
	mustPutEntry(t, vault, "e1", 2, "c1")
	if _, err := vault.PutEntry("e1", 2, 1, []byte("c2")); !errors.Is(err, impl.ErrVersion) {
		t.Fatalf("PutEntry at the held version = %v, want ErrVersion", err)
	}
	if _, err := vault.PutEntry("e1", 1, 1, []byte("c2")); !errors.Is(err, impl.ErrVersion) {
		t.Fatalf("PutEntry at an older version = %v, want ErrVersion", err)
	}
	if _, err := vault.DeleteEntry("e1", 1, 1); !errors.Is(err, impl.ErrVersion) {
		t.Fatalf("DeleteEntry at an older version = %v, want ErrVersion", err)
	}
	if _, err := vault.DeleteEntry("ghost", 1, 1); !errors.Is(err, impl.ErrUnknownEntry) {
		t.Fatalf("DeleteEntry for an unknown entry = %v, want ErrUnknownEntry", err)
	}
	if _, err := vault.MergeEntry("ghost", 1, 2, []byte("c")); !errors.Is(err, impl.ErrKeyEpoch) {
		t.Fatalf("MergeEntry on a stale epoch = %v, want ErrKeyEpoch", err)
	}
	if _, err := vault.MergeEntry("ghost", 0, 1, []byte("c")); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("MergeEntry with version zero = %v, want ErrArgument", err)
	}
	if _, err := vault.MergeEntry("ghost", 1, 1, nil); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("MergeEntry without ciphertext = %v, want ErrArgument", err)
	}
	if _, err := vault.MergeEntry("e1", 2, 1, []byte("c1")); err != nil {
		t.Fatalf("idempotent MergeEntry: %v", err)
	}
	conflict, err := vault.MergeEntry("e1", 2, 1, []byte("other"))
	if err != nil {
		t.Fatalf("conflicting MergeEntry: %v", err)
	}
	if !conflict.Conflict || conflict.Revision != 2 {
		t.Fatalf("conflicting MergeEntry = %+v, want a conflict at revision 2", conflict)
	}
	stats := vault.Stats()
	if stats.Rejected != 8 || stats.Puts != 1 || stats.Conflicts != 1 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want eight rejections and one conflict", stats)
	}
	if err := vault.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSyncTicketLifecycle(t *testing.T) {
	vault := newVault(t)
	mustRegisterDevice(t, vault, "d1")
	ticket := mustBeginSync(t, vault, "d1", 1)
	if ticket.Ticket != "sync-1" {
		t.Fatalf("BeginSync ticket = %q, want sync-1", ticket.Ticket)
	}
	staged, err := vault.StageDelete(ticket.Ticket, "e1", 1)
	if err != nil {
		t.Fatalf("StageDelete(e1): %v", err)
	}
	if !staged.Deleted || staged.KeyEpoch != 1 {
		t.Fatalf("StageDelete(e1) = %+v, want a tombstone on the ticket epoch", staged)
	}
	if err := vault.AbortSync(ticket.Ticket); err != nil {
		t.Fatalf("AbortSync(%s): %v", ticket.Ticket, err)
	}
	if err := vault.AbortSync(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated AbortSync = %v, want ErrTicketClosed", err)
	}
	if _, err := vault.CommitSync(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("CommitSync after the abort = %v, want ErrTicketClosed", err)
	}
	if _, err := vault.StageEntry(ticket.Ticket, "e1", 1, []byte("c")); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("StageEntry after the abort = %v, want ErrTicketClosed", err)
	}
	if _, err := vault.CommitSync("ghost"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CommitSync for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	second := mustBeginSync(t, vault, "d1", 1)
	if second.Ticket != "sync-2" {
		t.Fatalf("second BeginSync ticket = %q, want sync-2", second.Ticket)
	}
	mustStageEntry(t, vault, second.Ticket, "e1", 5, "c5")
	receipt := mustCommitSync(t, vault, second.Ticket)
	if receipt.Applied != 1 || receipt.Revision != 2 {
		t.Fatalf("CommitSync = %+v, want one entry at revision 2", receipt)
	}
	if _, err := vault.CommitSync(second.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated CommitSync = %v, want ErrTicketClosed", err)
	}
	if view, ok := vault.GetEntry("e1"); !ok || view.Version != 5 || view.KeyEpoch != 1 {
		t.Fatalf("GetEntry(e1) = %+v/%v, want the committed version", view, ok)
	}
	stats := vault.Stats()
	if stats.Rejected != 5 || stats.Revision != 2 || stats.StagedHeld != 0 || stats.Syncs != 1 {
		t.Fatalf("Stats() = %+v, want five rejections and one sync", stats)
	}
	if err := vault.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMergeEntryCreatesMissingEntry(t *testing.T) {
	vault := newVault(t)
	created, err := vault.MergeEntry("e9", 3, 1, []byte("c9"))
	if err != nil {
		t.Fatalf("MergeEntry(e9, 3): %v", err)
	}
	checkVaultScan(t, created.Scanned, vault.Config().MaxScan)
	created.Scanned = 0
	if created != (impl.PutReceipt{Entry: "e9", Version: 3, KeyEpoch: 1, Revision: 1}) {
		t.Fatalf("MergeEntry(e9, 3) = %+v, want a created entry at revision 1", created)
	}
	if view, ok := vault.GetEntry("e9"); !ok || view.Version != 3 || view.Cipher != 2 {
		t.Fatalf("GetEntry(e9) = %+v/%v, want the merged entry", view, ok)
	}
	updated, err := vault.MergeEntry("e9", 4, 1, []byte("c44"))
	if err != nil {
		t.Fatalf("MergeEntry(e9, 4): %v", err)
	}
	updated.Scanned = 0
	if updated != (impl.PutReceipt{Entry: "e9", Version: 4, KeyEpoch: 1, Merged: true, Revision: 2}) {
		t.Fatalf("MergeEntry(e9, 4) = %+v, want the newer version at revision 2", updated)
	}
	if got := vault.Summary(); got != (impl.Summary{Entries: 1, Keys: 1, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want one merged entry", got)
	}
	stats := vault.Stats()
	if stats.Merges != 2 || stats.Rejected != 0 || stats.Conflicts != 0 {
		t.Fatalf("Stats() = %+v, want two applied merges", stats)
	}
	if err := vault.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
