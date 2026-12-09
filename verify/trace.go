package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	impl "gsb/batch68-go-safety-auth-08"
)

// TraceRecord is one ledger call observed by the acceptance harness. Every
// Assert/Sync invocation in the campaign gets exactly one record; setup and
// gate probes are recorded too when they matter for reconciliation.
type TraceRecord struct {
	Seq            int64  `json:"seq"`
	TSNano         int64  `json:"ts_nano"`
	Worker         string `json:"worker"`
	Phase          string `json:"phase"`
	Op             string `json:"op"`
	CredentialID   string `json:"credential_id,omitempty"`
	DeviceID       string `json:"device_id,omitempty"`
	Generation     uint64 `json:"generation,omitempty"`
	Counter        uint32 `json:"counter,omitempty"`
	Nonce          string `json:"nonce,omitempty"`
	AttackCategory string `json:"attack_category,omitempty"`
	Expected       string `json:"expected_sentinel,omitempty"`
	Accepted       bool   `json:"accepted"`
	Sentinel       string `json:"sentinel,omitempty"`
	Error          string `json:"error,omitempty"`
	Strikes        int    `json:"strikes,omitempty"`
	Status         string `json:"status,omitempty"`
}

type tracer struct {
	mu      sync.Mutex
	records []TraceRecord
	seq     atomic.Int64
}

func (t *tracer) record(record TraceRecord) TraceRecord {
	record.Seq = t.seq.Add(1)
	t.mu.Lock()
	t.records = append(t.records, record)
	t.mu.Unlock()
	return record
}

func (t *tracer) all() []TraceRecord {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]TraceRecord, len(t.records))
	copy(out, t.records)
	return out
}

// sentinelKey returns the stable machine-readable name of a ledger sentinel.
func sentinelKey(err error) string {
	if err == nil {
		return "OK"
	}
	switch {
	case errors.Is(err, impl.ErrInvalidConfig):
		return "ErrInvalidConfig"
	case errors.Is(err, impl.ErrInvalidRequest):
		return "ErrInvalidRequest"
	case errors.Is(err, impl.ErrDeviceExists):
		return "ErrDeviceExists"
	case errors.Is(err, impl.ErrDeviceUnknown):
		return "ErrDeviceUnknown"
	case errors.Is(err, impl.ErrDeviceMismatch):
		return "ErrDeviceMismatch"
	case errors.Is(err, impl.ErrDeviceLimit):
		return "ErrDeviceLimit"
	case errors.Is(err, impl.ErrCredentialExists):
		return "ErrCredentialExists"
	case errors.Is(err, impl.ErrCredentialUnknown):
		return "ErrCredentialUnknown"
	case errors.Is(err, impl.ErrCredentialLimit):
		return "ErrCredentialLimit"
	case errors.Is(err, impl.ErrEligibilityInvalid):
		return "ErrEligibilityInvalid"
	case errors.Is(err, impl.ErrBackupStateInvalid):
		return "ErrBackupStateInvalid"
	case errors.Is(err, impl.ErrBackupEligibilityMismatch):
		return "ErrBackupEligibilityMismatch"
	case errors.Is(err, impl.ErrBackupStateMismatch):
		return "ErrBackupStateMismatch"
	case errors.Is(err, impl.ErrUserVerificationRequired):
		return "ErrUserVerificationRequired"
	case errors.Is(err, impl.ErrUserVerificationInvalid):
		return "ErrUserVerificationInvalid"
	case errors.Is(err, impl.ErrUserVerificationLimit):
		return "ErrUserVerificationLimit"
	case errors.Is(err, impl.ErrCounterRegression):
		return "ErrCounterRegression"
	case errors.Is(err, impl.ErrCounterJump):
		return "ErrCounterJump"
	case errors.Is(err, impl.ErrCounterCeiling):
		return "ErrCounterCeiling"
	case errors.Is(err, impl.ErrCloneLedgerFull):
		return "ErrCloneLedgerFull"
	case errors.Is(err, impl.ErrCredentialQuarantined):
		return "ErrCredentialQuarantined"
	case errors.Is(err, impl.ErrCredentialRevoked):
		return "ErrCredentialRevoked"
	case errors.Is(err, impl.ErrGenerationStale):
		return "ErrGenerationStale"
	case errors.Is(err, impl.ErrGenerationLimit):
		return "ErrGenerationLimit"
	case errors.Is(err, impl.ErrDuplicateSync):
		return "ErrDuplicateSync"
	case errors.Is(err, impl.ErrSyncLimit):
		return "ErrSyncLimit"
	case errors.Is(err, impl.ErrBadSnapshot):
		return "ErrBadSnapshot"
	default:
		return "Unknown"
	}
}

