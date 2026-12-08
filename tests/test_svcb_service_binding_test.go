package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-net-04"
)

func newSvcb() *impl.SvcbServiceBinding {
	return impl.NewSvcbServiceBinding(4)
}

func serviceRecord() impl.BindingRecord {
	return impl.BindingRecord{
		Priority: 1,
		Target:   "svc.example",
		Params: []impl.SvcParam{
			{Key: impl.ParamALPN, Value: []byte("h2")},
			{Key: impl.ParamPort, Value: []byte("8443")},
			{Key: impl.ParamECH, Value: []byte{1, 2, 3}},
		},
		TTL:          60,
		DNSSECStatus: "secure",
	}
}

func TestPutRecordsStoresGeneration(t *testing.T) {
	binding := newSvcb()
	if err := binding.PutRecords("example.com", 2, []impl.BindingRecord{serviceRecord()}, 100); err != nil {
		t.Fatalf("put records: %v", err)
	}
	if got := binding.Generation("example.com"); got != 2 {
		t.Fatalf("generation = %d, want 2", got)
	}
	records := binding.Records("example.com", 110)
	if len(records) != 1 || records[0].Target != "svc.example" {
		t.Fatalf("records = %+v", records)
	}
}

func TestPutRecordsRejectsOlderGeneration(t *testing.T) {
	binding := newSvcb()
	if err := binding.PutRecords("example.com", 2, []impl.BindingRecord{serviceRecord()}, 100); err != nil {
		t.Fatalf("put records: %v", err)
	}
	err := binding.PutRecords("example.com", 1, []impl.BindingRecord{serviceRecord()}, 100)
	if !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("older generation err = %v, want ErrStaleGeneration", err)
	}
}

func TestPutRecordsRejectsEqualGeneration(t *testing.T) {
	binding := newSvcb()
	if err := binding.PutRecords("example.com", 2, []impl.BindingRecord{serviceRecord()}, 100); err != nil {
		t.Fatalf("put records: %v", err)
	}
	err := binding.PutRecords("example.com", 2, []impl.BindingRecord{serviceRecord()}, 100)
	if !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("equal generation err = %v, want ErrStaleGeneration", err)
	}
}

func TestValidateServiceRequiresTarget(t *testing.T) {
	binding := newSvcb()
	rec := serviceRecord()
	rec.Target = ""
	err := binding.ValidateRecord(rec)
	if !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("empty target err = %v, want ErrInvalidTarget", err)
	}
}

func TestValidateAliasRejectsParams(t *testing.T) {
	binding := newSvcb()
	rec := impl.BindingRecord{
		Priority:     0,
		Target:       "other.example",
		Params:       []impl.SvcParam{{Key: impl.ParamALPN, Value: []byte("h2")}},
		TTL:          60,
		DNSSECStatus: "secure",
	}
	err := binding.ValidateRecord(rec)
	if !errors.Is(err, impl.ErrBadParam) {
		t.Fatalf("alias params err = %v, want ErrBadParam", err)
	}
}

func TestValidateRejectsDuplicateParam(t *testing.T) {
	binding := newSvcb()
	rec := serviceRecord()
	rec.Params = append(rec.Params, impl.SvcParam{Key: impl.ParamPort, Value: []byte("443")})
	err := binding.ValidateRecord(rec)
	if !errors.Is(err, impl.ErrDuplicateParam) {
		t.Fatalf("duplicate param err = %v, want ErrDuplicateParam", err)
	}
}

func TestValidateAcceptsKnownMandatoryKeys(t *testing.T) {
	binding := newSvcb()
	rec := serviceRecord()
	rec.Params = append(rec.Params, impl.SvcParam{Key: impl.ParamMandatory, Value: []byte{0, 1, 0, 3}})
	if err := binding.ValidateRecord(rec); err != nil {
		t.Fatalf("known mandatory keys rejected: %v", err)
	}
}

func TestValidateRejectsBadPort(t *testing.T) {
	binding := newSvcb()
	rec := serviceRecord()
	rec.Params = []impl.SvcParam{{Key: impl.ParamPort, Value: []byte("70000")}}
	err := binding.ValidateRecord(rec)
	if !errors.Is(err, impl.ErrBadParam) {
		t.Fatalf("bad port err = %v, want ErrBadParam", err)
	}
}

