package task

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch68-go-safety-auth-05"
)

const acceptanceProxyOID74371 = "2.16.840.1.113730.3.4.18"

func acceptanceConfig74371() impl.ProxyConfig {
	return impl.ProxyConfig{
		MaxControlsPerRequest: 1,
		MaxTargetDNLength:     64,
		MaxNestedOperations:   4,
	}
}

func acceptanceControl74371(targetDN string) []impl.Control {
	return []impl.Control{{Type: acceptanceProxyOID74371, Critical: true, Value: targetDN}}
}

func acceptanceOperation74371(opID, operationType string, controls []impl.Control) impl.Operation {
	return impl.Operation{OpID: opID, Type: operationType, Controls: controls}
}

func acceptanceMustRegister74371(t testing.TB, server *impl.LdapProxiedAuthorization, dn string, canProxy []string, delegated bool) {
	t.Helper()
	if err := server.RegisterIdentity(dn, canProxy, delegated); err != nil {
		t.Fatalf("RegisterIdentity(%s) failed: %v", dn, err)
	}
}

func acceptanceMatrixServer74371(t *testing.T) *impl.LdapProxiedAuthorization {
	t.Helper()
	server := impl.NewLdapProxiedAuthorization(acceptanceConfig74371())
	acceptanceMustRegister74371(t, server, "cn=svc", []string{"cn=alice", "cn=bob", "cn=carol"}, false)
	acceptanceMustRegister74371(t, server, "cn=alice", []string{"cn=bob"}, true)
	acceptanceMustRegister74371(t, server, "cn=bob", nil, false)
	acceptanceMustRegister74371(t, server, "cn=carol", nil, false)
	acceptanceMustRegister74371(t, server, "cn=dave", nil, false)
	acceptanceMustRegister74371(t, server, "cn=plain", nil, false)
	acceptanceMustRegister74371(t, server, "cn=chain-parent", []string{"cn=chain-child"}, true)
	acceptanceMustRegister74371(t, server, "cn=chain-child", nil, false)
	if _, err := server.Bind("cn=svc", "secret:cn=svc"); err != nil {
		t.Fatalf("Bind(cn=svc) failed: %v", err)
	}
	return server
}

