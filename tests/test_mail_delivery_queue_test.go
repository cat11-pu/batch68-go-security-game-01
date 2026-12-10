package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-mail-delivery-queue"
)

func mailTestConfig() impl.Config {
	return impl.Config{
		RetryBackoffTicks: 3,
		MaxTracked:        64,
		MailboxCap:        8,
		BucketSpan:        1,
		MaxBuckets:        64,
		CompactBatch:      4,
	}
}

func mustAcceptMail(t *testing.T, queue *impl.MailDeliveryQueue, env impl.MailEnvelope) impl.MailStamp {
	t.Helper()
	stamp, err := queue.Accept(env)
	if err != nil {
		t.Fatalf("Accept(%q) failed: %v", env.MailID, err)
	}
	return stamp
}

func mustDeliverMail(t *testing.T, queue *impl.MailDeliveryQueue, mailID string) impl.DeliveryResult {
	t.Helper()
	result, err := queue.Deliver(mailID)
	if err != nil {
		t.Fatalf("Deliver(%q) failed: %v", mailID, err)
	}
	return result
}

func TestMailConfigDefaultsAndInitialClock(t *testing.T) {
	queue := impl.NewMailDeliveryQueue(impl.Config{})
	want := impl.Config{
		RetryBackoffTicks: impl.DefaultRetryBackoffTicks,
		MaxTracked:        impl.DefaultMaxTracked,
		MailboxCap:        impl.DefaultMailboxCap,
		BucketSpan:        impl.DefaultBucketSpan,
		MaxBuckets:        impl.DefaultMaxBuckets,
		CompactBatch:      impl.DefaultCompactBatch,
	}
	if got := queue.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := queue.Clock(); got != 0 {
		t.Fatalf("Clock() = %d, want 0 for a fresh queue", got)
	}
	if got := queue.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1 for a fresh queue", got)
	}
	if err := queue.Configure(mailTestConfig()); err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
}

func TestMailConfigureRejectsInvalidBounds(t *testing.T) {
	queue := impl.NewMailDeliveryQueue(mailTestConfig())
	bad := mailTestConfig()
	bad.RetryBackoffTicks = 0
	if err := queue.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero backoff) = %v, want %v", err, impl.ErrBadConfig)
	}
	bad = mailTestConfig()
	bad.MailboxCap = 0
	if err := queue.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero mailbox cap) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestMailConstructorClipsOutsideBounds(t *testing.T) {
	queue := impl.NewMailDeliveryQueue(impl.Config{
		RetryBackoffTicks: impl.MaxRetryBackoffTicks + 1,
		MaxTracked:        impl.MaxTrackedMails + 1,
		MailboxCap:        impl.MaxMailboxCap + 1,
		BucketSpan:        impl.MaxBucketSpan + 1,
		MaxBuckets:        impl.MaxBuckets + 1,
		CompactBatch:      impl.MaxCompactBatch + 1,
	})
	want := impl.Config{
		RetryBackoffTicks: impl.MaxRetryBackoffTicks,
		MaxTracked:        impl.MaxTrackedMails,
		MailboxCap:        impl.MaxMailboxCap,
		BucketSpan:        impl.MaxBucketSpan,
		MaxBuckets:        impl.MaxBuckets,
		CompactBatch:      impl.MaxCompactBatch,
	}
	if got := queue.Config(); got != want {
		t.Fatalf("Config() = %+v, want clipped %+v", got, want)
	}
	stamp, err := queue.Accept(impl.MailEnvelope{MailID: "mail-1", Recipient: "nova", Attachments: 1})
	if err != nil {
		t.Fatalf("Accept() failed: %v", err)
	}
	if stamp.Sequence != 1 || stamp.State != impl.MailQueued {
		t.Fatalf("stamp = %+v, want the first queued mail", stamp)
	}
}

