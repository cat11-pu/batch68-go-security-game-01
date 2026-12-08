package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch68-go-safety-auth-12"
)

var ctapNow = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

func newCredentialManager(t *testing.T, cfg impl.Ctap2Config) *impl.Ctap2CredentialManagement {
	t.Helper()
	if cfg.AuthenticatorID == "" {
		cfg.AuthenticatorID = "auth-1"
	}
	if cfg.MaxCredentials == 0 {
		cfg.MaxCredentials = 4
	}
	if cfg.PageSize == 0 {
		cfg.PageSize = 2
	}
	if cfg.TokenTTL == 0 {
		cfg.TokenTTL = 5 * time.Minute
	}
	if cfg.MaxTokenFailures == 0 {
		cfg.MaxTokenFailures = 5
	}
	gate, err := impl.NewCtap2CredentialManagement(cfg)
	if err != nil {
		t.Fatalf("NewCtap2CredentialManagement failed: %v", err)
	}
	gate.SetNow(ctapNow)
	return gate
}

func issueCredentialToken(t *testing.T, gate *impl.Ctap2CredentialManagement) impl.AuthToken {
	t.Helper()
	token, err := gate.IssueToken(impl.TokenRequest{
		AuthenticatorID: "auth-1",
		Permissions:     []string{impl.PermissionCredentialManagement},
		UserVerified:    true,
	})
	if err != nil {
		t.Fatalf("IssueToken failed: %v", err)
	}
	return token
}

func provisionCredential(t *testing.T, gate *impl.Ctap2CredentialManagement, id, user string) {
	t.Helper()
	if err := gate.ProvisionCredential(impl.CredentialEntry{
		AuthenticatorID: "auth-1",
		RPIDHash:        "rp-" + id,
		UserHandle:      user,
		CredentialID:    id,
	}); err != nil {
		t.Fatalf("ProvisionCredential(%q) failed: %v", id, err)
	}
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	configs := []impl.Ctap2Config{
		{AuthenticatorID: "", UserVerificationSet: true, MaxCredentials: 4, PageSize: 2, TokenTTL: time.Minute, MaxTokenFailures: 3},
		{AuthenticatorID: "auth-1", UserVerificationSet: true, MaxCredentials: 0, PageSize: 2, TokenTTL: time.Minute, MaxTokenFailures: 3},
		{AuthenticatorID: "auth-1", UserVerificationSet: true, MaxCredentials: 4, PageSize: 0, TokenTTL: time.Minute, MaxTokenFailures: 3},
		{AuthenticatorID: "auth-1", UserVerificationSet: true, MaxCredentials: 4, PageSize: 2, TokenTTL: 0, MaxTokenFailures: 3},
		{AuthenticatorID: "auth-1", UserVerificationSet: true, MaxCredentials: 4, PageSize: 2, TokenTTL: time.Minute, MaxTokenFailures: 0},
	}
	for index, cfg := range configs {
		if _, err := impl.NewCtap2CredentialManagement(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config case %d error = %v, want ErrInvalidConfig", index, err)
		}
	}
}

func TestIssueTokenRecordsPermissionsAndExpiry(t *testing.T) {
	gate := newCredentialManager(t, impl.Ctap2Config{})
	token, err := gate.IssueToken(impl.TokenRequest{
		AuthenticatorID: "auth-1",
		Permissions:     []string{impl.PermissionCredentialManagement},
		UserVerified:    true,
	})
	if err != nil {
		t.Fatalf("IssueToken failed: %v", err)
	}
	if token.Value == "" {
		t.Fatal("token value is empty")
	}
	if token.AuthenticatorID != "auth-1" {
		t.Fatalf("token authenticator = %q, want auth-1", token.AuthenticatorID)
	}
	if len(token.Permissions) != 1 || token.Permissions[0] != impl.PermissionCredentialManagement {
		t.Fatalf("token permissions = %v, want credential management", token.Permissions)
	}
	if !token.UserVerified {
		t.Fatal("token does not record user verification")
	}
	if !token.ExpiresAt.Equal(ctapNow.Add(5 * time.Minute)) {
		t.Fatalf("token expiry = %v, want %v", token.ExpiresAt, ctapNow.Add(5*time.Minute))
	}
	if token.Revoked {
		t.Fatal("fresh token is marked revoked")
	}
	if stats := gate.Stats(); stats.TokensIssued != 1 {
		t.Fatalf("issued counter = %d, want 1", stats.TokensIssued)
	}
}

