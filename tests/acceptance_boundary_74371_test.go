package task

import (
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-auth-05"
)

func TestAcceptanceBoundaryInputs74371(t *testing.T) {
	server := acceptanceMatrixServer74371(t)

	if _, err := server.Begin(acceptanceOperation74371("", "search", nil)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank OpID error = %v; want ErrInvalidRequest", err)
	}

	negativeNested := acceptanceOperation74371("boundary-negative-nested", "search", nil)
	negativeNested.NestedOps = -1
	if _, err := server.Begin(negativeNested); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative NestedOps error = %v; want ErrInvalidRequest", err)
	}

	tooManyNested := acceptanceOperation74371("boundary-too-many-nested", "search", nil)
	tooManyNested.NestedOps = 5
	if _, err := server.Begin(tooManyNested); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("NestedOps=5 error = %v; want ErrBudgetExceeded", err)
	}

	overlongTarget := acceptanceControl74371(strings.Repeat("x", 80))
	if _, err := server.ParseControl(overlongTarget); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("overlong control target error = %v; want ErrBudgetExceeded", err)
	}

	whitespaceTarget := []impl.Control{{Type: acceptanceProxyOID74371, Critical: true, Value: "   "}}
	if _, err := server.ParseControl(whitespaceTarget); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("whitespace target error = %v; want ErrInvalidRequest", err)
	}

	parsed, err := server.ParseControl(nil)
	if err != nil || parsed.Present {
		t.Fatalf("ParseControl(nil) = %+v/%v; want absent control", parsed, err)
	}

	if _, err := server.Commit("boundary-missing-op"); !errors.Is(err, impl.ErrOperationUnknown) {
		t.Fatalf("Commit missing op error = %v; want ErrOperationUnknown", err)
	}
	if _, err := server.ActiveIdentity("boundary-missing-op"); !errors.Is(err, impl.ErrOperationUnknown) {
		t.Fatalf("ActiveIdentity missing op error = %v; want ErrOperationUnknown", err)
	}

	duplicateID := "boundary-duplicate-op-id"
	first, err := server.Begin(acceptanceOperation74371(duplicateID, "search", nil))
	if err != nil || !first.Active || first.BindDN != "cn=svc" || first.TargetDN != "" {
		t.Fatalf("first duplicate-ID context = %+v/%v", first, err)
	}
	if _, err := server.Begin(acceptanceOperation74371(duplicateID, "search", nil)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate Begin error = %v; want ErrInvalidRequest", err)
	}

	firstResult, err := server.Commit(duplicateID)
	if err != nil || !firstResult.Executed || firstResult.EffectiveDN != "cn=svc" {
		t.Fatalf("first Commit = %+v/%v", firstResult, err)
	}
	secondResult, err := server.Commit(duplicateID)
	if err != nil || secondResult != firstResult {
		t.Fatalf("repeat Commit = %+v/%v; want cached %+v", secondResult, err, firstResult)
	}
	if stats := server.Stats(); stats.Operations != 1 {
		t.Fatalf("Operations after repeated Commit = %d; want 1", stats.Operations)
	}
}

func TestAcceptanceConcurrentSameCommit74371(t *testing.T) {
	server := acceptanceMatrixServer74371(t)
	const opID = "boundary-concurrent-commit"
	if _, err := server.Begin(acceptanceOperation74371(opID, "search", nil)); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}

	const callers = 64
	results := make([]impl.OpResult, callers)
	commitErrors := make([]error, callers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			results[index], commitErrors[index] = server.Commit(opID)
		}(i)
	}
	close(start)
	wg.Wait()

	want := impl.OpResult{OpID: opID, EffectiveDN: "cn=svc", Executed: true, Reason: "executed"}
	for i := 0; i < callers; i++ {
		if commitErrors[i] != nil || results[i] != want {
			t.Fatalf("caller %d result=%+v err=%v; want %+v", i, results[i], commitErrors[i], want)
		}
	}
	if stats := server.Stats(); stats.Operations != 1 || stats.Failed != 0 {
		t.Fatalf("stats = %+v; want exactly one committed operation", stats)
	}
	if server.ActiveProxyCount() != 0 {
		t.Fatalf("active proxy count = %d; want 0", server.ActiveProxyCount())
	}
}

func TestAcceptanceActorMutationBeforeCommit74371(t *testing.T) {
	t.Run("disable_bound_actor", func(t *testing.T) {
		server := acceptanceMatrixServer74371(t)
		const opID = "actor-disabled-commit"
		if _, err := server.Begin(acceptanceOperation74371(opID, "search", nil)); err != nil {
			t.Fatalf("Begin failed: %v", err)
		}
		if err := server.DisableIdentity("cn=svc"); err != nil {
			t.Fatalf("DisableIdentity(cn=svc) failed: %v", err)
		}
		result, err := server.Commit(opID)
		if !errors.Is(err, impl.ErrIdentityDisabled) || result.Executed {
			t.Fatalf("commit after actor disable = %+v/%v; want ErrIdentityDisabled", result, err)
		}
		if _, err := server.Begin(acceptanceOperation74371("after-actor-disabled", "search", nil)); !errors.Is(err, impl.ErrIdentityDisabled) {
			t.Fatalf("Begin after actor disable error = %v; want ErrIdentityDisabled", err)
		}
	})

	t.Run("delete_bound_actor", func(t *testing.T) {
		server := acceptanceMatrixServer74371(t)
		const opID = "actor-deleted-commit"
		if _, err := server.Begin(acceptanceOperation74371(opID, "search", acceptanceControl74371("cn=alice"))); err != nil {
			t.Fatalf("proxy Begin failed: %v", err)
		}
		if err := server.DeleteIdentity("cn=svc"); err != nil {
			t.Fatalf("DeleteIdentity(cn=svc) failed: %v", err)
		}
		result, err := server.Commit(opID)
		if !errors.Is(err, impl.ErrIdentityUnknown) || result.Executed {
			t.Fatalf("commit after actor delete = %+v/%v; want ErrIdentityUnknown", result, err)
		}
		if server.ActiveProxyCount() != 0 {
			t.Fatalf("active proxy count after rejected commit = %d; want 0", server.ActiveProxyCount())
		}
	})
}