func TestMailAcceptQueuesAtDueTick(t *testing.T) {
	queue := impl.NewMailDeliveryQueue(mailTestConfig())
	stamp := mustAcceptMail(t, queue, impl.MailEnvelope{MailID: "mail-1", Recipient: "nova", Attachments: 2})
	want := impl.MailStamp{
		MailID:      "mail-1",
		Recipient:   "nova",
		Attachments: 2,
		Sequence:    1,
		State:       impl.MailQueued,
		Attempts:    0,
		DueAt:       0,
		DeliveredAt: 0,
	}
	if stamp != want {
		t.Fatalf("Accept() = %+v, want %+v", stamp, want)
	}
	mailbox, err := queue.Mailbox("nova", 10)
	if err != nil {
		t.Fatalf("Mailbox() failed: %v", err)
	}
	if len(mailbox) != 0 {
		t.Fatalf("Mailbox() = %+v, want an empty mailbox", mailbox)
	}
	stats := queue.Stats()
	if stats.Accepted != 1 || stats.Tracked != 1 || stats.Queued != 1 || stats.Delivered != 0 || stats.Clock != 0 || stats.Generation != 1 {
		t.Fatalf("stats = %+v, want one queued mail", stats)
	}
}

func TestMailAcceptBatchQueuesInOrder(t *testing.T) {
	queue := impl.NewMailDeliveryQueue(mailTestConfig())
	batch, err := queue.AcceptBatch([]impl.MailEnvelope{
		{MailID: "mail-1", Recipient: "luca", Attachments: 1},
		{MailID: "mail-2", Recipient: "nova", Attachments: 3},
		{MailID: "mail-3", Recipient: "luca", Attachments: 0},
	})
	if err != nil {
		t.Fatalf("AcceptBatch() failed: %v", err)
	}
	if batch.Accepted != 3 || batch.Generation != 1 {
		t.Fatalf("AcceptBatch() = %+v, want three mails in generation 1", batch)
	}
	if count := queue.QueuedCount(); count != 3 {
		t.Fatalf("QueuedCount() = %d, want 3", count)
	}
	report, err := queue.RecipientReport("luca")
	if err != nil {
		t.Fatalf("RecipientReport(luca) failed: %v", err)
	}
	want := impl.RecipientStamp{Recipient: "luca", Queued: 2, Delivered: 0, Attachments: 0}
	if report != want {
		t.Fatalf("RecipientReport(luca) = %+v, want %+v", report, want)
	}
	if _, err := queue.NextDue(); !errors.Is(err, impl.ErrNoDue) {
		t.Fatalf("NextDue() = %v, want %v before any retry", err, impl.ErrNoDue)
	}
	duplicate, err := queue.AcceptBatch([]impl.MailEnvelope{
		{MailID: "mail-4", Recipient: "luca", Attachments: 1},
		{MailID: "mail-4", Recipient: "nova", Attachments: 1},
	})
	if !errors.Is(err, impl.ErrDuplicateInBatch) {
		t.Fatalf("AcceptBatch(duplicate) = %v, want %v", err, impl.ErrDuplicateInBatch)
	}
	if duplicate.Accepted != 0 {
		t.Fatalf("AcceptBatch(duplicate) = %+v, want nothing accepted", duplicate)
	}
	if count := queue.TrackedCount(); count != 3 {
		t.Fatalf("TrackedCount() = %d, want the rejected batch to leave three mails", count)
	}
}