func TestAcceptance8RejectionMatrix74371(t *testing.T) {
	type matrixCase struct {
		name    string
		prepare func(*testing.T, *impl.LdapProxiedAuthorization)
		op      impl.Operation
		want    error
	}

	cases := []matrixCase{
		{
			name: "unauthorized_registered_target",
			op:   acceptanceOperation74371("accept-01", "search", acceptanceControl74371("cn=dave")),
			want: impl.ErrProxyDenied,
		},
		{
			name: "unauthorized_plain_binder",
			prepare: func(t *testing.T, server *impl.LdapProxiedAuthorization) {
				if _, err := server.Bind("cn=plain", "secret:cn=plain"); err != nil {
					t.Fatalf("Bind(plain) failed: %v", err)
				}
			},
			op:   acceptanceOperation74371("accept-02", "search", acceptanceControl74371("cn=bob")),
			want: impl.ErrProxyDenied,
		},
		{
			name: "target_disabled",
			prepare: func(t *testing.T, server *impl.LdapProxiedAuthorization) {
				acceptanceMustRegister74371(t, server, "cn=target-disabled", nil, false)
				if err := server.DisableIdentity("cn=target-disabled"); err != nil {
					t.Fatalf("DisableIdentity failed: %v", err)
				}
			},
			op:   acceptanceOperation74371("accept-03", "search", acceptanceControl74371("cn=target-disabled")),
			want: impl.ErrIdentityDisabled,
		},
		{
			name: "target_deleted",
			prepare: func(t *testing.T, server *impl.LdapProxiedAuthorization) {
				acceptanceMustRegister74371(t, server, "cn=target-deleted", nil, false)
				if err := server.DeleteIdentity("cn=target-deleted"); err != nil {
					t.Fatalf("DeleteIdentity failed: %v", err)
				}
			},
			op:   acceptanceOperation74371("accept-04", "search", acceptanceControl74371("cn=target-deleted")),
			want: impl.ErrIdentityUnknown,
		},
		{
			name: "chain_delegated_parent",
			prepare: func(t *testing.T, server *impl.LdapProxiedAuthorization) {
				if _, err := server.Bind("cn=chain-parent", "secret:cn=chain-parent"); err != nil {
					t.Fatalf("Bind(chain-parent) failed: %v", err)
				}
			},
			op:   acceptanceOperation74371("accept-05", "search", acceptanceControl74371("cn=chain-child")),
			want: impl.ErrProxyChain,
		},
		{
			name: "chain_delegated_proxy_target",
			prepare: func(t *testing.T, server *impl.LdapProxiedAuthorization) {
				if _, err := server.Bind("cn=alice", "secret:cn=alice"); err != nil {
					t.Fatalf("Bind(alice) failed: %v", err)
				}
			},
			op:   acceptanceOperation74371("accept-06", "search", acceptanceControl74371("cn=bob")),
			want: impl.ErrProxyChain,
		},
		{
			name: "bind_operation_authorized_control",
			op:   acceptanceOperation74371("accept-07", "bind", acceptanceControl74371("cn=alice")),
			want: impl.ErrOperationNotAllowed,
		},
		{
			name: "bind_operation_disabled_target_control",
			prepare: func(t *testing.T, server *impl.LdapProxiedAuthorization) {
				acceptanceMustRegister74371(t, server, "cn=bind-disabled", nil, false)
				if err := server.DisableIdentity("cn=bind-disabled"); err != nil {
					t.Fatalf("DisableIdentity failed: %v", err)
				}
			},
			op:   acceptanceOperation74371("accept-08", "BIND", acceptanceControl74371("cn=bind-disabled")),
			want: impl.ErrOperationNotAllowed,
		},
	}

	rejected := 0
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := acceptanceMatrixServer74371(t)
			if tc.prepare != nil {
				tc.prepare(t, server)
			}

			beforeResolutions := server.ControlResolutionCount()
			beforeSnapshots := server.IdentitySnapshotCount()
			context, err := server.Begin(tc.op)
			if err == nil {
				t.Fatalf("Begin accepted %+v; want rejection", context)
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("Begin error = %v; want %v", err, tc.want)
			}
			if context != (impl.IdentityContext{}) {
				t.Fatalf("rejected Begin returned context %+v", context)
			}
			if got := server.ControlResolutionCount() - beforeResolutions; got != 1 {
				t.Fatalf("control resolutions per rejected operation = %d; want 1", got)
			}
			if got := server.IdentitySnapshotCount() - beforeSnapshots; got != 0 {
				t.Fatalf("snapshots for rejected operation = %d; want 0", got)
			}
			if stats := server.Stats(); stats.Denied != 1 || stats.Operations != 0 || stats.Proxied != 0 {
				t.Fatalf("stats after rejection = %+v; want denied=1 operations=0 proxied=0", stats)
			}
			if _, err := server.Commit(tc.op.OpID); !errors.Is(err, impl.ErrOperationUnknown) {
				t.Fatalf("Commit after rejected Begin error = %v; want ErrOperationUnknown", err)
			}
			rejected++
		})
	}

	if rejected != 8 {
		t.Fatalf("rejected matrix cases = %d; want 8", rejected)
	}
}