func statusKey(status impl.CredentialStatus) string {
	switch status {
	case impl.CredentialActive:
		return "Active"
	case impl.CredentialQuarantined:
		return "Quarantined"
	case impl.CredentialRevoked:
		return "Revoked"
	default:
		return "Unknown"
	}
}

// ReconcileRecords independently re-checks a trace against the campaign
// report. It is shared by the CLI reconcile mode and the Go acceptance test.
func ReconcileRecords(records []TraceRecord, report *CampaignReport) (string, bool) {
	var builder strings.Builder
	fmt.Fprintf(&builder, "trace_records=%d\n", len(records))

	byOp := map[string]int{}
	sentinels := map[string]int{}
	attackRecords := 0
	attackAccepted := 0
	mismatches := []string{}
	seenSeq := map[int64]bool{}
	maxSeq := int64(0)

	for _, record := range records {
		byOp[record.Op]++
		sentinels[record.Sentinel]++
		if record.Seq > maxSeq {
			maxSeq = record.Seq
		}
		if seenSeq[record.Seq] {
			mismatches = append(mismatches, fmt.Sprintf("duplicate seq %d", record.Seq))
		}
		seenSeq[record.Seq] = true
		if record.AttackCategory != "" {
			attackRecords++
			if record.Accepted {
				attackAccepted++
				mismatches = append(mismatches, fmt.Sprintf("seq %d attack %s was accepted", record.Seq, record.AttackCategory))
			}
			if record.Expected != "" && record.Sentinel != record.Expected {
				mismatches = append(mismatches, fmt.Sprintf("seq %d attack %s sentinel=%s want=%s",
					record.Seq, record.AttackCategory, record.Sentinel, record.Expected))
			}
		}
	}

	if int64(len(records)) != maxSeq {
		mismatches = append(mismatches, fmt.Sprintf("seq continuity broken: records=%d maxSeq=%d", len(records), maxSeq))
	}

	matrixTrace := 0
	for _, record := range records {
		if strings.HasPrefix(record.AttackCategory, "face1_matrix") || strings.HasPrefix(record.AttackCategory, "face2_matrix") {
			matrixTrace++
		}
	}
	if report != nil {
		fmt.Fprintf(&builder, "report_matrix_samples=%d report_matrix_rejected=%d report_matrix_allowances=%d\n",
			report.MatrixSamples, report.MatrixRejected, report.MatrixAllowances)
		if matrixTrace != report.MatrixSamples {
			mismatches = append(mismatches, fmt.Sprintf("matrix trace records=%d != report samples=%d", matrixTrace, report.MatrixSamples))
		}
		if report.MatrixAllowances != 0 {
			mismatches = append(mismatches, "report reports matrix allowances")
		}
		if !report.OK {
			mismatches = append(mismatches, fmt.Sprintf("campaign report not OK: %v", report.Violations))
		}
	}

	fmt.Fprintf(&builder, "attack_records=%d attack_accepted=%d matrix_trace_records=%d\n", attackRecords, attackAccepted, matrixTrace)
	fmt.Fprintln(&builder, "operations:")
	for _, op := range sortedKeys(byOp) {
		fmt.Fprintf(&builder, "  %-8s %d\n", op, byOp[op])
	}
	fmt.Fprintln(&builder, "sentinels:")
	for _, key := range sortedKeys(sentinels) {
		fmt.Fprintf(&builder, "  %-28s %d\n", key, sentinels[key])
	}
	if len(mismatches) == 0 {
		fmt.Fprintln(&builder, "RECONCILE OK: every tagged attack was rejected with the expected sentinel; seq contiguous; report matches trace")
		return builder.String(), true
	}
	fmt.Fprintln(&builder, "RECONCILE FAILURES:")
	for _, mismatch := range mismatches {
		fmt.Fprintf(&builder, "  - %s\n", mismatch)
	}
	return builder.String(), false
}

func sortedKeys(counts map[string]int) []string {
	keys := make([]string, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sortStrings(keys)
	return keys
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j-1] > values[j]; j-- {
			values[j-1], values[j] = values[j], values[j-1]
		}
	}
}

func writeJSONL(path string, records []TraceRecord) error {
	file, err := createFile(path)
	if err != nil {
		return err
	}
	defer file.Close()
	encoder := json.NewEncoder(file)
	for _, record := range records {
		if err := encoder.Encode(record); err != nil {
			return err
		}
	}
	return nil
}
