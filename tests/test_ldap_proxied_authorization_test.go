package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-auth-05"
)

func newProxy() *impl.LdapProxiedAuthorization {
	return impl.NewLdapProxiedAuthorization(impl.ProxyConfig{
		MaxControlsPerRequest: 1,
		MaxTargetDNLength:     64,
		MaxNestedOperations:   4,
	})
}

func setupProxy(t *testing.T) *impl.LdapProxiedAuthorization {
	t.Helper()
	l := newProxy()
	if err := l.RegisterIdentity("cn=svc", []string{"cn=alice"}, false); err != nil {
		t.Fatalf("RegisterIdentity(cn=svc) failed: %v", err)
	}
	if err := l.RegisterIdentity("cn=alice", nil, false); err != nil {
		t.Fatalf("RegisterIdentity(cn=alice) failed: %v", err)
	}
	if _, err := l.Bind("cn=svc", "secret:cn=svc"); err != nil {
		t.Fatalf("Bind(cn=svc) failed: %v", err)
	}
	return l
}

func proxyControls(target string) []impl.Control {
	return []impl.Control{{Type: "2.16.840.1.113730.3.4.18", Critical: true, Value: target}}
}

func searchOperation(opID string, controls []impl.Control) impl.Operation {
	return impl.Operation{OpID: opID, Type: "search", Controls: controls}
}

func TestRegisterIdentityValidates(t *testing.T) {
	l := newProxy()
	if err := l.RegisterIdentity("", nil, false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank dn error = %v, want ErrInvalidRequest", err)
	}
	if err := l.RegisterIdentity("cn=svc", []string{"cn=alice"}, false); err != nil {
		t.Fatalf("RegisterIdentity failed: %v", err)
	}
	if err := l.RegisterIdentity("cn=svc", nil, false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate dn error = %v, want ErrInvalidRequest", err)
	}
	record, err := l.Identity("cn=svc")
	if err != nil {
		t.Fatalf("Identity failed: %v", err)
	}
	if record.DN != "cn=svc" || record.State != "active" || record.Generation != 1 || len(record.CanProxy) != 1 {
		t.Fatalf("record = %+v, want an active generation 1 identity", record)
	}
}

func TestRegisterIdentityRejectsOverlongDN(t *testing.T) {
	l := newProxy()
	long := "cn=" + string(make([]byte, 80))
	if err := l.RegisterIdentity(long, nil, false); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("overlong dn error = %v, want ErrBudgetExceeded", err)
	}
}

func TestBindValidatesCredentialAndState(t *testing.T) {
	l := newProxy()
	if err := l.RegisterIdentity("cn=svc", nil, false); err != nil {
		t.Fatalf("RegisterIdentity failed: %v", err)
	}
	if _, err := l.Bind("cn=ghost", "secret:cn=ghost"); !errors.Is(err, impl.ErrIdentityUnknown) {
		t.Fatalf("unknown bind error = %v, want ErrIdentityUnknown", err)
	}
	if _, err := l.Bind("cn=svc", "wrong"); !errors.Is(err, impl.ErrCredentialRejected) {
		t.Fatalf("wrong credential error = %v, want ErrCredentialRejected", err)
	}
	record, err := l.Bind("cn=svc", "secret:cn=svc")
	if err != nil {
		t.Fatalf("Bind failed: %v", err)
	}
	if record.DN != "cn=svc" {
		t.Fatalf("record = %+v, want the bound identity", record)
	}
	if err := l.DisableIdentity("cn=svc"); err != nil {
		t.Fatalf("DisableIdentity failed: %v", err)
	}
	if _, err := l.Bind("cn=svc", "secret:cn=svc"); !errors.Is(err, impl.ErrIdentityDisabled) {
		t.Fatalf("disabled bind error = %v, want ErrIdentityDisabled", err)
	}
	if stats := l.Stats(); stats.Binds != 1 {
		t.Fatalf("binds = %d, want 1", stats.Binds)
	}
}

func TestBindReplacesPreviousBinding(t *testing.T) {
	l := setupProxy(t)
	record, err := l.Bind("cn=alice", "secret:cn=alice")
	if err != nil {
		t.Fatalf("Bind(cn=alice) failed: %v", err)
	}
	if record.DN != "cn=alice" {
		t.Fatalf("record = %+v, want cn=alice", record)
	}
	op, err := l.Begin(searchOperation("op-1", nil))
	if err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	if op.BindDN != "cn=alice" {
		t.Fatalf("context = %+v, want the latest binding", op)
	}
	if stats := l.Stats(); stats.Binds != 2 {
		t.Fatalf("binds = %d, want 2", stats.Binds)
	}
}