func TestAcceptanceSingleSnapshotAndNoStickyProxy74371(t *testing.T) {
	server := acceptanceMatrixServer74371(t)

	beforeResolutions := server.ControlResolutionCount()
	beforeSnapshots := server.IdentitySnapshotCount()
	proxyContext, err := server.Begin(acceptanceOperation74371("snapshot-proxy", "search", acceptanceControl74371("cn=alice")))
	if err != nil {
		t.Fatalf("proxy Begin failed: %v", err)
	}
	if proxyContext.BindDN != "cn=svc" || proxyContext.TargetDN != "cn=alice" || !proxyContext.Active || proxyContext.Generation != 1 {
		t.Fatalf("proxy context = %+v", proxyContext)
	}
	if got := server.ControlResolutionCount() - beforeResolutions; got != 1 {
		t.Fatalf("proxy resolutions = %d; want 1", got)
	}
	if got := server.IdentitySnapshotCount() - beforeSnapshots; got != 1 {
		t.Fatalf("proxy snapshots = %d; want 1", got)
	}
	if server.ActiveProxyCount() != 1 {
		t.Fatalf("active proxy snapshots before commit = %d; want 1", server.ActiveProxyCount())
	}

	result, err := server.Commit("snapshot-proxy")
	if err != nil {
		t.Fatalf("proxy Commit failed: %v", err)
	}
	if !result.Executed || result.EffectiveDN != "cn=alice" || result.Reason != "executed" {
		t.Fatalf("proxy result = %+v", result)
	}
	if server.ActiveProxyCount() != 0 {
		t.Fatalf("active proxy snapshots after commit = %d; want 0", server.ActiveProxyCount())
	}
	afterCommit, err := server.ActiveIdentity("snapshot-proxy")
	if err != nil {
		t.Fatalf("ActiveIdentity after commit failed: %v", err)
	}
	if afterCommit.Active || afterCommit.TargetDN != "cn=alice" {
		t.Fatalf("post-commit context = %+v; want inactive audit context retaining target", afterCommit)
	}

	normalContext, err := server.Begin(acceptanceOperation74371("snapshot-normal-after-proxy", "search", nil))
	if err != nil {
		t.Fatalf("normal Begin after proxy failed: %v", err)
	}
	if normalContext.BindDN != "cn=svc" || normalContext.TargetDN != "" || !normalContext.Active {
		t.Fatalf("sticky proxy leaked into normal context: %+v", normalContext)
	}
	normalResult, err := server.Commit("snapshot-normal-after-proxy")
	if err != nil {
		t.Fatalf("normal Commit failed: %v", err)
	}
	if !normalResult.Executed || normalResult.EffectiveDN != "cn=svc" {
		t.Fatalf("normal result = %+v; want execution as cn=svc", normalResult)
	}

	stats := server.Stats()
	if stats.Binds != 1 || stats.Operations != 2 || stats.Proxied != 1 || stats.Denied != 0 {
		t.Fatalf("stats = %+v; want binds=1 operations=2 proxied=1 denied=0", stats)
	}
	if server.ActiveProxyCount() != 0 {
		t.Fatalf("final active proxy count = %d; want 0", server.ActiveProxyCount())
	}
}

func TestAcceptanceCommitGenerationRevalidation74371(t *testing.T) {
	server := acceptanceMatrixServer74371(t)

	if _, err := server.Begin(acceptanceOperation74371("stale-disable", "search", acceptanceControl74371("cn=alice"))); err != nil {
		t.Fatalf("Begin before disable failed: %v", err)
	}
	if err := server.DisableIdentity("cn=alice"); err != nil {
		t.Fatalf("DisableIdentity(alice) failed: %v", err)
	}
	if result, err := server.Commit("stale-disable"); !errors.Is(err, impl.ErrIdentityDisabled) || result.Executed {
		t.Fatalf("disabled commit result=%+v err=%v; want ErrIdentityDisabled and no execution", result, err)
	}

	if _, err := server.Begin(acceptanceOperation74371("stale-delete", "search", acceptanceControl74371("cn=bob"))); err != nil {
		t.Fatalf("Begin before delete failed: %v", err)
	}
	if err := server.DeleteIdentity("cn=bob"); err != nil {
		t.Fatalf("DeleteIdentity(bob) failed: %v", err)
	}
	if result, err := server.Commit("stale-delete"); !errors.Is(err, impl.ErrIdentityUnknown) || result.Executed {
		t.Fatalf("deleted commit result=%+v err=%v; want ErrIdentityUnknown and no execution", result, err)
	}

	if _, err := server.Begin(acceptanceOperation74371("stale-revoke", "search", acceptanceControl74371("cn=carol"))); err != nil {
		t.Fatalf("Begin before revoke failed: %v", err)
	}
	if err := server.RevokeProxy("cn=svc", "cn=carol"); err != nil {
		t.Fatalf("RevokeProxy failed: %v", err)
	}
	if result, err := server.Commit("stale-revoke"); !errors.Is(err, impl.ErrProxyDenied) || result.Executed {
		t.Fatalf("revoked commit result=%+v err=%v; want ErrProxyDenied and no execution", result, err)
	}

	normalContext, err := server.Begin(acceptanceOperation74371("normal-after-mutations", "search", nil))
	if err != nil {
		t.Fatalf("normal Begin after mutations failed: %v", err)
	}
	if normalContext.BindDN != "cn=svc" || normalContext.TargetDN != "" || !normalContext.Active {
		t.Fatalf("normal context after mutations = %+v; want cn=svc binding", normalContext)
	}
	committed, err := server.Commit("normal-after-mutations")
	if err != nil || !committed.Executed || committed.EffectiveDN != "cn=svc" {
		t.Fatalf("normal operation after mutation = %+v/%v; want cn=svc success", committed, err)
	}
	if stats := server.Stats(); stats.Operations != 1 || stats.Denied != 3 {
		t.Fatalf("stats = %+v; want one successful operation and three commit denials", stats)
	}
}