func TestCommandsRejectWhenUserVerificationNotConfigured(t *testing.T) {
	gate := newCredentialManager(t, impl.Ctap2Config{UserVerificationSet: false})
	if _, err := gate.IssueToken(impl.TokenRequest{
		AuthenticatorID: "auth-1",
		Permissions:     []string{impl.PermissionCredentialManagement},
		UserVerified:    true,
	}); !errors.Is(err, impl.ErrUVNotConfigured) {
		t.Fatalf("issue token error = %v, want ErrUVNotConfigured", err)
	}
	if _, err := gate.ReadMetadata(impl.AuthToken{Value: "token-1", AuthenticatorID: "auth-1"}); !errors.Is(err, impl.ErrUVNotConfigured) {
		t.Fatalf("read metadata error = %v, want ErrUVNotConfigured", err)
	}
}

func TestReadMetadataReportsCounts(t *testing.T) {
	gate := newCredentialManager(t, impl.Ctap2Config{})
	token := issueCredentialToken(t, gate)
	provisionCredential(t, gate, "cred-1", "user-1")
	provisionCredential(t, gate, "cred-2", "user-2")
	provisionCredential(t, gate, "cred-3", "user-3")
	metadata, err := gate.ReadMetadata(token)
	if err != nil {
		t.Fatalf("ReadMetadata failed: %v", err)
	}
	if metadata.ExistingCount != 3 {
		t.Fatalf("existing count = %d, want 3", metadata.ExistingCount)
	}
	if metadata.RemainingCapacity != 1 {
		t.Fatalf("remaining capacity = %d, want 1", metadata.RemainingCapacity)
	}
	if stats := gate.Stats(); stats.MetadataReads != 1 {
		t.Fatalf("metadata reads = %d, want 1", stats.MetadataReads)
	}
}

func TestProvisionCredentialEnforcesCapacity(t *testing.T) {
	gate := newCredentialManager(t, impl.Ctap2Config{MaxCredentials: 2})
	provisionCredential(t, gate, "cred-1", "user-1")
	provisionCredential(t, gate, "cred-2", "user-2")
	if err := gate.ProvisionCredential(impl.CredentialEntry{
		AuthenticatorID: "auth-1",
		RPIDHash:        "rp-cred-3",
		UserHandle:      "user-3",
		CredentialID:    "cred-3",
	}); !errors.Is(err, impl.ErrCredentialLimit) {
		t.Fatalf("over capacity error = %v, want ErrCredentialLimit", err)
	}
	if err := gate.ProvisionCredential(impl.CredentialEntry{
		AuthenticatorID: "auth-1",
		RPIDHash:        "rp-cred-1",
		UserHandle:      "other",
		CredentialID:    "cred-1",
	}); !errors.Is(err, impl.ErrDuplicateCredential) {
		t.Fatalf("duplicate credential error = %v, want ErrDuplicateCredential", err)
	}
	if err := gate.ProvisionCredential(impl.CredentialEntry{
		AuthenticatorID: "auth-2",
		RPIDHash:        "rp-cred-9",
		UserHandle:      "user-9",
		CredentialID:    "cred-9",
	}); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("foreign credential error = %v, want ErrInvalidCredential", err)
	}
}

func TestBeginEnumerationReportsTotal(t *testing.T) {
	gate := newCredentialManager(t, impl.Ctap2Config{})
	token := issueCredentialToken(t, gate)
	provisionCredential(t, gate, "cred-1", "user-1")
	provisionCredential(t, gate, "cred-2", "user-2")
	provisionCredential(t, gate, "cred-3", "user-3")
	cursor, err := gate.BeginEnumeration(token)
	if err != nil {
		t.Fatalf("BeginEnumeration failed: %v", err)
	}
	if cursor.Value == "" {
		t.Fatal("cursor value is empty")
	}
	if cursor.Total != 3 {
		t.Fatalf("cursor total = %d, want 3", cursor.Total)
	}
	if cursor.Generation != 0 {
		t.Fatalf("cursor generation = %d, want 0", cursor.Generation)
	}
	if stats := gate.Stats(); stats.Enumerations != 1 {
		t.Fatalf("enumeration counter = %d, want 1", stats.Enumerations)
	}
}

