package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-c2-beacon-jitter"
)

func testBeaconConfig() impl.Config {
	return impl.Config{
		MaxBeacons:    4,
		MaxTasks:      8,
		MaxTaskMemory: 3,
		MinSleepTicks: 2,
		MaxSleepTicks: 3,
		MaxJitter:     3,
		MaxScan:       2,
	}
}

func newBroker(t *testing.T) *impl.BeaconTaskBroker {
	t.Helper()
	return impl.NewBeaconTaskBroker(testBeaconConfig())
}

func registerBeacon(t *testing.T, broker *impl.BeaconTaskBroker, beacon string) impl.BeaconView {
	t.Helper()
	view, err := broker.RegisterBeacon(beacon)
	if err != nil {
		t.Fatalf("RegisterBeacon(%s): %v", beacon, err)
	}
	return view
}

func queueTask(t *testing.T, broker *impl.BeaconTaskBroker, beacon, task, payload string) impl.TaskView {
	t.Helper()
	view, err := broker.QueueTask(beacon, task, payload)
	if err != nil {
		t.Fatalf("QueueTask(%s, %s): %v", beacon, task, err)
	}
	return view
}

func checkIn(t *testing.T, broker *impl.BeaconTaskBroker, beacon string, epoch uint64) impl.CheckInReceipt {
	t.Helper()
	receipt, err := broker.CheckIn(beacon, epoch)
	if err != nil {
		t.Fatalf("CheckIn(%s, %d): %v", beacon, epoch, err)
	}
	return receipt
}

func consumeTask(t *testing.T, broker *impl.BeaconTaskBroker, beacon, task string, epoch uint64) impl.ConsumeReceipt {
	t.Helper()
	receipt, err := broker.MarkConsumed(beacon, task, epoch)
	if err != nil {
		t.Fatalf("MarkConsumed(%s, %s, %d): %v", beacon, task, epoch, err)
	}
	return receipt
}

func wantBeaconNames(t *testing.T, what string, got, want []string) {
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

func TestNewBrokerReportsEmptyState(t *testing.T) {
	broker := impl.NewBeaconTaskBroker(testBeaconConfig())
	if got := broker.Config(); got != testBeaconConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testBeaconConfig())
	}
	if got := broker.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := broker.BeaconCount(); got != 0 {
		t.Fatalf("BeaconCount() = %d, want 0", got)
	}
	wantBeaconNames(t, "Beacons()", broker.Beacons(), nil)
	if view, ok := broker.Beacon("b1"); ok || view.Beacon != "" {
		t.Fatalf("Beacon(b1) = %+v/%v, want an unknown beacon", view, ok)
	}
	if view, ok := broker.Task("b1", "t1"); ok || view.Task != "" {
		t.Fatalf("Task(b1, t1) = %+v/%v, want an unknown task", view, ok)
	}
	if got := broker.Tasks("b1"); len(got) != 0 {
		t.Fatalf("Tasks(b1) = %v, want none", got)
	}
	if got := broker.PendingTasks("b1"); got != 0 {
		t.Fatalf("PendingTasks(b1) = %d, want 0", got)
	}
	if got := broker.TaskMemory("b1"); got != 0 {
		t.Fatalf("TaskMemory(b1) = %d, want 0", got)
	}
	if view, ok := broker.SleepWindow("b1"); ok || view.Beacon != "" {
		t.Fatalf("SleepWindow(b1) = %+v/%v, want no window", view, ok)
	}
	if got := broker.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := broker.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := broker.LastCheckIn(); got != (impl.CheckInReceipt{}) {
		t.Fatalf("LastCheckIn() = %+v, want zero", got)
	}
	if got := broker.LastConsume(); got != (impl.ConsumeReceipt{}) {
		t.Fatalf("LastConsume() = %+v, want zero", got)
	}
	if got := broker.LastRotate(); got != (impl.RotateReceipt{}) {
		t.Fatalf("LastRotate() = %+v, want zero", got)
	}
	if got := broker.LastSweep(); got != (impl.SweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate() on an empty broker: %v", err)
	}
}