func TestAcceptanceConcurrentLifecycleStress74371(t *testing.T) {
	server := acceptanceMatrixServer74371(t)
	const workers = 32
	const iterations = 120
	total := workers * iterations
	ids := make([]string, 0, total)
	for worker := 0; worker < workers; worker++ {
		for iteration := 0; iteration < iterations; iteration++ {
			ids = append(ids, fmt.Sprintf("accept-stress-%02d-%03d", worker, iteration))
		}
	}

	var bad atomic.Int64
	var completed atomic.Int64
	goroutinesBefore := runtime.NumGoroutine()

	var readers sync.WaitGroup
	for reader := 0; reader < 8; reader++ {
		readers.Add(1)
		go func(reader int) {
			defer readers.Done()
			for round := 0; round < 3; round++ {
				for index := reader; index < len(ids); index += 8 {
					context, err := server.ActiveIdentity(ids[index])
					if errors.Is(err, impl.ErrOperationUnknown) {
						continue
					}
					if err != nil || context.OpID != ids[index] {
						bad.Add(1)
						return
					}
				}
			}
		}(reader)
	}

	var workersGroup sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		workersGroup.Add(1)
		go func(worker int) {
			defer workersGroup.Done()
			for iteration := 0; iteration < iterations; iteration++ {
				opID := fmt.Sprintf("accept-stress-%02d-%03d", worker, iteration)
				if iteration%2 == 0 {
					context, err := server.Begin(acceptanceOperation74371(opID, "search", acceptanceControl74371("cn=alice")))
					if err != nil || !context.Active || context.TargetDN != "cn=alice" {
						bad.Add(1)
						continue
					}
					result, err := server.Commit(opID)
					if err != nil || !result.Executed || result.EffectiveDN != "cn=alice" {
						bad.Add(1)
						continue
					}
				} else {
					context, err := server.Begin(acceptanceOperation74371(opID, "search", nil))
					if err != nil || !context.Active || context.BindDN != "cn=svc" || context.TargetDN != "" {
						bad.Add(1)
						continue
					}
					result, err := server.Commit(opID)
					if err != nil || !result.Executed || result.EffectiveDN != "cn=svc" {
						bad.Add(1)
						continue
					}
				}
				completed.Add(1)
			}
		}(worker)
	}

	workersGroup.Wait()
	readers.Wait()

	if bad.Load() != 0 {
		t.Fatalf("stress validation failures = %d", bad.Load())
	}
	if completed.Load() != int64(total) {
		t.Fatalf("completed operations = %d; want %d", completed.Load(), total)
	}
	stats := server.Stats()
	if stats.Operations != total || stats.Proxied != total/2 || stats.Denied != 0 || stats.Failed != 0 {
		t.Fatalf("stress stats = %+v; want operations=%d proxied=%d denied=0", stats, total, total/2)
	}
	if server.ActiveProxyCount() != 0 {
		t.Fatalf("active proxy snapshots after stress = %d; want 0", server.ActiveProxyCount())
	}
	if got := server.IdentitySnapshotCount(); got != int64(total) {
		t.Fatalf("snapshots = %d; want %d", got, total)
	}
	if got := server.ControlResolutionCount(); got != int64(total) {
		t.Fatalf("control resolutions = %d; want %d", got, total)
	}
	runtime.GC()
	if after := runtime.NumGoroutine(); after > goroutinesBefore+2 {
		t.Fatalf("goroutine count before=%d after=%d; possible leak", goroutinesBefore, after)
	}
}