func TestEnumeratePagesInCreationOrder(t *testing.T) {
	gate := newCredentialManager(t, impl.Ctap2Config{})
	token := issueCredentialToken(t, gate)
	for _, id := range []string{"cred-1", "cred-2", "cred-3", "cred-4", "cred-5"} {
		provisionCredential(t, gate, id, "user-"+id)
	}
	cursor, err := gate.BeginEnumeration(token)
	if err != nil {
		t.Fatalf("BeginEnumeration failed: %v", err)
	}
	var collected []string
	current := cursor.Value
	for pageIndex := 0; pageIndex < 3; pageIndex += 1 {
		page, err := gate.EnumeratePage(token, current)
		if err != nil {
			t.Fatalf("page %d failed: %v", pageIndex, err)
		}
		if page.Total != 5 {
			t.Fatalf("page %d total = %d, want 5", pageIndex, page.Total)
		}
		for _, entry := range page.Entries {
			collected = append(collected, entry.CredentialID)
		}
		current = page.NextCursor
	}
	if len(collected) != 5 {
		t.Fatalf("collected %d entries, want 5", len(collected))
	}
	for index, id := range []string{"cred-1", "cred-2", "cred-3", "cred-4", "cred-5"} {
		if collected[index] != id {
			t.Fatalf("entry %d = %q, want %q", index, collected[index], id)
		}
	}
}

func TestDeleteCredentialUpdatesMetadata(t *testing.T) {
	gate := newCredentialManager(t, impl.Ctap2Config{})
	token := issueCredentialToken(t, gate)
	provisionCredential(t, gate, "cred-1", "user-1")
	provisionCredential(t, gate, "cred-2", "user-2")
	metadata, err := gate.DeleteCredential(token, "cred-1")
	if err != nil {
		t.Fatalf("DeleteCredential failed: %v", err)
	}
	if metadata.ExistingCount != 1 {
		t.Fatalf("metadata after delete = %+v, want 1 existing", metadata)
	}
	if _, ok := gate.Entry("cred-1"); ok {
		t.Fatal("deleted credential still present")
	}
	if _, ok := gate.Entry("cred-2"); !ok {
		t.Fatal("second credential lost after delete")
	}
	if stats := gate.Stats(); stats.Deletions != 1 {
		t.Fatalf("deletion counter = %d, want 1", stats.Deletions)
	}
}

func TestDeleteUnknownCredentialRejected(t *testing.T) {
	gate := newCredentialManager(t, impl.Ctap2Config{})
	token := issueCredentialToken(t, gate)
	provisionCredential(t, gate, "cred-1", "user-1")
	if _, err := gate.DeleteCredential(token, "cred-missing"); !errors.Is(err, impl.ErrNoCredentials) {
		t.Fatalf("unknown credential error = %v, want ErrNoCredentials", err)
	}
	metadata, err := gate.ReadMetadata(token)
	if err != nil {
		t.Fatalf("ReadMetadata failed: %v", err)
	}
	if metadata.ExistingCount != 1 || metadata.RemainingCapacity != 3 {
		t.Fatalf("metadata after rejected delete = %+v, want unchanged", metadata)
	}
	if stats := gate.Stats(); stats.Deletions != 0 {
		t.Fatalf("deletion counter = %d, want 0", stats.Deletions)
	}
}

func TestUpdateUserInfoChangesHandle(t *testing.T) {
	gate := newCredentialManager(t, impl.Ctap2Config{})
	token := issueCredentialToken(t, gate)
	provisionCredential(t, gate, "cred-1", "user-old")
	updated, err := gate.UpdateUserInfo(token, "cred-1", "user-new")
	if err != nil {
		t.Fatalf("UpdateUserInfo failed: %v", err)
	}
	if updated.UserHandle != "user-new" {
		t.Fatalf("updated handle = %q, want user-new", updated.UserHandle)
	}
	stored, ok := gate.Entry("cred-1")
	if !ok || stored.UserHandle != "user-new" {
		t.Fatalf("stored credential = %+v/%v, want user-new", stored, ok)
	}
	if stats := gate.Stats(); stats.Updates != 1 {
		t.Fatalf("update counter = %d, want 1", stats.Updates)
	}
}

