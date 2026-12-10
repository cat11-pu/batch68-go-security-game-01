package task

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-webauthn-large-blob-quota"
)

func testBlobConfig() impl.Config {
	return impl.Config{
		MaxCredentials: 4,
		MaxBlobBytes:   32,
		MaxTotalBytes:  120,
		MaxBackups:     2,
		MaxScan:        8,
	}
}

func newBlobStore(t *testing.T) *impl.LargeBlobStore {
	t.Helper()
	return impl.NewLargeBlobStore(testBlobConfig())
}

func registerCredential(t *testing.T, store *impl.LargeBlobStore, credential string) impl.CredentialView {
	t.Helper()
	view, err := store.RegisterCredential(credential)
	if err != nil {
		t.Fatalf("RegisterCredential(%s): %v", credential, err)
	}
	return view
}

func putBlob(t *testing.T, store *impl.LargeBlobStore, credential string, size int) impl.PutReceipt {
	t.Helper()
	receipt, err := store.PutBlob(credential, blobOf(size))
	if err != nil {
		t.Fatalf("PutBlob(%s, %d bytes): %v", credential, size, err)
	}
	return receipt
}

func replaceBlob(t *testing.T, store *impl.LargeBlobStore, credential string, size int) impl.ReplaceReceipt {
	t.Helper()
	receipt, err := store.ReplaceBlob(credential, blobOf(size))
	if err != nil {
		t.Fatalf("ReplaceBlob(%s, %d bytes): %v", credential, size, err)
	}
	return receipt
}

func backupBlob(t *testing.T, store *impl.LargeBlobStore, credential, label string) impl.BackupReceipt {
	t.Helper()
	receipt, err := store.BackupBlob(credential, label)
	if err != nil {
		t.Fatalf("BackupBlob(%s, %s): %v", credential, label, err)
	}
	return receipt
}

func blobOf(size int) string {
	return strings.Repeat("b", size)
}

func wantLabels(t *testing.T, what string, got, want []string) {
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

func wantBackupLabels(t *testing.T, what string, got []impl.BackupView, want []string) {
	t.Helper()
	var labels []string
	for _, view := range got {
		labels = append(labels, view.Label)
	}
	if want == nil {
		if len(labels) != 0 {
			t.Fatalf("%s = %v, want none", what, labels)
		}
		return
	}
	if !slices.Equal(labels, want) {
		t.Fatalf("%s = %v, want %v", what, labels, want)
	}
}

func TestNewStoreReportsEmptyState(t *testing.T) {
	store := impl.NewLargeBlobStore(testBlobConfig())
	if got := store.Config(); got != testBlobConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testBlobConfig())
	}
	if got := store.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := store.Credentials(); len(got) != 0 {
		t.Fatalf("Credentials() = %v, want none", got)
	}
	if got := store.CredentialCount(); got != 0 {
		t.Fatalf("CredentialCount() = %d, want 0", got)
	}
	if view, ok := store.Credential("cred1"); ok || view.Credential != "" {
		t.Fatalf("Credential(cred1) = %+v/%v, want an unknown credential", view, ok)
	}
	if view, ok := store.GetBlob("cred1"); ok || view.Bytes != 0 {
		t.Fatalf("GetBlob(cred1) = %+v/%v, want no blob", view, ok)
	}
	if size, ok := store.BlobSize("cred1"); ok || size != 0 {
		t.Fatalf("BlobSize(cred1) = %d/%v, want no blob", size, ok)
	}
	if got := store.Backups("cred1"); len(got) != 0 {
		t.Fatalf("Backups(cred1) = %+v, want none", got)
	}
	if got := store.BackupCount("cred1"); got != 0 {
		t.Fatalf("BackupCount(cred1) = %d, want 0", got)
	}
	if got := store.BackupBytes("cred1"); got != 0 {
		t.Fatalf("BackupBytes(cred1) = %d, want 0", got)
	}
	if got := store.Pending(); len(got) != 0 {
		t.Fatalf("Pending() = %v, want none", got)
	}
	if got := store.PendingBytes(); got != 0 {
		t.Fatalf("PendingBytes() = %d, want 0", got)
	}
	if got := store.Usage(); got != (impl.UsageView{Limit: testBlobConfig().MaxTotalBytes}) {
		t.Fatalf("Usage() = %+v, want an empty ledger with the total bound", got)
	}
	if got := store.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := store.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := store.LastPut(); got != (impl.PutReceipt{}) {
		t.Fatalf("LastPut() = %+v, want zero", got)
	}
	if got := store.LastReplace(); got != (impl.ReplaceReceipt{}) {
		t.Fatalf("LastReplace() = %+v, want zero", got)
	}
	if got := store.LastReclaim(); got != (impl.ReclaimReport{}) {
		t.Fatalf("LastReclaim() = %+v, want zero", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate() on an empty store: %v", err)
	}
}