func TestMailDeliverMovesToMailbox(t *testing.T) {
	queue := impl.NewMailDeliveryQueue(mailTestConfig())
	mustAcceptMail(t, queue, impl.MailEnvelope{MailID: "mail-1", Recipient: "nova", Attachments: 2})

	result := mustDeliverMail(t, queue, "mail-1")
	want := impl.DeliveryResult{
		MailID:      "mail-1",
		Recipient:   "nova",
		Attachments: 2,
		Attempt:     1,
		Clock:       0,
		Order:       1,
		Generation:  1,
		MailboxSize: 1,
	}
	if result != want {
		t.Fatalf("Deliver() = %+v, want %+v", result, want)
	}
	status, err := queue.Status("mail-1")
	if err != nil {
		t.Fatalf("Status() failed: %v", err)
	}
	if status.State != impl.MailDelivered || status.Attempts != 1 || status.DeliveredAt != 0 || status.DueAt != 0 {
		t.Fatalf("status = %+v, want one delivered mail", status)
	}
	mailbox, err := queue.Mailbox("nova", 10)
	if err != nil {
		t.Fatalf("Mailbox() failed: %v", err)
	}
	wantBox := []impl.MailboxEntry{{MailID: "mail-1", Attempts: 1, DeliveredAt: 0, Attachments: 2}}
	if !reflect.DeepEqual(mailbox, wantBox) {
		t.Fatalf("Mailbox() = %+v, want %+v", mailbox, wantBox)
	}
	if queue.QueuedCount() != 0 || queue.DeliveredCount() != 1 {
		t.Fatalf("counts = queued %d delivered %d, want the mail moved to the mailbox",
			queue.QueuedCount(), queue.DeliveredCount())
	}
	if _, err := queue.Deliver("mail-1"); !errors.Is(err, impl.ErrMailDelivered) {
		t.Fatalf("Deliver(delivered) = %v, want %v", err, impl.ErrMailDelivered)
	}
}

func TestMailFailSchedulesRetry(t *testing.T) {
	queue := impl.NewMailDeliveryQueue(mailTestConfig())
	mustAcceptMail(t, queue, impl.MailEnvelope{MailID: "mail-1", Recipient: "nova", Attachments: 1})

	stamp, err := queue.Fail("mail-1")
	if err != nil {
		t.Fatalf("Fail() failed: %v", err)
	}
	want := impl.MailStamp{
		MailID:      "mail-1",
		Recipient:   "nova",
		Attachments: 1,
		Sequence:    1,
		State:       impl.MailRetrying,
		Attempts:    1,
		DueAt:       3,
		DeliveredAt: 0,
	}
	if stamp != want {
		t.Fatalf("Fail() = %+v, want %+v", stamp, want)
	}
	if _, err := queue.Deliver("mail-1"); !errors.Is(err, impl.ErrMailNotDue) {
		t.Fatalf("Deliver(retrying) = %v, want %v", err, impl.ErrMailNotDue)
	}
	due, err := queue.NextDue()
	if err != nil {
		t.Fatalf("NextDue() failed: %v", err)
	}
	wantDue := impl.MailDue{MailID: "mail-1", Recipient: "nova", DueAt: 3, Sequence: 1}
	if due != wantDue {
		t.Fatalf("NextDue() = %+v, want %+v", due, wantDue)
	}
	advance, err := queue.Advance(3)
	if err != nil {
		t.Fatalf("Advance(3) failed: %v", err)
	}
	if advance.Clock != 3 || advance.Activated != 1 || advance.Buckets != 1 {
		t.Fatalf("Advance(3) = %+v, want one activated retry from one bucket", advance)
	}
	status, err := queue.Status("mail-1")
	if err != nil || status.State != impl.MailQueued || status.Attempts != 1 || status.DueAt != 0 {
		t.Fatalf("status = %+v/%v, want the mail queued again with one attempt", status, err)
	}
	result := mustDeliverMail(t, queue, "mail-1")
	if result.Attempt != 2 || result.MailboxSize != 1 || result.Clock != 3 {
		t.Fatalf("delivery after retry = %+v, want attempt 2 at tick 3", result)
	}
	stats := queue.Stats()
	if stats.Deliveries != 1 || stats.Retries != 1 || stats.Activated != 1 {
		t.Fatalf("stats = %+v, want one retry and one delivery", stats)
	}
}