func TestExpiredTokenRejected(t *testing.T) {
	gate := newCredentialManager(t, impl.Ctap2Config{})
	token := issueCredentialToken(t, gate)
	gate.SetNow(ctapNow.Add(6 * time.Minute))
	if _, err := gate.ReadMetadata(token); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("expired token error = %v, want ErrTokenExpired", err)
	}
}

func TestTokenForOtherAuthenticatorRejected(t *testing.T) {
	gate := newCredentialManager(t, impl.Ctap2Config{})
	other, err := gate.IssueToken(impl.TokenRequest{
		AuthenticatorID: "auth-2",
		Permissions:     []string{impl.PermissionCredentialManagement},
		UserVerified:    true,
	})
	if err != nil {
		t.Fatalf("IssueToken for auth-2 failed: %v", err)
	}
	if _, err := gate.ReadMetadata(other); !errors.Is(err, impl.ErrTokenScope) {
		t.Fatalf("other authenticator token error = %v, want ErrTokenScope", err)
	}
}

func TestSnapshotRestorePreservesCredentialsAndMetadata(t *testing.T) {
	gate := newCredentialManager(t, impl.Ctap2Config{})
	token := issueCredentialToken(t, gate)
	provisionCredential(t, gate, "cred-1", "user-1")
	provisionCredential(t, gate, "cred-2", "user-2")
	provisionCredential(t, gate, "cred-3", "user-3")
	if _, err := gate.DeleteCredential(token, "cred-2"); err != nil {
		t.Fatalf("DeleteCredential failed: %v", err)
	}
	cursor, err := gate.BeginEnumeration(token)
	if err != nil {
		t.Fatalf("BeginEnumeration failed: %v", err)
	}
	data, err := gate.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCredentialManager(t, impl.Ctap2Config{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	metadata, err := restored.ReadMetadata(token)
	if err != nil {
		t.Fatalf("ReadMetadata after restore failed: %v", err)
	}
	if metadata.ExistingCount != 2 {
		t.Fatalf("restored metadata = %+v, want 2 existing", metadata)
	}
	if _, ok := restored.Entry("cred-2"); ok {
		t.Fatal("deleted credential restored as present")
	}
	if _, ok := restored.Entry("cred-1"); !ok {
		t.Fatal("credential missing after restore")
	}
	if _, err := restored.EnumeratePage(token, cursor.Value); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("cursor after restore error = %v, want ErrGenerationStale", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	gate := newCredentialManager(t, impl.Ctap2Config{})
	token := issueCredentialToken(t, gate)
	provisionCredential(t, gate, "cred-1", "user-1")
	if err := gate.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := gate.Entry("cred-1"); !ok {
		t.Fatal("credential lost after malformed restore")
	}
	metadata, err := gate.ReadMetadata(token)
	if err != nil {
		t.Fatalf("ReadMetadata after malformed restore failed: %v", err)
	}
	if metadata.ExistingCount != 1 {
		t.Fatalf("existing count after malformed restore = %d, want 1", metadata.ExistingCount)
	}
}

func TestConcurrentDeleteSingleWinner(t *testing.T) {
	gate := newCredentialManager(t, impl.Ctap2Config{})
	token := issueCredentialToken(t, gate)
	provisionCredential(t, gate, "cred-1", "user-1")
	const workers = 10
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i += 1 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := gate.DeleteCredential(token, "cred-1")
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	deleted, missing := 0, 0
	for err := range results {
		switch {
		case err == nil:
			deleted += 1
		case errors.Is(err, impl.ErrNoCredentials):
			missing += 1
		default:
			t.Fatalf("concurrent delete error = %v, want nil or ErrNoCredentials", err)
		}
	}
	if deleted != 1 || missing != workers-1 {
		t.Fatalf("concurrent deletes = %d success and %d missing, want 1 and %d", deleted, missing, workers-1)
	}
	if stats := gate.Stats(); stats.Deletions != 1 {
		t.Fatalf("deletion counter = %d, want 1", stats.Deletions)
	}
}