func TestConfigureAcceptsShrinkAndKeepsExistingBlobs(t *testing.T) {
	store := newBlobStore(t)
	registerCredential(t, store, "cred1")
	putBlob(t, store, "cred1", 16)
	shrink := impl.Config{
		MaxCredentials: 2,
		MaxBlobBytes:   8,
		MaxTotalBytes:  16,
		MaxBackups:     1,
		MaxScan:        4,
	}
	if err := store.Configure(shrink); err != nil {
		t.Fatalf("Configure(%+v) on a store holding a larger blob: %v", shrink, err)
	}
	if got := store.Config(); got != shrink {
		t.Fatalf("Config() = %+v, want %+v", got, shrink)
	}
	if size, ok := store.BlobSize("cred1"); !ok || size != 16 {
		t.Fatalf("BlobSize(cred1) after the shrink = %d/%v, want the existing 16 bytes kept", size, ok)
	}
	registerCredential(t, store, "cred2")
	if _, err := store.PutBlob("cred2", blobOf(16)); !errors.Is(err, impl.ErrBlobLimit) {
		t.Fatalf("PutBlob above the shrunk per-blob bound = %v, want ErrBlobLimit", err)
	}
	if _, err := store.PutBlob("cred2", blobOf(8)); !errors.Is(err, impl.ErrTotalLimit) {
		t.Fatalf("PutBlob above the shrunk total bound = %v, want ErrTotalLimit", err)
	}
	if err := store.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := shrink
	negative.MaxBackups = -1
	if err := store.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative backup bound = %v, want ErrConfig", err)
	}
	if got := store.Config(); got != shrink {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, shrink)
	}
	if got := store.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4 after two writes, one registration and one configure", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterCredentialAndListing(t *testing.T) {
	store := newBlobStore(t)
	if got := registerCredential(t, store, "cred1"); got != (impl.CredentialView{Credential: "cred1", Revision: 1}) {
		t.Fatalf("RegisterCredential(cred1) = %+v, want an empty credential at revision 1", got)
	}
	if got := registerCredential(t, store, "cred2"); got != (impl.CredentialView{Credential: "cred2", Revision: 2}) {
		t.Fatalf("RegisterCredential(cred2) = %+v, want an empty credential at revision 2", got)
	}
	wantLabels(t, "Credentials()", store.Credentials(), []string{"cred1", "cred2"})
	if got := store.CredentialCount(); got != 2 {
		t.Fatalf("CredentialCount() = %d, want 2", got)
	}
	if _, err := store.RegisterCredential("cred1"); !errors.Is(err, impl.ErrDuplicateCredential) {
		t.Fatalf("repeated RegisterCredential = %v, want ErrDuplicateCredential", err)
	}
	if _, err := store.RegisterCredential(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterCredential with an empty name = %v, want ErrArgument", err)
	}
	registerCredential(t, store, "cred3")
	registerCredential(t, store, "cred4")
	if _, err := store.RegisterCredential("cred5"); !errors.Is(err, impl.ErrCredentialLimit) {
		t.Fatalf("RegisterCredential past the credential cap = %v, want ErrCredentialLimit", err)
	}
	if got := store.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if got := store.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPutAndReadBlob(t *testing.T) {
	store := newBlobStore(t)
	registerCredential(t, store, "cred1")
	payload := blobOf(8)
	receipt, err := store.PutBlob("cred1", payload)
	if err != nil {
		t.Fatalf("PutBlob: %v", err)
	}
	if receipt != (impl.PutReceipt{Credential: "cred1", Bytes: 8, Used: 8, Serial: 1, Revision: 2}) {
		t.Fatalf("PutBlob = %+v, want eight bytes at serial 1", receipt)
	}
	if got := store.LastPut(); got != receipt {
		t.Fatalf("LastPut() = %+v, want %+v", got, receipt)
	}
	view, ok := store.GetBlob("cred1")
	if !ok || view != (impl.BlobView{Credential: "cred1", Payload: payload, Bytes: 8, Serial: 1, Revision: 2}) {
		t.Fatalf("GetBlob(cred1) = %+v/%v, want the stored payload", view, ok)
	}
	if size, ok := store.BlobSize("cred1"); !ok || size != 8 {
		t.Fatalf("BlobSize(cred1) = %d/%v, want 8", size, ok)
	}
	if view, ok := store.Credential("cred1"); !ok || view.BlobBytes != 8 || view.Backups != 0 || view.Revision != 2 {
		t.Fatalf("Credential(cred1) = %+v/%v, want eight live bytes", view, ok)
	}
	if _, err := store.PutBlob("cred1", payload); !errors.Is(err, impl.ErrDuplicateBlob) {
		t.Fatalf("repeated PutBlob = %v, want ErrDuplicateBlob", err)
	}
	if got := store.Usage(); got != (impl.UsageView{
		Credentials: 1, Blobs: 1, Backups: 0, LiveBytes: 8, BackupBytes: 0, PendingBytes: 0,
		TotalBytes: 8, Limit: testBlobConfig().MaxTotalBytes, Revision: 2,
	}) {
		t.Fatalf("Usage() = %+v, want eight live bytes", got)
	}
	if got := store.Summary(); got != (impl.Summary{Credentials: 1, Blobs: 1, LiveBytes: 8, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want one live blob", got)
	}
	stats := store.Stats()
	if stats.Registered != 1 || stats.Puts != 1 || stats.Rejected != 1 || stats.Credentials != 1 || stats.Blobs != 1 || stats.Bytes != 8 {
		t.Fatalf("Stats() = %+v, want one registration, one put and one rejection", stats)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReplaceBlobAdjustsByteLedger(t *testing.T) {
	store := newBlobStore(t)
	registerCredential(t, store, "cred1")
	putBlob(t, store, "cred1", 16)
	receipt := replaceBlob(t, store, "cred1", 8)
	if receipt != (impl.ReplaceReceipt{Credential: "cred1", Bytes: 8, Previous: 16, Used: 8, Serial: 2, Revision: 3}) {
		t.Fatalf("ReplaceBlob = %+v, want the size difference deducted at revision 3", receipt)
	}
	if got := store.LastReplace(); got != receipt {
		t.Fatalf("LastReplace() = %+v, want %+v", got, receipt)
	}
	if size, ok := store.BlobSize("cred1"); !ok || size != 8 {
		t.Fatalf("BlobSize(cred1) = %d/%v, want 8", size, ok)
	}
	if got := store.Usage(); got.LiveBytes != 8 || got.TotalBytes != 8 {
		t.Fatalf("Usage() = %+v, want the ledger reduced to eight bytes", got)
	}
	if view, ok := store.Credential("cred1"); !ok || view.BlobBytes != 8 {
		t.Fatalf("Credential(cred1) = %+v/%v, want eight live bytes", view, ok)
	}
	if _, err := store.ReplaceBlob("cred1", blobOf(40)); !errors.Is(err, impl.ErrBlobLimit) {
		t.Fatalf("ReplaceBlob above the per-blob bound = %v, want ErrBlobLimit", err)
	}
	if _, err := store.ReplaceBlob("cred1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ReplaceBlob with an empty payload = %v, want ErrArgument", err)
	}
	if got := store.Stats().Replaces; got != 1 {
		t.Fatalf("Stats().Replaces = %d, want 1", got)
	}
	if got := store.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDeleteBlobReleasesLiveBytes(t *testing.T) {
	store := newBlobStore(t)
	registerCredential(t, store, "cred1")
	putBlob(t, store, "cred1", 8)
	receipt, err := store.DeleteBlob("cred1")
	if err != nil {
		t.Fatalf("DeleteBlob: %v", err)
	}
	if receipt != (impl.DeleteReceipt{Credential: "cred1", Released: 8, Used: 0, Revision: 3}) {
		t.Fatalf("DeleteBlob = %+v, want eight bytes released at revision 3", receipt)
	}
	if size, ok := store.BlobSize("cred1"); ok || size != 0 {
		t.Fatalf("BlobSize(cred1) = %d/%v, want no blob", size, ok)
	}
	if view, ok := store.GetBlob("cred1"); ok || view.Bytes != 0 {
		t.Fatalf("GetBlob(cred1) = %+v/%v, want no blob", view, ok)
	}
	if _, err := store.DeleteBlob("cred1"); !errors.Is(err, impl.ErrNoBlob) {
		t.Fatalf("repeated DeleteBlob = %v, want ErrNoBlob", err)
	}
	if got := store.Usage(); got.LiveBytes != 0 || got.TotalBytes != 0 {
		t.Fatalf("Usage() = %+v, want the live bytes released", got)
	}
	putBlob(t, store, "cred1", 16)
	if got := store.Usage().LiveBytes; got != 16 {
		t.Fatalf("Usage().LiveBytes = %d, want the credential reusable", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBackupAndRestoreBackup(t *testing.T) {
	store := newBlobStore(t)
	registerCredential(t, store, "cred1")
	putBlob(t, store, "cred1", 8)
	receipt := backupBlob(t, store, "cred1", "v1")
	if receipt != (impl.BackupReceipt{Credential: "cred1", Label: "v1", Bytes: 8, Backups: 1, Used: 16, Revision: 3}) {
		t.Fatalf("BackupBlob = %+v, want the first copy counted at revision 3", receipt)
	}
	wantBackupLabels(t, "Backups(cred1)", store.Backups("cred1"), []string{"v1"})
	if got := store.Backups("cred1"); len(got) != 1 || got[0].Payload != blobOf(8) || got[0].Bytes != 8 || got[0].Serial != 2 {
		t.Fatalf("Backups(cred1) = %+v, want the eight-byte copy at serial 2", got)
	}
	if got := store.BackupCount("cred1"); got != 1 {
		t.Fatalf("BackupCount(cred1) = %d, want 1", got)
	}
	if got := store.BackupBytes("cred1"); got != 8 {
		t.Fatalf("BackupBytes(cred1) = %d, want 8", got)
	}
	replaceBlob(t, store, "cred1", 16)
	if got := store.Usage(); got.LiveBytes != 16 || got.BackupBytes != 8 || got.TotalBytes != 24 {
		t.Fatalf("Usage() = %+v, want sixteen live and eight backup bytes", got)
	}
	restored, err := store.RestoreBackup("cred1", "v1")
	if err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}
	if restored != (impl.RestoreBackupReceipt{Credential: "cred1", Label: "v1", Bytes: 8, Serial: 4, Revision: 5}) {
		t.Fatalf("RestoreBackup = %+v, want the eight-byte copy back at serial 4", restored)
	}
	if size, ok := store.BlobSize("cred1"); !ok || size != 8 {
		t.Fatalf("BlobSize(cred1) after the restore = %d/%v, want 8", size, ok)
	}
	if got := store.BackupCount("cred1"); got != 1 {
		t.Fatalf("BackupCount(cred1) after the restore = %d, want the backup retained", got)
	}
	if got := store.Usage(); got.LiveBytes != 8 || got.BackupBytes != 8 || got.TotalBytes != 16 {
		t.Fatalf("Usage() = %+v, want the restored ledger", got)
	}
	if got := store.Stats().BackupRestores; got != 1 {
		t.Fatalf("Stats().BackupRestores = %d, want 1", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedBlobs(t *testing.T) {
	store := newBlobStore(t)
	registerCredential(t, store, "cred1")
	putBlob(t, store, "cred1", 8)
	registerCredential(t, store, "cred2")
	if _, err := store.PutBlob("", blobOf(4)); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PutBlob with an empty credential = %v, want ErrArgument", err)
	}
	if _, err := store.PutBlob("ghost", blobOf(4)); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("PutBlob for an unknown credential = %v, want ErrUnknownCredential", err)
	}
	if _, err := store.PutBlob("cred2", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PutBlob with an empty payload = %v, want ErrArgument", err)
	}
	if _, err := store.PutBlob("cred1", blobOf(4)); !errors.Is(err, impl.ErrDuplicateBlob) {
		t.Fatalf("PutBlob over an existing blob = %v, want ErrDuplicateBlob", err)
	}
	if _, err := store.PutBlob("cred2", blobOf(33)); !errors.Is(err, impl.ErrBlobLimit) {
		t.Fatalf("PutBlob above the per-blob bound = %v, want ErrBlobLimit", err)
	}
	if _, err := store.ReplaceBlob("ghost", blobOf(4)); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("ReplaceBlob for an unknown credential = %v, want ErrUnknownCredential", err)
	}
	if _, err := store.ReplaceBlob("cred2", blobOf(4)); !errors.Is(err, impl.ErrNoBlob) {
		t.Fatalf("ReplaceBlob without a live blob = %v, want ErrNoBlob", err)
	}
	if view, ok := store.GetBlob("cred2"); ok || view.Bytes != 0 {
		t.Fatalf("GetBlob(cred2) = %+v/%v, want no blob", view, ok)
	}
	if _, err := store.DeleteBlob("cred2"); !errors.Is(err, impl.ErrNoBlob) {
		t.Fatalf("DeleteBlob without a live blob = %v, want ErrNoBlob", err)
	}
	if got := store.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if size, ok := store.BlobSize("cred1"); !ok || size != 8 {
		t.Fatalf("BlobSize(cred1) = %d/%v, want the rejected writes to leave it at 8", size, ok)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedCredentials(t *testing.T) {
	store := newBlobStore(t)
	registerCredential(t, store, "cred1")
	putBlob(t, store, "cred1", 8)
	if _, err := store.RegisterCredential(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterCredential with an empty name = %v, want ErrArgument", err)
	}
	if _, err := store.RegisterCredential("cred1"); !errors.Is(err, impl.ErrDuplicateCredential) {
		t.Fatalf("repeated RegisterCredential = %v, want ErrDuplicateCredential", err)
	}
	if _, err := store.BackupBlob("cred1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BackupBlob with an empty label = %v, want ErrArgument", err)
	}
	if _, err := store.BackupBlob("ghost", "v1"); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("BackupBlob for an unknown credential = %v, want ErrUnknownCredential", err)
	}
	if _, err := store.DeleteCredential(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DeleteCredential with an empty name = %v, want ErrArgument", err)
	}
	if _, err := store.DeleteCredential("ghost"); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("DeleteCredential for an unknown credential = %v, want ErrUnknownCredential", err)
	}
	if view, ok := store.Credential("ghost"); ok || view.Credential != "" {
		t.Fatalf("Credential(ghost) = %+v/%v, want an unknown credential", view, ok)
	}
	if got := store.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := store.CredentialCount(); got != 1 {
		t.Fatalf("CredentialCount() = %d, want 1", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedBackups(t *testing.T) {
	store := newBlobStore(t)
	registerCredential(t, store, "cred1")
	registerCredential(t, store, "cred2")
	if _, err := store.BackupBlob("cred2", "v1"); !errors.Is(err, impl.ErrNoBlob) {
		t.Fatalf("BackupBlob without a live blob = %v, want ErrNoBlob", err)
	}
	putBlob(t, store, "cred1", 8)
	backupBlob(t, store, "cred1", "v1")
	if _, err := store.BackupBlob("cred1", "v1"); !errors.Is(err, impl.ErrDuplicateBackup) {
		t.Fatalf("repeated backup label = %v, want ErrDuplicateBackup", err)
	}
	backupBlob(t, store, "cred1", "v2")
	if _, err := store.BackupBlob("cred1", "v3"); !errors.Is(err, impl.ErrBackupLimit) {
		t.Fatalf("BackupBlob past the backup cap = %v, want ErrBackupLimit", err)
	}
	if _, err := store.DropBackup("cred1", "v9"); !errors.Is(err, impl.ErrUnknownBackup) {
		t.Fatalf("DropBackup with an unknown label = %v, want ErrUnknownBackup", err)
	}
	dropped, err := store.DropBackup("cred1", "v1")
	if err != nil {
		t.Fatalf("DropBackup: %v", err)
	}
	if dropped != (impl.DropReceipt{Credential: "cred1", Label: "v1", Released: 8, Backups: 1, Used: 16, Revision: 6}) {
		t.Fatalf("DropBackup = %+v, want eight bytes released at revision 6", dropped)
	}
	if _, err := store.RestoreBackup("cred1", "v9"); !errors.Is(err, impl.ErrUnknownBackup) {
		t.Fatalf("RestoreBackup with an unknown label = %v, want ErrUnknownBackup", err)
	}
	if _, err := store.RestoreBackup("ghost", "v2"); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("RestoreBackup for an unknown credential = %v, want ErrUnknownCredential", err)
	}
	backupBlob(t, store, "cred1", "v3")
	wantBackupLabels(t, "Backups(cred1)", store.Backups("cred1"), []string{"v2", "v3"})
	if got := store.Stats().BackupDrops; got != 1 {
		t.Fatalf("Stats().BackupDrops = %d, want 1", got)
	}
	if got := store.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCredentialQuota(t *testing.T) {
	cfg := testBlobConfig()
	cfg.MaxCredentials = 3
	store := impl.NewLargeBlobStore(cfg)
	registerCredential(t, store, "cred1")
	registerCredential(t, store, "cred2")
	registerCredential(t, store, "cred3")
	if _, err := store.RegisterCredential("cred4"); !errors.Is(err, impl.ErrCredentialLimit) {
		t.Fatalf("RegisterCredential past the credential cap = %v, want ErrCredentialLimit", err)
	}
	wide := cfg
	wide.MaxCredentials = 4
	if err := store.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	registerCredential(t, store, "cred4")
	if got := store.CredentialCount(); got != 4 {
		t.Fatalf("CredentialCount() = %d, want 4", got)
	}
	wantLabels(t, "Credentials()", store.Credentials(), []string{"cred1", "cred2", "cred3", "cred4"})
	if got := store.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBlobByteAndTotalQuota(t *testing.T) {
	cfg := impl.Config{
		MaxCredentials: 4,
		MaxBlobBytes:   16,
		MaxTotalBytes:  24,
		MaxBackups:     2,
		MaxScan:        8,
	}
	store := impl.NewLargeBlobStore(cfg)
	registerCredential(t, store, "cred1")
	registerCredential(t, store, "cred2")
	registerCredential(t, store, "cred3")
	putBlob(t, store, "cred1", 16)
	if _, err := store.PutBlob("cred2", blobOf(16)); !errors.Is(err, impl.ErrTotalLimit) {
		t.Fatalf("PutBlob past the total budget = %v, want ErrTotalLimit", err)
	}
	putBlob(t, store, "cred2", 8)
	if _, err := store.DeleteBlob("cred1"); err != nil {
		t.Fatalf("DeleteBlob: %v", err)
	}
	putBlob(t, store, "cred3", 16)
	if got := store.Usage(); got.TotalBytes != 24 || got.PendingBytes != 0 {
		t.Fatalf("Usage() = %+v, want twenty-four bytes in use", got)
	}
	removed, err := store.DeleteCredential("cred3")
	if err != nil {
		t.Fatalf("DeleteCredential: %v", err)
	}
	if removed != (impl.RemoveReceipt{Credential: "cred3", BlobBytes: 16, Backups: 0, Pending: 16, Revision: 8}) {
		t.Fatalf("DeleteCredential = %+v, want sixteen pending bytes at revision 8", removed)
	}
	if got := store.PendingBytes(); got != 16 {
		t.Fatalf("PendingBytes() = %d, want the removed bytes retained", got)
	}
	if _, err := store.PutBlob("cred1", blobOf(8)); !errors.Is(err, impl.ErrTotalLimit) {
		t.Fatalf("PutBlob while removed bytes are pending = %v, want ErrTotalLimit", err)
	}
	report, err := store.Reclaim()
	if err != nil {
		t.Fatalf("Reclaim: %v", err)
	}
	if report.Reclaimed != 16 || report.Credentials != 1 || report.Remaining != 0 {
		t.Fatalf("Reclaim = %+v, want the pending entry released", report)
	}
	if report.Scanned < 1 || report.Scanned > cfg.MaxScan {
		t.Fatalf("Reclaim scanned %d entries, want between 1 and %d", report.Scanned, cfg.MaxScan)
	}
	if got := store.LastReclaim(); got != report {
		t.Fatalf("LastReclaim() = %+v, want %+v", got, report)
	}
	if got := store.PendingBytes(); got != 0 {
		t.Fatalf("PendingBytes() after the reclaim = %d, want 0", got)
	}
	putBlob(t, store, "cred1", 8)
	if got := store.Usage(); got.LiveBytes != 16 || got.TotalBytes != 16 {
		t.Fatalf("Usage() = %+v, want the reclaimed space reusable", got)
	}
	if got := store.Stats().Reclaims; got != 1 {
		t.Fatalf("Stats().Reclaims = %d, want 1", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsBlobs(t *testing.T) {
	source := newBlobStore(t)
	registerCredential(t, source, "cred1")
	putBlob(t, source, "cred1", 8)
	backupBlob(t, source, "cred1", "v1")
	registerCredential(t, source, "cred2")
	putBlob(t, source, "cred2", 16)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewLargeBlobStore(impl.Config{
		MaxCredentials: 8,
		MaxBlobBytes:   64,
		MaxTotalBytes:  256,
		MaxBackups:     3,
		MaxScan:        16,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testBlobConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != source.Generation()+1 {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation()+1)
	}
	wantLabels(t, "Credentials()", fresh.Credentials(), []string{"cred1", "cred2"})
	if size, ok := fresh.BlobSize("cred1"); !ok || size != 8 {
		t.Fatalf("BlobSize(cred1) after restore = %d/%v, want 8", size, ok)
	}
	if size, ok := fresh.BlobSize("cred2"); !ok || size != 16 {
		t.Fatalf("BlobSize(cred2) after restore = %d/%v, want 16", size, ok)
	}
	if view, ok := fresh.GetBlob("cred2"); !ok || view.Payload != blobOf(16) {
		t.Fatalf("GetBlob(cred2) after restore = %+v/%v, want the stored payload", view, ok)
	}
	wantBackupLabels(t, "Backups(cred1)", fresh.Backups("cred1"), []string{"v1"})
	if got := fresh.Usage(); got.LiveBytes != 24 || got.BackupBytes != 8 || got.TotalBytes != 32 || got.Limit != testBlobConfig().MaxTotalBytes {
		t.Fatalf("Usage() after restore = %+v, want the snapshot ledger", got)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-blob-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.CredentialCount(); got != 2 {
			t.Fatalf("CredentialCount() after rejected payload %d = %d, want 2", i, got)
		}
		if size, ok := fresh.BlobSize("cred2"); !ok || size != 16 {
			t.Fatalf("BlobSize(cred2) after rejected payload %d = %d/%v, want 16", i, size, ok)
		}
	}
	replaceBlob(t, fresh, "cred1", 16)
	if _, err := fresh.DeleteBlob("cred2"); err != nil {
		t.Fatalf("DeleteBlob after restore: %v", err)
	}
	putBlob(t, fresh, "cred2", 8)
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoredStoreContinuesLifecycle(t *testing.T) {
	source := newBlobStore(t)
	registerCredential(t, source, "cred1")
	putBlob(t, source, "cred1", 8)
	backupBlob(t, source, "cred1", "v1")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newBlobStore(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	registerCredential(t, fresh, "cred2")
	putBlob(t, fresh, "cred2", 16)
	replaceBlob(t, fresh, "cred1", 16)
	backupBlob(t, fresh, "cred1", "v2")
	if _, err := fresh.DeleteBlob("cred1"); err != nil {
		t.Fatalf("DeleteBlob: %v", err)
	}
	removed, err := fresh.DeleteCredential("cred1")
	if err != nil {
		t.Fatalf("DeleteCredential: %v", err)
	}
	if removed.Pending != 24 || removed.Backups != 2 {
		t.Fatalf("DeleteCredential = %+v, want the two backups pending", removed)
	}
	removed, err = fresh.DeleteCredential("cred2")
	if err != nil {
		t.Fatalf("DeleteCredential: %v", err)
	}
	if removed.Pending != 40 {
		t.Fatalf("DeleteCredential = %+v, want forty pending bytes", removed)
	}
	report, err := fresh.Reclaim()
	if err != nil {
		t.Fatalf("Reclaim: %v", err)
	}
	if report.Reclaimed != 40 || report.Credentials != 2 || report.Remaining != 0 {
		t.Fatalf("Reclaim = %+v, want both removals released", report)
	}
	if got := fresh.CredentialCount(); got != 0 {
		t.Fatalf("CredentialCount() = %d, want 0", got)
	}
	if got := fresh.Usage(); got.TotalBytes != 0 || got.PendingBytes != 0 || got.BackupBytes != 0 {
		t.Fatalf("Usage() = %+v, want an empty ledger", got)
	}
	registerCredential(t, fresh, "cred3")
	putBlob(t, fresh, "cred3", 32)
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelPutsOnDistinctCredentials(t *testing.T) {
	store := newBlobStore(t)
	credentials := []string{"cred1", "cred2", "cred3", "cred4"}
	for _, credential := range credentials {
		registerCredential(t, store, credential)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(credentials))
	for _, credential := range credentials {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := store.PutBlob(name, blobOf(8)); err != nil {
				failures <- err
			}
		}(credential)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("PutBlob: %v", err)
	}
	for _, credential := range credentials {
		if size, ok := store.BlobSize(credential); !ok || size != 8 {
			t.Fatalf("BlobSize(%s) = %d/%v, want eight bytes", credential, size, ok)
		}
	}
	if got := store.Usage(); got.Blobs != 4 || got.LiveBytes != 32 || got.TotalBytes != 32 {
		t.Fatalf("Usage() = %+v, want four parallel blobs", got)
	}
	stats := store.Stats()
	if stats.Puts != 4 || stats.Rejected != 0 || stats.Credentials != 4 || stats.Bytes != 32 {
		t.Fatalf("Stats() = %+v, want four puts over distinct credentials", stats)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