func TestMailAdvanceActivatesDueMail(t *testing.T) {
	queue := impl.NewMailDeliveryQueue(mailTestConfig())
	mustAcceptMail(t, queue, impl.MailEnvelope{MailID: "mail-1", Recipient: "luca", Attachments: 1})
	mustAcceptMail(t, queue, impl.MailEnvelope{MailID: "mail-2", Recipient: "nova", Attachments: 1})
	if _, err := queue.Fail("mail-1"); err != nil {
		t.Fatalf("Fail(mail-1) failed: %v", err)
	}

	early, err := queue.Advance(2)
	if err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}
	if early.Clock != 2 || early.Activated != 0 || early.Buckets != 0 {
		t.Fatalf("Advance(2) = %+v, want no retry due yet", early)
	}
	if _, err := queue.Fail("mail-2"); err != nil {
		t.Fatalf("Fail(mail-2) failed: %v", err)
	}
	first, err := queue.Advance(3)
	if err != nil {
		t.Fatalf("Advance(3) failed: %v", err)
	}
	if first.Clock != 3 || first.Activated != 1 || first.Buckets != 1 {
		t.Fatalf("Advance(3) = %+v, want only the first retry activated", first)
	}
	second, err := queue.Advance(5)
	if err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if second.Clock != 5 || second.Activated != 1 || second.Buckets != 1 {
		t.Fatalf("Advance(5) = %+v, want the second retry activated", second)
	}
	mustDeliverMail(t, queue, "mail-1")
	mustDeliverMail(t, queue, "mail-2")
	if queue.QueuedCount() != 0 || queue.DeliveredCount() != 2 {
		t.Fatalf("counts = queued %d delivered %d, want both mails delivered",
			queue.QueuedCount(), queue.DeliveredCount())
	}
	if got := queue.Stats().Advanced; got != 3 {
		t.Fatalf("Stats().Advanced = %d, want 3 accepted advances", got)
	}
}

func TestMailAcceptRejectsDuplicateAndInvalid(t *testing.T) {
	queue := impl.NewMailDeliveryQueue(mailTestConfig())
	mustAcceptMail(t, queue, impl.MailEnvelope{MailID: "mail-1", Recipient: "nova", Attachments: 1})

	if _, err := queue.Accept(impl.MailEnvelope{MailID: "mail-1", Recipient: "nova", Attachments: 1}); !errors.Is(err, impl.ErrMailExists) {
		t.Fatalf("Accept(duplicate) = %v, want %v", err, impl.ErrMailExists)
	}
	if _, err := queue.Accept(impl.MailEnvelope{MailID: "", Recipient: "nova"}); !errors.Is(err, impl.ErrInvalidMail) {
		t.Fatalf("Accept(empty mail) = %v, want %v", err, impl.ErrInvalidMail)
	}
	if _, err := queue.Accept(impl.MailEnvelope{MailID: "MAIL ONE", Recipient: "nova"}); !errors.Is(err, impl.ErrInvalidMail) {
		t.Fatalf("Accept(bad mail) = %v, want %v", err, impl.ErrInvalidMail)
	}
	if _, err := queue.Accept(impl.MailEnvelope{MailID: "mail-2", Recipient: ""}); !errors.Is(err, impl.ErrInvalidRecipient) {
		t.Fatalf("Accept(empty recipient) = %v, want %v", err, impl.ErrInvalidRecipient)
	}
	if _, err := queue.Accept(impl.MailEnvelope{MailID: "mail-2", Recipient: "nova", Attachments: -1}); !errors.Is(err, impl.ErrInvalidAttachment) {
		t.Fatalf("Accept(negative attachments) = %v, want %v", err, impl.ErrInvalidAttachment)
	}
	stats := queue.Stats()
	if stats.Accepted != 1 || stats.Duplicates != 1 || stats.Invalid != 4 || stats.Tracked != 1 {
		t.Fatalf("stats = %+v, want one accepted, one duplicate and four invalid attempts", stats)
	}
}

func TestMailDeliverRejectsDeliveredAndUnknown(t *testing.T) {
	queue := impl.NewMailDeliveryQueue(mailTestConfig())
	if _, err := queue.Deliver("mail-9"); !errors.Is(err, impl.ErrMailUnknown) {
		t.Fatalf("Deliver(unknown) = %v, want %v", err, impl.ErrMailUnknown)
	}
	mustAcceptMail(t, queue, impl.MailEnvelope{MailID: "mail-1", Recipient: "nova", Attachments: 1})
	mustDeliverMail(t, queue, "mail-1")
	if _, err := queue.Deliver("mail-1"); !errors.Is(err, impl.ErrMailDelivered) {
		t.Fatalf("Deliver(delivered) = %v, want %v", err, impl.ErrMailDelivered)
	}
	stats := queue.Stats()
	if stats.Deliveries != 1 || stats.DeliveryRejects != 2 || stats.Delivered != 1 {
		t.Fatalf("stats = %+v, want one delivery and two rejects", stats)
	}
}