func TestAcceptanceConcurrentMutationInterleaving74371(t *testing.T) {
	server := impl.NewLdapProxiedAuthorization(acceptanceConfig74371())
	const targetCount = 16
	targets := make([]string, targetCount)
	allowed := make([]string, 0, targetCount)
	for i := 0; i < targetCount; i++ {
		targets[i] = fmt.Sprintf("cn=mutation-target-%02d", i)
		allowed = append(allowed, targets[i])
		acceptanceMustRegister74371(t, server, targets[i], nil, false)
	}
	acceptanceMustRegister74371(t, server, "cn=mutation-binder", allowed, false)
	if _, err := server.Bind("cn=mutation-binder", "secret:cn=mutation-binder"); err != nil {
		t.Fatalf("Bind mutation-binder failed: %v", err)
	}

	var bad atomic.Int64
	var acceptedCommits atomic.Int64
	var rejectedOperations atomic.Int64
	var mutators sync.WaitGroup
	mutators.Add(2)
	go func() {
		defer mutators.Done()
		for _, target := range targets {
			_ = server.DisableIdentity(target)
		}
	}()
	go func() {
		defer mutators.Done()
		for _, target := range targets {
			_ = server.RevokeProxy("cn=mutation-binder", target)
		}
	}()

	var workers sync.WaitGroup
	for worker := 0; worker < 16; worker++ {
		workers.Add(1)
		go func(worker int) {
			defer workers.Done()
			for iteration := 0; iteration < 80; iteration++ {
				target := targets[(worker+iteration)%targetCount]
				opID := fmt.Sprintf("mutation-stress-%02d-%03d", worker, iteration)
				_, beginErr := server.Begin(acceptanceOperation74371(opID, "search", acceptanceControl74371(target)))
				if beginErr != nil {
					if !errors.Is(beginErr, impl.ErrIdentityDisabled) && !errors.Is(beginErr, impl.ErrProxyDenied) {
						bad.Add(1)
					} else {
						rejectedOperations.Add(1)
					}
					continue
				}
				result, commitErr := server.Commit(opID)
				if commitErr != nil {
					if !errors.Is(commitErr, impl.ErrIdentityDisabled) && !errors.Is(commitErr, impl.ErrProxyDenied) {
						bad.Add(1)
					} else {
						rejectedOperations.Add(1)
					}
					continue
				}
				if !result.Executed || result.EffectiveDN != target {
					bad.Add(1)
					continue
				}
				acceptedCommits.Add(1)
			}
		}(worker)
	}

	workers.Wait()
	mutators.Wait()

	if bad.Load() != 0 {
		t.Fatalf("mutation interleaving unexpected failures = %d", bad.Load())
	}
	if acceptedCommits.Load()+rejectedOperations.Load() != 16*80 {
		t.Fatalf("accounting accepted=%d rejected=%d; want total 1280", acceptedCommits.Load(), rejectedOperations.Load())
	}
	if server.ActiveProxyCount() != 0 {
		t.Fatalf("active proxy snapshots after mutation stress = %d; want 0", server.ActiveProxyCount())
	}
}

func BenchmarkAcceptanceProxyLifecycle74371(b *testing.B) {
	server := impl.NewLdapProxiedAuthorization(acceptanceConfig74371())
	acceptanceMustRegister74371(b, server, "cn=svc", []string{"cn=alice"}, false)
	acceptanceMustRegister74371(b, server, "cn=alice", nil, false)
	if _, err := server.Bind("cn=svc", "secret:cn=svc"); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		opID := fmt.Sprintf("bench-proxy-%d", i)
		if _, err := server.Begin(acceptanceOperation74371(opID, "search", acceptanceControl74371("cn=alice"))); err != nil {
			b.Fatal(err)
		}
		if _, err := server.Commit(opID); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAcceptanceNormalLifecycle74371(b *testing.B) {
	server := impl.NewLdapProxiedAuthorization(acceptanceConfig74371())
	acceptanceMustRegister74371(b, server, "cn=svc", nil, false)
	if _, err := server.Bind("cn=svc", "secret:cn=svc"); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		opID := fmt.Sprintf("bench-normal-%d", i)
		if _, err := server.Begin(acceptanceOperation74371(opID, "search", nil)); err != nil {
			b.Fatal(err)
		}
		if _, err := server.Commit(opID); err != nil {
			b.Fatal(err)
		}
	}
}