func TestParseControlNoControls(t *testing.T) {
	l := newProxy()
	control, err := l.ParseControl(nil)
	if err != nil {
		t.Fatalf("ParseControl(nil) failed: %v", err)
	}
	if control.Present || control.TargetDN != "" {
		t.Fatalf("control = %+v, want an absent control", control)
	}
}

func TestParseControlRequiresCritical(t *testing.T) {
	l := newProxy()
	if _, err := l.ParseControl([]impl.Control{{Type: "2.16.840.1.113730.3.4.18", Critical: false, Value: "cn=alice"}}); !errors.Is(err, impl.ErrControlNotCritical) {
		t.Fatalf("non-critical control error = %v, want ErrControlNotCritical", err)
	}
	if _, err := l.ParseControl([]impl.Control{{Type: "1.2.3", Critical: true, Value: "cn=alice"}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("wrong control type error = %v, want ErrInvalidRequest", err)
	}
	if _, err := l.ParseControl([]impl.Control{{Type: "2.16.840.1.113730.3.4.18", Critical: true, Value: ""}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank control value error = %v, want ErrInvalidRequest", err)
	}
	control, err := l.ParseControl(proxyControls("cn=alice"))
	if err != nil {
		t.Fatalf("ParseControl failed: %v", err)
	}
	if !control.Present || !control.Critical || control.TargetDN != "cn=alice" {
		t.Fatalf("control = %+v, want the parsed proxy control", control)
	}
}

func TestParseControlRejectsDuplicate(t *testing.T) {
	l := newProxy()
	controls := append(proxyControls("cn=alice"), proxyControls("cn=alice")...)
	if _, err := l.ParseControl(controls); !errors.Is(err, impl.ErrControlDuplicate) {
		t.Fatalf("duplicate control error = %v, want ErrControlDuplicate", err)
	}
}

func TestBeginRequiresBind(t *testing.T) {
	l := newProxy()
	if err := l.RegisterIdentity("cn=svc", nil, false); err != nil {
		t.Fatalf("RegisterIdentity failed: %v", err)
	}
	if _, err := l.Begin(searchOperation("op-1", nil)); !errors.Is(err, impl.ErrBindRequired) {
		t.Fatalf("unbound begin error = %v, want ErrBindRequired", err)
	}
}

func TestBeginRejectsMissingProxyAuthority(t *testing.T) {
	l := newProxy()
	if err := l.RegisterIdentity("cn=alice", nil, false); err != nil {
		t.Fatalf("RegisterIdentity(cn=alice) failed: %v", err)
	}
	if err := l.RegisterIdentity("cn=bob", nil, false); err != nil {
		t.Fatalf("RegisterIdentity(cn=bob) failed: %v", err)
	}
	if _, err := l.Bind("cn=alice", "secret:cn=alice"); err != nil {
		t.Fatalf("Bind failed: %v", err)
	}
	if _, err := l.Begin(searchOperation("op-1", proxyControls("cn=bob"))); !errors.Is(err, impl.ErrProxyDenied) {
		t.Fatalf("unauthorized proxy error = %v, want ErrProxyDenied", err)
	}
	if stats := l.Stats(); stats.Denied != 1 {
		t.Fatalf("denied = %d, want 1", stats.Denied)
	}
}

func TestBeginWithoutControlUsesBindIdentity(t *testing.T) {
	l := setupProxy(t)
	context, err := l.Begin(searchOperation("op-1", nil))
	if err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	if !context.Active || context.BindDN != "cn=svc" || context.TargetDN != "" {
		t.Fatalf("context = %+v, want the bind identity as the effective identity", context)
	}
	result, err := l.Commit("op-1")
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if !result.Executed || result.EffectiveDN != "cn=svc" {
		t.Fatalf("result = %+v, want the bind identity to execute", result)
	}
	if stats := l.Stats(); stats.Proxied != 0 || stats.Operations != 1 {
		t.Fatalf("stats = %+v, want no proxy and one operation", stats)
	}
}

func TestBeginReturnsProxyContext(t *testing.T) {
	l := setupProxy(t)
	context, err := l.Begin(searchOperation("op-1", proxyControls("cn=alice")))
	if err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	if !context.Active || context.BindDN != "cn=svc" || context.TargetDN != "cn=alice" {
		t.Fatalf("context = %+v, want the proxied target identity", context)
	}
	if context.Generation != 1 {
		t.Fatalf("generation = %d, want the target snapshot generation 1", context.Generation)
	}
	if stats := l.Stats(); stats.Proxied != 1 || stats.Operations != 0 {
		t.Fatalf("stats = %+v, want one proxy context and no commit", stats)
	}
}

func TestCommitExecutesProxyOperation(t *testing.T) {
	l := setupProxy(t)
	if _, err := l.Begin(searchOperation("op-1", proxyControls("cn=alice"))); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	result, err := l.Commit("op-1")
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if !result.Executed || result.EffectiveDN != "cn=alice" || result.Reason != "executed" {
		t.Fatalf("result = %+v, want execution as cn=alice", result)
	}
	if stats := l.Stats(); stats.Operations != 1 || stats.Proxied != 1 {
		t.Fatalf("stats = %+v, want one operation and one proxy", stats)
	}
}

func TestActiveIdentityDroppedAfterCommit(t *testing.T) {
	l := setupProxy(t)
	if _, err := l.Begin(searchOperation("op-1", proxyControls("cn=alice"))); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	active, err := l.ActiveIdentity("op-1")
	if err != nil || !active.Active || active.TargetDN != "cn=alice" {
		t.Fatalf("active = %+v/%v, want an active target identity", active, err)
	}
	if _, err := l.Commit("op-1"); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	dropped, err := l.ActiveIdentity("op-1")
	if err != nil {
		t.Fatalf("ActiveIdentity after commit failed: %v", err)
	}
	if dropped.Active || dropped.TargetDN != "cn=alice" {
		t.Fatalf("context = %+v, want the effective identity dropped after commit", dropped)
	}
	if _, err := l.ActiveIdentity("op-ghost"); !errors.Is(err, impl.ErrOperationUnknown) {
		t.Fatalf("unknown operation error = %v, want ErrOperationUnknown", err)
	}
}

func TestNestedOperationBudget(t *testing.T) {
	l := setupProxy(t)
	op := searchOperation("op-1", proxyControls("cn=alice"))
	op.NestedOps = 5
	if _, err := l.Begin(op); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("nested operation budget error = %v, want ErrBudgetExceeded", err)
	}
	if stats := l.Stats(); stats.Proxied != 0 {
		t.Fatalf("proxied = %d, want 0 after a rejected operation", stats.Proxied)
	}
}

func TestStatsAndDisableDelete(t *testing.T) {
	l := setupProxy(t)
	if _, err := l.Begin(searchOperation("op-1", proxyControls("cn=alice"))); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	if _, err := l.Commit("op-1"); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	stats := l.Stats()
	if stats.Binds != 1 || stats.Proxied != 1 || stats.Operations != 1 {
		t.Fatalf("stats = %+v, want one bind, one proxy and one operation", stats)
	}
	if err := l.DisableIdentity("cn=alice"); err != nil {
		t.Fatalf("DisableIdentity failed: %v", err)
	}
	record, err := l.Identity("cn=alice")
	if err != nil {
		t.Fatalf("Identity(alice) failed: %v", err)
	}
	if record.State != "disabled" {
		t.Fatalf("state = %q, want disabled", record.State)
	}
	if err := l.DeleteIdentity("cn=ghost"); !errors.Is(err, impl.ErrIdentityUnknown) {
		t.Fatalf("unknown delete error = %v, want ErrIdentityUnknown", err)
	}
	if err := l.RevokeProxy("cn=svc", "cn=alice"); err != nil {
		t.Fatalf("RevokeProxy failed: %v", err)
	}
	if err := l.RevokeProxy("cn=svc", "cn=alice"); !errors.Is(err, impl.ErrProxyDenied) {
		t.Fatalf("repeated revoke error = %v, want ErrProxyDenied", err)
	}
	if err := l.DeleteIdentity("cn=alice"); err != nil {
		t.Fatalf("DeleteIdentity failed: %v", err)
	}
	if _, err := l.Identity("cn=alice"); !errors.Is(err, impl.ErrIdentityUnknown) {
		t.Fatalf("identity after delete error = %v, want ErrIdentityUnknown", err)
	}
}