func TestMailDeliverRejectsNotDueAndRetireUnknown(t *testing.T) {
	queue := impl.NewMailDeliveryQueue(mailTestConfig())
	mustAcceptMail(t, queue, impl.MailEnvelope{MailID: "mail-1", Recipient: "nova", Attachments: 1})
	if _, err := queue.Fail("mail-1"); err != nil {
		t.Fatalf("Fail() failed: %v", err)
	}
	if _, err := queue.Deliver("mail-1"); !errors.Is(err, impl.ErrMailNotDue) {
		t.Fatalf("Deliver(not due) = %v, want %v", err, impl.ErrMailNotDue)
	}
	if _, err := queue.Retire("mail-9"); !errors.Is(err, impl.ErrMailUnknown) {
		t.Fatalf("Retire(unknown) = %v, want %v", err, impl.ErrMailUnknown)
	}
	if _, err := queue.DueAt("mail-9"); !errors.Is(err, impl.ErrMailUnknown) {
		t.Fatalf("DueAt(unknown) = %v, want %v", err, impl.ErrMailUnknown)
	}
	if got := queue.Stats().DeliveryRejects; got != 1 {
		t.Fatalf("Stats().DeliveryRejects = %d, want 1", got)
	}
	if got := queue.TrackedCount(); got != 1 {
		t.Fatalf("TrackedCount() = %d, want the rejected retire to change nothing", got)
	}
}

func TestMailCapacityRejectsAndRetireFrees(t *testing.T) {
	cfg := mailTestConfig()
	cfg.MaxTracked = 3
	queue := impl.NewMailDeliveryQueue(cfg)
	mustAcceptMail(t, queue, impl.MailEnvelope{MailID: "mail-1", Recipient: "luca", Attachments: 1})
	mustAcceptMail(t, queue, impl.MailEnvelope{MailID: "mail-2", Recipient: "nova", Attachments: 1})
	mustAcceptMail(t, queue, impl.MailEnvelope{MailID: "mail-3", Recipient: "luca", Attachments: 1})

	if _, err := queue.Accept(impl.MailEnvelope{MailID: "mail-4", Recipient: "nova", Attachments: 1}); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("Accept(over capacity) = %v, want %v", err, impl.ErrCapacity)
	}
	mustDeliverMail(t, queue, "mail-1")
	stamp, err := queue.Retire("mail-1")
	if err != nil {
		t.Fatalf("Retire() failed: %v", err)
	}
	if stamp.MailID != "mail-1" || stamp.Recipient != "luca" || stamp.State != impl.MailDelivered {
		t.Fatalf("Retire() = %+v, want the delivered mail-1", stamp)
	}
	if got := queue.TrackedCount(); got != 2 {
		t.Fatalf("TrackedCount() after retire = %d, want 2", got)
	}
	fourth := mustAcceptMail(t, queue, impl.MailEnvelope{MailID: "mail-4", Recipient: "nova", Attachments: 1})
	if fourth.Sequence != 4 {
		t.Fatalf("fourth accept = %+v, want sequence 4", fourth)
	}
	compacted, err := queue.Compact()
	if err != nil {
		t.Fatalf("Compact() failed: %v", err)
	}
	if compacted.Freed != 1 || compacted.Remaining != 0 || compacted.Tracked != 3 {
		t.Fatalf("Compact() = %+v, want one retired shell freed", compacted)
	}
	if got := queue.Capacity(); got != 3 {
		t.Fatalf("Capacity() = %d, want 3", got)
	}
	if got := queue.Stats().Compactions; got != 1 {
		t.Fatalf("Stats().Compactions = %d, want 1", got)
	}
}