func TestValidateRejectsBadALPN(t *testing.T) {
	binding := newSvcb()
	rec := serviceRecord()
	rec.Params = []impl.SvcParam{{Key: impl.ParamALPN, Value: []byte("h2,,h3")}}
	err := binding.ValidateRecord(rec)
	if !errors.Is(err, impl.ErrBadParam) {
		t.Fatalf("bad alpn err = %v, want ErrBadParam", err)
	}
}

func TestResolveServiceMode(t *testing.T) {
	binding := newSvcb()
	if err := binding.PutRecords("example.com", 1, []impl.BindingRecord{serviceRecord()}, 100); err != nil {
		t.Fatalf("put records: %v", err)
	}
	result, err := binding.Resolve("example.com", impl.ResolveOptions{Now: 120})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if result.Target != "svc.example" || result.Port != 8443 {
		t.Fatalf("result = %+v, want target svc.example port 8443", result)
	}
	if len(result.Transports) != 1 || result.Transports[0] != "h2" {
		t.Fatalf("transports = %v, want [h2]", result.Transports)
	}
	if !result.Encrypted {
		t.Fatal("record with ech parameter must report encrypted service")
	}
}

func TestResolveAliasSingleHop(t *testing.T) {
	binding := newSvcb()
	alias := impl.BindingRecord{
		Priority:     0,
		Target:       "example.com",
		TTL:          60,
		DNSSECStatus: "secure",
	}
	if err := binding.PutRecords("alias.example", 1, []impl.BindingRecord{alias}, 100); err != nil {
		t.Fatalf("put alias records: %v", err)
	}
	if err := binding.PutRecords("example.com", 1, []impl.BindingRecord{serviceRecord()}, 100); err != nil {
		t.Fatalf("put service records: %v", err)
	}
	result, err := binding.Resolve("alias.example", impl.ResolveOptions{Now: 120})
	if err != nil {
		t.Fatalf("resolve alias: %v", err)
	}
	if len(result.AliasChain) != 1 || result.AliasChain[0] != "example.com" {
		t.Fatalf("alias chain = %v, want [example.com]", result.AliasChain)
	}
	if result.Target != "svc.example" {
		t.Fatalf("resolved target = %q, want svc.example", result.Target)
	}
}

func TestResolveUnknownOwner(t *testing.T) {
	binding := newSvcb()
	_, err := binding.Resolve("missing.example", impl.ResolveOptions{Now: 120})
	if !errors.Is(err, impl.ErrUnavailable) {
		t.Fatalf("unknown owner err = %v, want ErrUnavailable", err)
	}
}

func TestResolveExpiredRecordSet(t *testing.T) {
	binding := newSvcb()
	if err := binding.PutRecords("example.com", 1, []impl.BindingRecord{serviceRecord()}, 100); err != nil {
		t.Fatalf("put records: %v", err)
	}
	_, err := binding.Resolve("example.com", impl.ResolveOptions{Now: 500})
	if !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("expired record set err = %v, want ErrExpired", err)
	}
}

func TestEvictRemovesOwner(t *testing.T) {
	binding := newSvcb()
	if err := binding.PutRecords("example.com", 1, []impl.BindingRecord{serviceRecord()}, 100); err != nil {
		t.Fatalf("put records: %v", err)
	}
	if !binding.Evict("example.com") {
		t.Fatal("evict must report removal")
	}
	if got := binding.Generation("example.com"); got != 0 {
		t.Fatalf("generation after evict = %d, want 0", got)
	}
	if binding.Evict("example.com") {
		t.Fatal("second evict must report no removal")
	}
}

func TestSnapshotRestoreKeepsGeneration(t *testing.T) {
	binding := newSvcb()
	if err := binding.PutRecords("example.com", 3, []impl.BindingRecord{serviceRecord()}, 100); err != nil {
		t.Fatalf("put records: %v", err)
	}
	snap := binding.Snapshot()
	if len(snap) != 1 {
		t.Fatalf("snapshot entries = %d, want 1", len(snap))
	}
	binding.Evict("example.com")
	if err := binding.Restore(snap); err != nil {
		t.Fatalf("restore snapshot: %v", err)
	}
	if got := binding.Generation("example.com"); got != 3 {
		t.Fatalf("restored generation = %d, want 3", got)
	}
}