func TestConfigureAcceptsShrink(t *testing.T) {
	broker := newBroker(t)
	registerBeacon(t, broker, "b1")
	registerBeacon(t, broker, "b2")
	queueTask(t, broker, "b1", "t1", "p1")
	queueTask(t, broker, "b1", "t2", "p2")
	shrink := impl.Config{
		MaxBeacons:    1,
		MaxTasks:      1,
		MaxTaskMemory: 1,
		MinSleepTicks: 1,
		MaxSleepTicks: 2,
		MaxJitter:     1,
		MaxScan:       2,
	}
	if err := broker.Configure(shrink); err != nil {
		t.Fatalf("Configure(%+v) above the live state: %v", shrink, err)
	}
	if got := broker.Config(); got != shrink {
		t.Fatalf("Config() = %+v, want %+v", got, shrink)
	}
	if got := broker.BeaconCount(); got != 2 {
		t.Fatalf("BeaconCount() after the shrink = %d, want the two beacons kept", got)
	}
	if got := broker.Tasks("b1"); len(got) != 2 {
		t.Fatalf("Tasks(b1) after the shrink = %v, want the two tasks kept", got)
	}
	if _, err := broker.QueueTask("b1", "t3", "p3"); !errors.Is(err, impl.ErrTaskLimit) {
		t.Fatalf("QueueTask above the shrunk task bound = %v, want ErrTaskLimit", err)
	}
	if _, err := broker.RegisterBeacon("b3"); !errors.Is(err, impl.ErrBeaconLimit) {
		t.Fatalf("RegisterBeacon above the shrunk beacon bound = %v, want ErrBeaconLimit", err)
	}
	if got := broker.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5 after two registrations, two queues and one configure", got)
	}
	stats := broker.Stats()
	if stats.Registered != 2 || stats.Queued != 2 || stats.Rejected != 2 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want two registrations, two queues and two rejections", stats)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	broker := newBroker(t)
	if err := broker.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	broken := []impl.Config{}
	for index := 0; index < 7; index++ {
		cfg := testBeaconConfig()
		switch index {
		case 0:
			cfg.MaxBeacons = -1
		case 1:
			cfg.MaxTasks = -1
		case 2:
			cfg.MaxTaskMemory = -1
		case 3:
			cfg.MinSleepTicks = 0
		case 4:
			cfg.MaxSleepTicks = 0
		case 5:
			cfg.MaxJitter = 0
		case 6:
			cfg.MaxScan = -1
		}
		broken = append(broken, cfg)
	}
	broken = append(broken, impl.Config{
		MaxBeacons:    4,
		MaxTasks:      8,
		MaxTaskMemory: 3,
		MinSleepTicks: 4,
		MaxSleepTicks: 2,
		MaxJitter:     3,
		MaxScan:       2,
	})
	for index, cfg := range broken {
		if err := broker.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(broken %d) = %v, want ErrConfig", index, err)
		}
	}
	if got := broker.Config(); got != testBeaconConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	if got := broker.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 0", got)
	}
	if got := broker.Stats().Rejected; got != 9 {
		t.Fatalf("Stats().Rejected = %d, want 9", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterBeaconAndPlanWake(t *testing.T) {
	broker := newBroker(t)
	first := registerBeacon(t, broker, "b1")
	if first != (impl.BeaconView{
		Beacon: "b1", KeyEpoch: 1, SleepTicks: 2, Jitter: 1, Revision: 1,
	}) {
		t.Fatalf("RegisterBeacon(b1) = %+v, want the first epoch and the shortest window", first)
	}
	window, err := broker.SetSleepWindow("b1", 3, 2)
	if err != nil {
		t.Fatalf("SetSleepWindow(b1): %v", err)
	}
	if window != (impl.WindowView{Beacon: "b1", SleepTicks: 3, Jitter: 2, Revision: 2}) {
		t.Fatalf("SetSleepWindow(b1) = %+v, want a three-tick window with jitter two", window)
	}
	if got, ok := broker.SleepWindow("b1"); !ok || got != window {
		t.Fatalf("SleepWindow(b1) = %+v/%v, want %+v", got, ok, window)
	}
	wake, err := broker.PlanWake("b1", 1)
	if err != nil {
		t.Fatalf("PlanWake(b1, 1): %v", err)
	}
	if wake != (impl.WindowView{Beacon: "b1", SleepTicks: 3, Jitter: 2, NextTick: 4, Revision: 3}) {
		t.Fatalf("PlanWake(b1, 1) = %+v, want the next wake at tick 4", wake)
	}
	if view, ok := broker.Beacon("b1"); !ok || view.LastTick != 1 || view.SleepTicks != 3 {
		t.Fatalf("Beacon(b1) after the wake plan = %+v/%v, want the window and the last tick", view, ok)
	}
	if _, err := broker.RegisterBeacon("b1"); !errors.Is(err, impl.ErrDuplicateBeacon) {
		t.Fatalf("repeated RegisterBeacon = %v, want ErrDuplicateBeacon", err)
	}
	registerBeacon(t, broker, "b2")
	registerBeacon(t, broker, "b3")
	registerBeacon(t, broker, "b4")
	if _, err := broker.RegisterBeacon("b5"); !errors.Is(err, impl.ErrBeaconLimit) {
		t.Fatalf("RegisterBeacon past the table = %v, want ErrBeaconLimit", err)
	}
	wantBeaconNames(t, "Beacons()", broker.Beacons(), []string{"b1", "b2", "b3", "b4"})
	stats := broker.Stats()
	if stats.Registered != 4 || stats.Rejected != 2 || stats.Beacons != 4 {
		t.Fatalf("Stats() = %+v, want four registrations and two rejections", stats)
	}
	if got := broker.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestQueueTaskBindsEpochAndDelivers(t *testing.T) {
	broker := newBroker(t)
	registerBeacon(t, broker, "b1")
	first := queueTask(t, broker, "b1", "t1", "p1")
	if first != (impl.TaskView{
		Beacon: "b1", Task: "t1", Payload: "p1", Epoch: 1, State: impl.TaskPending, Revision: 2,
	}) {
		t.Fatalf("QueueTask(b1, t1) = %+v, want the first epoch and a pending state", first)
	}
	queueTask(t, broker, "b1", "t2", "p2")
	if got := broker.Tasks("b1"); !slices.Equal(got, []impl.TaskView{
		{Beacon: "b1", Task: "t1", Payload: "p1", Epoch: 1, State: impl.TaskPending, Revision: 2},
		{Beacon: "b1", Task: "t2", Payload: "p2", Epoch: 1, State: impl.TaskPending, Revision: 3},
	}) {
		t.Fatalf("Tasks(b1) = %+v, want both pending tasks in order", got)
	}
	if got := broker.PendingTasks("b1"); got != 2 {
		t.Fatalf("PendingTasks(b1) = %d, want 2", got)
	}
	receipt := checkIn(t, broker, "b1", 1)
	if receipt != (impl.CheckInReceipt{
		Beacon: "b1", Task: "t1", Payload: "p1", Epoch: 1, Delivery: 1, Pending: 1, Leased: 1, Revision: 4,
	}) {
		t.Fatalf("CheckIn(b1, 1) = %+v, want the oldest task leased", receipt)
	}
	if view, ok := broker.Task("b1", "t1"); !ok || view.State != impl.TaskLeased || view.Delivery != 1 {
		t.Fatalf("Task(b1, t1) = %+v/%v, want the leased task", view, ok)
	}
	consumed := consumeTask(t, broker, "b1", "t1", 1)
	if consumed != (impl.ConsumeReceipt{
		Beacon: "b1", Task: "t1", Epoch: 1, Consumed: 1, Memory: 1, Revision: 5,
	}) {
		t.Fatalf("MarkConsumed(b1, t1, 1) = %+v, want the first consumption", consumed)
	}
	second := checkIn(t, broker, "b1", 1)
	if second != (impl.CheckInReceipt{
		Beacon: "b1", Task: "t2", Payload: "p2", Epoch: 1, Delivery: 2, Pending: 0, Leased: 1, Revision: 6,
	}) {
		t.Fatalf("CheckIn(b1, 1) = %+v, want the second task leased", second)
	}
	if got := broker.Summary(); got != (impl.Summary{
		Beacons: 1, Pending: 0, Leased: 1, Consumed: 1, Memory: 2, Revision: 6,
	}) {
		t.Fatalf("Summary() = %+v, want one consumed and one leased task", got)
	}
	stats := broker.Stats()
	if stats.Queued != 2 || stats.Delivered != 2 || stats.Consumed != 1 || stats.Beacons != 1 {
		t.Fatalf("Stats() = %+v, want two deliveries and one consumption", stats)
	}
	if got := broker.LastCheckIn(); got != second {
		t.Fatalf("LastCheckIn() = %+v, want %+v", got, second)
	}
	if got := broker.LastConsume(); got != consumed {
		t.Fatalf("LastConsume() = %+v, want %+v", got, consumed)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRotateSessionKeyAdvancesEpoch(t *testing.T) {
	broker := newBroker(t)
	registerBeacon(t, broker, "b1")
	queueTask(t, broker, "b1", "t1", "p1")
	checkIn(t, broker, "b1", 1)
	consumeTask(t, broker, "b1", "t1", 1)
	rotated, err := broker.RotateSessionKey("b1")
	if err != nil {
		t.Fatalf("RotateSessionKey(b1): %v", err)
	}
	if rotated != (impl.RotateReceipt{Beacon: "b1", Epoch: 2, Expired: 0, Revision: 5}) {
		t.Fatalf("RotateSessionKey(b1) = %+v, want the second epoch", rotated)
	}
	if view, ok := broker.Beacon("b1"); !ok || view.KeyEpoch != 2 {
		t.Fatalf("Beacon(b1) after the rotation = %+v/%v, want epoch 2", view, ok)
	}
	next := queueTask(t, broker, "b1", "t2", "p2")
	if next.Epoch != 2 {
		t.Fatalf("QueueTask after the rotation = %+v, want epoch 2", next)
	}
	receipt := checkIn(t, broker, "b1", 2)
	if receipt != (impl.CheckInReceipt{
		Beacon: "b1", Task: "t2", Payload: "p2", Epoch: 2, Delivery: 2, Pending: 0, Leased: 1, Revision: 7,
	}) {
		t.Fatalf("CheckIn(b1, 2) = %+v, want the task of the second epoch", receipt)
	}
	if _, err := broker.CheckIn("b1", 1); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("CheckIn with the retired epoch = %v, want ErrStaleEpoch", err)
	}
	if got := broker.LastRotate(); got != rotated {
		t.Fatalf("LastRotate() = %+v, want %+v", got, rotated)
	}
	if got := broker.Stats().Rotations; got != 1 {
		t.Fatalf("Stats().Rotations = %d, want 1", got)
	}
	if got := broker.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRequeueReturnsLeaseToQueue(t *testing.T) {
	broker := newBroker(t)
	registerBeacon(t, broker, "b1")
	queueTask(t, broker, "b1", "t1", "p1")
	queueTask(t, broker, "b1", "t2", "p2")
	checkIn(t, broker, "b1", 1)
	returned, err := broker.RequeueTask("b1", "t1")
	if err != nil {
		t.Fatalf("RequeueTask(b1, t1): %v", err)
	}
	if returned != (impl.TaskView{
		Beacon: "b1", Task: "t1", Payload: "p1", Epoch: 1, State: impl.TaskPending, Delivery: 1, Revision: 5,
	}) {
		t.Fatalf("RequeueTask(b1, t1) = %+v, want the lease released", returned)
	}
	if view, ok := broker.Beacon("b1"); !ok || view.Pending != 2 || view.Leased != 0 {
		t.Fatalf("Beacon(b1) after the requeue = %+v/%v, want two pending and no lease", view, ok)
	}
	again := checkIn(t, broker, "b1", 1)
	if again.Task != "t1" || again.Delivery != 2 || again.Revision != 6 {
		t.Fatalf("CheckIn after the requeue = %+v, want the same task delivered again", again)
	}
	if got := broker.Stats().Requeued; got != 1 {
		t.Fatalf("Stats().Requeued = %d, want 1", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedBeacons(t *testing.T) {
	broker := newBroker(t)
	if _, err := broker.RegisterBeacon(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterBeacon with an empty name = %v, want ErrArgument", err)
	}
	registerBeacon(t, broker, "b1")
	if _, err := broker.RegisterBeacon("b1"); !errors.Is(err, impl.ErrDuplicateBeacon) {
		t.Fatalf("repeated RegisterBeacon = %v, want ErrDuplicateBeacon", err)
	}
	registerBeacon(t, broker, "b2")
	registerBeacon(t, broker, "b3")
	registerBeacon(t, broker, "b4")
	if _, err := broker.RegisterBeacon("b5"); !errors.Is(err, impl.ErrBeaconLimit) {
		t.Fatalf("RegisterBeacon past the table = %v, want ErrBeaconLimit", err)
	}
	if _, err := broker.CheckIn("ghost", 1); !errors.Is(err, impl.ErrUnknownBeacon) {
		t.Fatalf("CheckIn for an unknown beacon = %v, want ErrUnknownBeacon", err)
	}
	if _, err := broker.RotateSessionKey("ghost"); !errors.Is(err, impl.ErrUnknownBeacon) {
		t.Fatalf("RotateSessionKey for an unknown beacon = %v, want ErrUnknownBeacon", err)
	}
	if _, err := broker.SetSleepWindow("ghost", 2, 1); !errors.Is(err, impl.ErrUnknownBeacon) {
		t.Fatalf("SetSleepWindow for an unknown beacon = %v, want ErrUnknownBeacon", err)
	}
	if view, ok := broker.SleepWindow("ghost"); ok || view.Beacon != "" {
		t.Fatalf("SleepWindow(ghost) = %+v/%v, want no window", view, ok)
	}
	if got := broker.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := broker.BeaconCount(); got != 4 {
		t.Fatalf("BeaconCount() = %d, want 4", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedTasks(t *testing.T) {
	broker := newBroker(t)
	registerBeacon(t, broker, "b1")
	if _, err := broker.QueueTask("b1", "", "p1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("QueueTask with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := broker.QueueTask("b1", "t1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("QueueTask with an empty payload = %v, want ErrArgument", err)
	}
	if _, err := broker.QueueTask("ghost", "t1", "p1"); !errors.Is(err, impl.ErrUnknownBeacon) {
		t.Fatalf("QueueTask for an unknown beacon = %v, want ErrUnknownBeacon", err)
	}
	queueTask(t, broker, "b1", "t1", "p1")
	if _, err := broker.QueueTask("b1", "t1", "p2"); !errors.Is(err, impl.ErrDuplicateTask) {
		t.Fatalf("repeated QueueTask = %v, want ErrDuplicateTask", err)
	}
	if view, ok := broker.Task("b1", "ghost"); ok || view.Task != "" {
		t.Fatalf("Task(b1, ghost) = %+v/%v, want an unknown task", view, ok)
	}
	if got := broker.Tasks("b1"); len(got) != 1 || got[0].Task != "t1" {
		t.Fatalf("Tasks(b1) = %+v, want the accepted task only", got)
	}
	if got := broker.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedLeases(t *testing.T) {
	broker := newBroker(t)
	registerBeacon(t, broker, "b1")
	queueTask(t, broker, "b1", "t1", "p1")
	if _, err := broker.MarkConsumed("b1", "t1", 1); !errors.Is(err, impl.ErrNotLeased) {
		t.Fatalf("MarkConsumed without a lease = %v, want ErrNotLeased", err)
	}
	if _, err := broker.RequeueTask("b1", "t1"); !errors.Is(err, impl.ErrNotLeased) {
		t.Fatalf("RequeueTask without a lease = %v, want ErrNotLeased", err)
	}
	if _, err := broker.MarkConsumed("b1", "ghost", 1); !errors.Is(err, impl.ErrUnknownTask) {
		t.Fatalf("MarkConsumed for an unknown task = %v, want ErrUnknownTask", err)
	}
	if _, err := broker.CheckIn("b1", 2); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("CheckIn with a future epoch = %v, want ErrStaleEpoch", err)
	}
	checkIn(t, broker, "b1", 1)
	if _, err := broker.CheckIn("b1", 1); !errors.Is(err, impl.ErrNoTask) {
		t.Fatalf("CheckIn without a pending task = %v, want ErrNoTask", err)
	}
	if _, err := broker.MarkConsumed("b1", "t1", 2); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("MarkConsumed with a future epoch = %v, want ErrStaleEpoch", err)
	}
	consumeTask(t, broker, "b1", "t1", 1)
	if _, err := broker.MarkConsumed("b1", "t1", 1); !errors.Is(err, impl.ErrTaskConsumed) {
		t.Fatalf("repeated MarkConsumed = %v, want ErrTaskConsumed", err)
	}
	if _, err := broker.RequeueTask("b1", "t1"); !errors.Is(err, impl.ErrTaskConsumed) {
		t.Fatalf("RequeueTask after consumption = %v, want ErrTaskConsumed", err)
	}
	if got := broker.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if got := broker.Stats().Consumed; got != 1 {
		t.Fatalf("Stats().Consumed = %d, want 1", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTaskMemoryBudgetRejectsReplay(t *testing.T) {
	cfg := testBeaconConfig()
	cfg.MaxTaskMemory = 3
	cfg.MaxScan = 2
	broker := impl.NewBeaconTaskBroker(cfg)
	registerBeacon(t, broker, "b1")
	for _, task := range []string{"t1", "t2", "t3"} {
		queueTask(t, broker, "b1", task, "payload-"+task)
		checkIn(t, broker, "b1", 1)
		consumeTask(t, broker, "b1", task, 1)
	}
	if got := broker.TaskMemory("b1"); got != 3 {
		t.Fatalf("TaskMemory(b1) = %d, want the three receipts", got)
	}
	if _, err := broker.QueueTask("b1", "t4", "p4"); !errors.Is(err, impl.ErrTaskMemory) {
		t.Fatalf("QueueTask with a full receipt memory = %v, want ErrTaskMemory", err)
	}
	if _, err := broker.MarkConsumed("b1", "t1", 1); !errors.Is(err, impl.ErrTaskConsumed) {
		t.Fatalf("consumption of a retained task = %v, want ErrTaskConsumed", err)
	}
	report, err := broker.SweepTasks("b1")
	if err != nil {
		t.Fatalf("SweepTasks(b1): %v", err)
	}
	if report != (impl.SweepReport{Beacon: "b1", Swept: 1, Remaining: 2, Scanned: 2, Revision: 11}) {
		t.Fatalf("SweepTasks(b1) = %+v, want the oldest receipt compacted", report)
	}
	if got := broker.TaskMemory("b1"); got != 2 {
		t.Fatalf("TaskMemory(b1) after the sweep = %d, want 2", got)
	}
	if _, err := broker.QueueTask("b1", "t4", "p4"); err != nil {
		t.Fatalf("QueueTask after the receipt sweep: %v", err)
	}
	if got := broker.Stats().Sweeps; got != 1 {
		t.Fatalf("Stats().Sweeps = %d, want 1", got)
	}
	if got := broker.Generation(); got != 12 {
		t.Fatalf("Generation() = %d, want 12", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBeaconAndTaskQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxBeacons:    2,
		MaxTasks:      3,
		MaxTaskMemory: 4,
		MinSleepTicks: 1,
		MaxSleepTicks: 3,
		MaxJitter:     2,
		MaxScan:       2,
	}
	broker := impl.NewBeaconTaskBroker(cfg)
	registerBeacon(t, broker, "b1")
	registerBeacon(t, broker, "b2")
	if _, err := broker.RegisterBeacon("b3"); !errors.Is(err, impl.ErrBeaconLimit) {
		t.Fatalf("RegisterBeacon past the table = %v, want ErrBeaconLimit", err)
	}
	queueTask(t, broker, "b1", "t1", "p1")
	queueTask(t, broker, "b1", "t2", "p2")
	queueTask(t, broker, "b2", "t3", "p3")
	if _, err := broker.QueueTask("b1", "t4", "p4"); !errors.Is(err, impl.ErrTaskLimit) {
		t.Fatalf("QueueTask past the task table = %v, want ErrTaskLimit", err)
	}
	if got := broker.PendingTasks("b1"); got != 2 {
		t.Fatalf("PendingTasks(b1) = %d, want 2", got)
	}
	if got := broker.PendingTasks("b2"); got != 1 {
		t.Fatalf("PendingTasks(b2) = %d, want 1", got)
	}
	if got := broker.Summary(); got != (impl.Summary{Beacons: 2, Pending: 3, Leased: 0, Consumed: 0, Memory: 0, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want three pending tasks", got)
	}
	if got := broker.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsQueue(t *testing.T) {
	source := newBroker(t)
	registerBeacon(t, source, "b1")
	registerBeacon(t, source, "b2")
	if _, err := source.RotateSessionKey("b1"); err != nil {
		t.Fatalf("RotateSessionKey(b1): %v", err)
	}
	queueTask(t, source, "b1", "t1", "p1")
	queueTask(t, source, "b1", "t2", "p2")
	queueTask(t, source, "b1", "t3", "p3")
	checkIn(t, source, "b1", 2)
	consumeTask(t, source, "b1", "t1", 2)
	if _, err := source.SetSleepWindow("b2", 3, 2); err != nil {
		t.Fatalf("SetSleepWindow(b2): %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewBeaconTaskBroker(impl.Config{
		MaxBeacons:    16,
		MaxTasks:      64,
		MaxTaskMemory: 32,
		MinSleepTicks: 1,
		MaxSleepTicks: 8,
		MaxJitter:     8,
		MaxScan:       16,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testBeaconConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 10 {
		t.Fatalf("Generation() after restore = %d, want 10", got)
	}
	wantBeaconNames(t, "Beacons() after restore", fresh.Beacons(), []string{"b1", "b2"})
	if view, ok := fresh.Beacon("b1"); !ok || view != (impl.BeaconView{
		Beacon: "b1", KeyEpoch: 2, Pending: 1, Leased: 1, Consumed: 1, Memory: 1,
		SleepTicks: 2, Jitter: 1, LastTick: 0, Revision: 8,
	}) {
		t.Fatalf("Beacon(b1) after restore = %+v/%v, want the second epoch and the queue", view, ok)
	}
	if view, ok := fresh.Beacon("b2"); !ok || view.SleepTicks != 3 || view.Jitter != 2 || view.Revision != 9 {
		t.Fatalf("Beacon(b2) after restore = %+v/%v, want the sleep window", view, ok)
	}
	if view, ok := fresh.Task("b1", "t2"); !ok || view.State != impl.TaskLeased || view.Delivery != 1 {
		t.Fatalf("Task(b1, t2) after restore = %+v/%v, want the leased task", view, ok)
	}
	receipt := checkIn(t, fresh, "b1", 2)
	if receipt.Task != "t3" || receipt.Delivery != 2 || receipt.Revision != 11 {
		t.Fatalf("CheckIn after restore = %+v, want the next pending task", receipt)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	for index, payload := range [][]byte{nil, []byte("not-a-beacon-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrSnapshot", index, err)
		}
		if view, ok := fresh.Beacon("b1"); !ok || view.KeyEpoch != 2 {
			t.Fatalf("Beacon(b1) after rejected payload %d = %+v/%v, want it unchanged", index, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores after rejected payloads = %d, want 1", got)
	}
	if got := fresh.Generation(); got != 11 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 11", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoredBrokerContinuesDelivery(t *testing.T) {
	source := newBroker(t)
	registerBeacon(t, source, "b1")
	queueTask(t, source, "b1", "t1", "p1")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newBroker(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	queueTask(t, fresh, "b1", "t2", "p2")
	first := checkIn(t, fresh, "b1", 1)
	if first.Task != "t1" || first.Delivery != 1 {
		t.Fatalf("CheckIn after restore = %+v, want the restored task", first)
	}
	consumeTask(t, fresh, "b1", "t1", 1)
	second := checkIn(t, fresh, "b1", 1)
	if second.Task != "t2" || second.Delivery != 2 {
		t.Fatalf("CheckIn after restore = %+v, want the task queued after restore", second)
	}
	consumeTask(t, fresh, "b1", "t2", 1)
	if _, err := fresh.RotateSessionKey("b1"); err != nil {
		t.Fatalf("RotateSessionKey: %v", err)
	}
	queueTask(t, fresh, "b1", "t3", "p3")
	third := checkIn(t, fresh, "b1", 2)
	if third.Task != "t3" || third.Epoch != 2 || third.Delivery != 3 {
		t.Fatalf("CheckIn in the second epoch = %+v, want the third delivery", third)
	}
	if got := fresh.Summary(); got != (impl.Summary{Beacons: 1, Pending: 0, Leased: 1, Consumed: 2, Memory: 3, Revision: 11}) {
		t.Fatalf("Summary() = %+v, want two consumed tasks and one lease", got)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Queued != 3 || stats.Delivered != 3 || stats.Consumed != 2 {
		t.Fatalf("Stats() = %+v, want the restored counters plus the new work", stats)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelDeliveriesOnDistinctBeacons(t *testing.T) {
	broker := newBroker(t)
	names := []string{"b0", "b1", "b2", "b3"}
	var wg sync.WaitGroup
	failures := make(chan error, len(names))
	for _, name := range names {
		wg.Add(1)
		go func(beacon string) {
			defer wg.Done()
			if _, err := broker.RegisterBeacon(beacon); err != nil {
				failures <- err
				return
			}
			if _, err := broker.QueueTask(beacon, "task-"+beacon, "payload-"+beacon); err != nil {
				failures <- err
				return
			}
			if _, err := broker.CheckIn(beacon, 1); err != nil {
				failures <- err
				return
			}
			if _, err := broker.MarkConsumed(beacon, "task-"+beacon, 1); err != nil {
				failures <- err
			}
		}(name)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel delivery: %v", err)
	}
	for _, name := range names {
		view, ok := broker.Beacon(name)
		if !ok || view.Consumed != 1 || view.Pending != 0 || view.Leased != 0 || view.Memory != 1 {
			t.Fatalf("Beacon(%s) = %+v/%v, want one consumed task", name, view, ok)
		}
	}
	if got := broker.Generation(); got != 16 {
		t.Fatalf("Generation() = %d, want 16", got)
	}
	stats := broker.Stats()
	if stats.Registered != 4 || stats.Queued != 4 || stats.Delivered != 4 || stats.Consumed != 4 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want four parallel deliveries", stats)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