func TestMailMailboxCapEnforced(t *testing.T) {
	cfg := mailTestConfig()
	cfg.MailboxCap = 3
	queue := impl.NewMailDeliveryQueue(cfg)
	for i := 1; i <= 4; i++ {
		mustAcceptMail(t, queue, impl.MailEnvelope{MailID: fmt.Sprintf("mail-%d", i), Recipient: "nova", Attachments: 1})
	}
	for i := 1; i <= 3; i++ {
		mustDeliverMail(t, queue, fmt.Sprintf("mail-%d", i))
	}
	if _, err := queue.Deliver("mail-4"); !errors.Is(err, impl.ErrMailboxFull) {
		t.Fatalf("Deliver(full mailbox) = %v, want %v", err, impl.ErrMailboxFull)
	}
	if _, err := queue.Retire("mail-1"); err != nil {
		t.Fatalf("Retire(mail-1) failed: %v", err)
	}
	result := mustDeliverMail(t, queue, "mail-4")
	if result.MailboxSize != 3 {
		t.Fatalf("delivery after retire = %+v, want a full mailbox of three", result)
	}
	mailbox, err := queue.Mailbox("nova", 10)
	if err != nil {
		t.Fatalf("Mailbox() failed: %v", err)
	}
	want := []impl.MailboxEntry{
		{MailID: "mail-2", Attempts: 1, DeliveredAt: 0, Attachments: 1},
		{MailID: "mail-3", Attempts: 1, DeliveredAt: 0, Attachments: 1},
		{MailID: "mail-4", Attempts: 1, DeliveredAt: 0, Attachments: 1},
	}
	if !reflect.DeepEqual(mailbox, want) {
		t.Fatalf("Mailbox() = %+v, want %+v", mailbox, want)
	}
	stats := queue.Stats()
	if stats.Deliveries != 4 || stats.DeliveryRejects != 1 || stats.Retired != 1 {
		t.Fatalf("stats = %+v, want four deliveries, one reject and one retire", stats)
	}
}

func TestMailSnapshotRestoreKeepsQueueAndMailboxes(t *testing.T) {
	queue := impl.NewMailDeliveryQueue(mailTestConfig())
	mustAcceptMail(t, queue, impl.MailEnvelope{MailID: "mail-1", Recipient: "nova", Attachments: 1})
	mustAcceptMail(t, queue, impl.MailEnvelope{MailID: "mail-2", Recipient: "nova", Attachments: 2})
	mustDeliverMail(t, queue, "mail-1")
	if _, err := queue.Fail("mail-2"); err != nil {
		t.Fatalf("Fail(mail-2) failed: %v", err)
	}

	snapshot, err := queue.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}
	if _, err := queue.Advance(3); err != nil {
		t.Fatalf("Advance(3) failed: %v", err)
	}
	mustDeliverMail(t, queue, "mail-2")
	mustAcceptMail(t, queue, impl.MailEnvelope{MailID: "mail-3", Recipient: "luca", Attachments: 1})
	if _, err := queue.Retire("mail-1"); err != nil {
		t.Fatalf("Retire(mail-1) failed: %v", err)
	}

	if err := queue.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := queue.Clock(); got != 0 {
		t.Fatalf("Clock() after restore = %d, want 0", got)
	}
	if count := queue.TrackedCount(); count != 2 {
		t.Fatalf("TrackedCount() after restore = %d, want 2", count)
	}
	if _, err := queue.Status("mail-3"); !errors.Is(err, impl.ErrMailUnknown) {
		t.Fatalf("Status(mail-3) after restore = %v, want unknown", err)
	}
	first, err := queue.Status("mail-1")
	if err != nil {
		t.Fatalf("Status(mail-1) after restore failed: %v", err)
	}
	wantFirst := impl.MailStamp{
		MailID:      "mail-1",
		Recipient:   "nova",
		Attachments: 1,
		Sequence:    1,
		State:       impl.MailDelivered,
		Attempts:    1,
		DueAt:       0,
		DeliveredAt: 0,
	}
	if first != wantFirst {
		t.Fatalf("mail-1 after restore = %+v, want %+v", first, wantFirst)
	}
	second, err := queue.Status("mail-2")
	if err != nil {
		t.Fatalf("Status(mail-2) after restore failed: %v", err)
	}
	wantSecond := impl.MailStamp{
		MailID:      "mail-2",
		Recipient:   "nova",
		Attachments: 2,
		Sequence:    2,
		State:       impl.MailRetrying,
		Attempts:    1,
		DueAt:       3,
		DeliveredAt: 0,
	}
	if second != wantSecond {
		t.Fatalf("mail-2 after restore = %+v, want %+v", second, wantSecond)
	}
	mailbox, err := queue.Mailbox("nova", 10)
	if err != nil {
		t.Fatalf("Mailbox() after restore failed: %v", err)
	}
	wantBox := []impl.MailboxEntry{{MailID: "mail-1", Attempts: 1, DeliveredAt: 0, Attachments: 1}}
	if !reflect.DeepEqual(mailbox, wantBox) {
		t.Fatalf("Mailbox() after restore = %+v, want %+v", mailbox, wantBox)
	}
	if queue.QueuedCount() != 0 || queue.DeliveredCount() != 1 {
		t.Fatalf("counts = queued %d delivered %d, want one delivered and one retrying",
			queue.QueuedCount(), queue.DeliveredCount())
	}
	if _, err := queue.Advance(3); err != nil {
		t.Fatalf("Advance(3) after restore failed: %v", err)
	}
	result := mustDeliverMail(t, queue, "mail-2")
	if result.Attempt != 2 || result.MailboxSize != 2 || result.Clock != 3 {
		t.Fatalf("delivery after restore = %+v, want the restored retry to continue", result)
	}
	stats := queue.Stats()
	if stats.Restores != 1 || stats.Deliveries != 2 || stats.Retries != 1 {
		t.Fatalf("stats = %+v, want one restore and the restored deliveries", stats)
	}
	if err := queue.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if got := queue.Clock(); got != 3 {
		t.Fatalf("Clock() after broken restore = %d, want the previous state kept", got)
	}
}

func TestMailConcurrentDistinctDeliveries(t *testing.T) {
	queue := impl.NewMailDeliveryQueue(mailTestConfig())

	const workers = 32
	for i := 0; i < workers; i++ {
		mustAcceptMail(t, queue, impl.MailEnvelope{
			MailID:      fmt.Sprintf("mail-%02d", i),
			Recipient:   fmt.Sprintf("rec-%d", i%8),
			Attachments: 1,
		})
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := queue.Deliver(fmt.Sprintf("mail-%02d", i)); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent distinct delivery failed: %v", err)
	}

	stats := queue.Stats()
	if stats.Deliveries != workers || stats.Queued != 0 || stats.Delivered != workers || stats.Tracked != workers {
		t.Fatalf("stats = %+v, want %d independent deliveries", stats, workers)
	}
	for i := 0; i < workers; i++ {
		status, err := queue.Status(fmt.Sprintf("mail-%02d", i))
		if err != nil {
			t.Fatalf("Status(mail-%02d) failed: %v", i, err)
		}
		if status.State != impl.MailDelivered || status.Attempts != 1 {
			t.Fatalf("status = %+v, want one delivery per mail", status)
		}
	}
	for r := 0; r < 8; r++ {
		report, err := queue.RecipientReport(fmt.Sprintf("rec-%d", r))
		if err != nil {
			t.Fatalf("RecipientReport(rec-%d) failed: %v", r, err)
		}
		if report.Queued != 0 || report.Delivered != 4 || report.Attachments != 4 {
			t.Fatalf("RecipientReport(rec-%d) = %+v, want four delivered attachments", r, report)
		}
	}
	recent, err := queue.RecentDeliveries(5)
	if err != nil {
		t.Fatalf("RecentDeliveries() failed: %v", err)
	}
	if len(recent) != 5 {
		t.Fatalf("RecentDeliveries(5) = %d entries, want 5", len(recent))
	}
}
