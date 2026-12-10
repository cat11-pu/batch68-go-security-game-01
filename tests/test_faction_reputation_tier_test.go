package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-faction-reputation-tier"
)

func testFactionConfig() impl.Config {
	return impl.Config{
		MaxFactions:  4,
		MaxAccounts:  6,
		MaxTiers:     4,
		MaxExchanges: 4,
		MaxScan:      24,
	}
}

func newReputation(t *testing.T) *impl.FactionReputation {
	t.Helper()
	return impl.NewFactionReputation(testFactionConfig())
}

func declareTiers(t *testing.T, ledger *impl.FactionReputation) {
	t.Helper()
	for _, spec := range []impl.TierSpec{
		{Level: 1, Threshold: 100},
		{Level: 2, Threshold: 500},
		{Level: 3, Threshold: 800},
		{Level: 4, Threshold: 2500},
	} {
		if err := ledger.DeclareTier(spec); err != nil {
			t.Fatalf("DeclareTier(%+v): %v", spec, err)
		}
	}
}

func registerFaction(t *testing.T, ledger *impl.FactionReputation, faction string) {
	t.Helper()
	if err := ledger.RegisterFaction(faction); err != nil {
		t.Fatalf("RegisterFaction(%s): %v", faction, err)
	}
}

func enrollReputationAccount(t *testing.T, ledger *impl.FactionReputation, account string) impl.AccountView {
	t.Helper()
	view, err := ledger.Enroll(account)
	if err != nil {
		t.Fatalf("Enroll(%s): %v", account, err)
	}
	return view
}

func registerExchange(t *testing.T, ledger *impl.FactionReputation, item string, tier int32, cost int64) {
	t.Helper()
	if err := ledger.RegisterExchange(impl.ExchangeSpec{Item: item, Tier: tier, Cost: cost}); err != nil {
		t.Fatalf("RegisterExchange(%s): %v", item, err)
	}
}

func gainReputation(t *testing.T, ledger *impl.FactionReputation, account, faction string, amount int64) impl.ReputationView {
	t.Helper()
	view, err := ledger.Gain(account, faction, amount)
	if err != nil {
		t.Fatalf("Gain(%s, %s, %d): %v", account, faction, amount, err)
	}
	checkFactionScan(t, view.Scanned, ledger.Config().MaxScan)
	return view
}

func loseReputation(t *testing.T, ledger *impl.FactionReputation, account, faction string, amount int64) impl.ReputationView {
	t.Helper()
	view, err := ledger.Lose(account, faction, amount)
	if err != nil {
		t.Fatalf("Lose(%s, %s, %d): %v", account, faction, amount, err)
	}
	checkFactionScan(t, view.Scanned, ledger.Config().MaxScan)
	return view
}

func exchangeFor(t *testing.T, ledger *impl.FactionReputation, account, faction, item string) impl.ExchangeReceipt {
	t.Helper()
	receipt, err := ledger.Exchange(account, faction, item)
	if err != nil {
		t.Fatalf("Exchange(%s, %s, %s): %v", account, faction, item, err)
	}
	checkFactionScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func checkFactionScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantFactionStrings(t *testing.T, what string, got, want []string) {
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

func TestNewReputationReportsEmptyState(t *testing.T) {
	ledger := impl.NewFactionReputation(testFactionConfig())
	if got := ledger.Config(); got != testFactionConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testFactionConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.FactionCount(); got != 0 {
		t.Fatalf("FactionCount() = %d, want 0", got)
	}
	if got := ledger.AccountCount(); got != 0 {
		t.Fatalf("AccountCount() = %d, want 0", got)
	}
	if got := ledger.TierCount(); got != 0 {
		t.Fatalf("TierCount() = %d, want 0", got)
	}
	if got := ledger.ExchangeCount(); got != 0 {
		t.Fatalf("ExchangeCount() = %d, want 0", got)
	}
	if got := ledger.Factions(); len(got) != 0 {
		t.Fatalf("Factions() = %v, want none", got)
	}
	if got := ledger.Accounts(); len(got) != 0 {
		t.Fatalf("Accounts() = %v, want none", got)
	}
	if got := ledger.Tiers(); len(got) != 0 {
		t.Fatalf("Tiers() = %v, want none", got)
	}
	if got := ledger.ExchangeItems(); len(got) != 0 {
		t.Fatalf("ExchangeItems() = %v, want none", got)
	}
	if view, ok := ledger.Faction("harbor"); ok || view.Faction != "" {
		t.Fatalf("Faction(harbor) = %+v/%v, want no entry", view, ok)
	}
	if view, ok := ledger.Account("u-1"); ok || view.Account != "" {
		t.Fatalf("Account(u-1) = %+v/%v, want no entry", view, ok)
	}
	if view, ok := ledger.Tier(1); ok || view.Level != 0 {
		t.Fatalf("Tier(1) = %+v/%v, want no tier", view, ok)
	}
	if view, ok := ledger.ExchangeItem("banner"); ok || view.Item != "" {
		t.Fatalf("ExchangeItem(banner) = %+v/%v, want no item", view, ok)
	}
	if view, ok := ledger.Reputation("u-1", "harbor"); ok || view.Account != "" {
		t.Fatalf("Reputation(u-1, harbor) = %+v/%v, want no row", view, ok)
	}
	if level, ok := ledger.TierOf("u-1", "harbor"); ok || level != 0 {
		t.Fatalf("TierOf(u-1, harbor) = %d/%v, want no row", level, ok)
	}
	if got := ledger.TierMembers("harbor", 1); len(got) != 0 {
		t.Fatalf("TierMembers(harbor, 1) = %v, want none", got)
	}
	if level, ok := ledger.TopTier("harbor"); ok || level != 0 {
		t.Fatalf("TopTier(harbor) = %d/%v, want none", level, ok)
	}
	if got := ledger.Exchanges("u-1"); len(got) != 0 {
		t.Fatalf("Exchanges(u-1) = %v, want none", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastGain(); got != (impl.ReputationView{}) {
		t.Fatalf("LastGain() = %+v, want zero", got)
	}
	if got := ledger.LastLose(); got != (impl.ReputationView{}) {
		t.Fatalf("LastLose() = %+v, want zero", got)
	}
	if got := ledger.LastExchange(); got != (impl.ExchangeReceipt{}) {
		t.Fatalf("LastExchange() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newReputation(t)
	registerFaction(t, ledger, "harbor")
	registerFaction(t, ledger, "grove")
	enrollReputationAccount(t, ledger, "u-1")
	enrollReputationAccount(t, ledger, "u-2")
	declareTiers(t, ledger)
	registerExchange(t, ledger, "banner", 1, 50)
	registerExchange(t, ledger, "sigil", 2, 200)
	before := ledger.Generation()
	tight := testFactionConfig()
	tight.MaxFactions = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the faction count = %v, want ErrConfig", err)
	}
	tight = testFactionConfig()
	tight.MaxAccounts = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the account count = %v, want ErrConfig", err)
	}
	tight = testFactionConfig()
	tight.MaxExchanges = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the catalogue count = %v, want ErrConfig", err)
	}
	tight = testFactionConfig()
	tight.MaxScan = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no scan budget = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testFactionConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	if got := ledger.Generation(); got != before {
		t.Fatalf("Generation() after rejected configures = %d, want %d", got, before)
	}
	wide := impl.Config{
		MaxFactions:  5,
		MaxAccounts:  7,
		MaxTiers:     5,
		MaxExchanges: 5,
		MaxScan:      30,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	registerFaction(t, ledger, "order")
	enrollReputationAccount(t, ledger, "u-3")
	if err := ledger.DeclareTier(impl.TierSpec{Level: 5, Threshold: 3000}); err != nil {
		t.Fatalf("DeclareTier(5): %v", err)
	}
	registerExchange(t, ledger, "crown", 3, 600)
	if got := ledger.FactionCount(); got != 3 {
		t.Fatalf("FactionCount() = %d, want 3", got)
	}
	if got := ledger.AccountCount(); got != 3 {
		t.Fatalf("AccountCount() = %d, want 3", got)
	}
	if got := ledger.TierCount(); got != 5 {
		t.Fatalf("TierCount() = %d, want 5", got)
	}
	if got := ledger.ExchangeCount(); got != 3 {
		t.Fatalf("ExchangeCount() = %d, want 3", got)
	}
	stats := ledger.Stats()
	if stats.Rejected != 4 || stats.Factions != 3 || stats.Accounts != 3 {
		t.Fatalf("Stats() = %+v, want three factions, three accounts and four rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDeclareTiersAndExchangeCatalogue(t *testing.T) {
	ledger := newReputation(t)
	declareTiers(t, ledger)
	if got := ledger.TierCount(); got != 4 {
		t.Fatalf("TierCount() = %d, want 4", got)
	}
	want := []impl.TierView{
		{Level: 1, Threshold: 100},
		{Level: 2, Threshold: 500},
		{Level: 3, Threshold: 800},
		{Level: 4, Threshold: 2500},
	}
	gotTiers := ledger.Tiers()
	if len(gotTiers) != len(want) {
		t.Fatalf("Tiers() = %+v, want %+v", gotTiers, want)
	}
	for i := range want {
		if gotTiers[i].Level != want[i].Level || gotTiers[i].Threshold != want[i].Threshold || gotTiers[i].Members != 0 {
			t.Fatalf("Tiers()[%d] = %+v, want %+v", i, gotTiers[i], want[i])
		}
	}
	if view, ok := ledger.Tier(2); !ok || view.Level != 2 || view.Threshold != 500 || view.Members != 0 {
		t.Fatalf("Tier(2) = %+v/%v, want the five-hundred tier", view, ok)
	}
	if view, ok := ledger.Tier(9); ok || view.Level != 0 {
		t.Fatalf("Tier(9) = %+v/%v, want no tier", view, ok)
	}
	if err := ledger.DeclareTier(impl.TierSpec{Level: 3, Threshold: 900}); !errors.Is(err, impl.ErrDuplicateTier) {
		t.Fatalf("repeated DeclareTier = %v, want ErrDuplicateTier", err)
	}
	if err := ledger.DeclareTier(impl.TierSpec{Level: 5, Threshold: 700}); !errors.Is(err, impl.ErrTierOrder) {
		t.Fatalf("DeclareTier with a lower threshold = %v, want ErrTierOrder", err)
	}
	if err := ledger.DeclareTier(impl.TierSpec{Level: 0, Threshold: 3000}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DeclareTier with a zero level = %v, want ErrArgument", err)
	}
	if err := ledger.DeclareTier(impl.TierSpec{Level: 5, Threshold: 0}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DeclareTier with a zero threshold = %v, want ErrArgument", err)
	}
	if err := ledger.DeclareTier(impl.TierSpec{Level: 5, Threshold: 3000}); !errors.Is(err, impl.ErrTierLimit) {
		t.Fatalf("DeclareTier past the tier cap = %v, want ErrTierLimit", err)
	}
	registerExchange(t, ledger, "banner", 1, 50)
	if view, ok := ledger.ExchangeItem("banner"); !ok || view != (impl.ExchangeView{Item: "banner", Tier: 1, Cost: 50, Uses: 0, Revision: view.Revision}) {
		t.Fatalf("ExchangeItem(banner) = %+v/%v, want a tier-one item", view, ok)
	}
	if err := ledger.RegisterExchange(impl.ExchangeSpec{Item: "banner", Tier: 1, Cost: 50}); !errors.Is(err, impl.ErrDuplicateItem) {
		t.Fatalf("repeated RegisterExchange = %v, want ErrDuplicateItem", err)
	}
	if err := ledger.RegisterExchange(impl.ExchangeSpec{Item: "ghost", Tier: 9, Cost: 50}); !errors.Is(err, impl.ErrUnknownTier) {
		t.Fatalf("RegisterExchange above the declared tiers = %v, want ErrUnknownTier", err)
	}
	if err := ledger.RegisterExchange(impl.ExchangeSpec{Item: "free", Tier: 1, Cost: 0}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterExchange with no cost = %v, want ErrArgument", err)
	}
	registerExchange(t, ledger, "sigil", 2, 200)
	registerExchange(t, ledger, "crown", 3, 600)
	registerExchange(t, ledger, "charm", 4, 1200)
	if err := ledger.RegisterExchange(impl.ExchangeSpec{Item: "relic", Tier: 1, Cost: 5}); !errors.Is(err, impl.ErrItemLimit) {
		t.Fatalf("RegisterExchange past the catalogue cap = %v, want ErrItemLimit", err)
	}
	wantFactionStrings(t, "ExchangeItems()", ledger.ExchangeItems(), []string{"banner", "charm", "crown", "sigil"})
	stats := ledger.Stats()
	if stats.Rejected != 9 || stats.Tiers != 4 {
		t.Fatalf("Stats() = %+v, want four tiers and nine rejections", stats)
	}
	if view, ok := ledger.ExchangeItem("charm"); !ok || view.Tier != 4 || view.Cost != 1200 {
		t.Fatalf("ExchangeItem(charm) = %+v/%v, want the top-tier item", view, ok)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestGainPromotesThroughTiers(t *testing.T) {
	ledger := newReputation(t)
	declareTiers(t, ledger)
	registerFaction(t, ledger, "harbor")
	enrollReputationAccount(t, ledger, "u-1")
	enrollReputationAccount(t, ledger, "u-2")
	before := ledger.Generation()
	view := gainReputation(t, ledger, "u-1", "harbor", 1200)
	if view.Account != "u-1" || view.Faction != "harbor" || view.Total != 1200 || view.Tier != 3 || view.ToNext != 1300 {
		t.Fatalf("Gain = %+v, want 1200 at tier 3 with 1300 to the next tier", view)
	}
	if got := ledger.Generation(); got != before+1 {
		t.Fatalf("Generation() = %d, want %d", got, before+1)
	}
	wantFactionStrings(t, "TierMembers(harbor, 3)", ledger.TierMembers("harbor", 3), []string{"u-1"})
	if view, ok := ledger.Tier(3); !ok || view.Members != 1 {
		t.Fatalf("Tier(3) = %+v/%v, want one member", view, ok)
	}
	if view, ok := ledger.Faction("harbor"); !ok || view.Members != 1 || view.Total != 1200 || view.TopTier != 3 {
		t.Fatalf("Faction(harbor) = %+v/%v, want one member at tier 3", view, ok)
	}
	if view, ok := ledger.Reputation("u-1", "harbor"); !ok || view.Total != 1200 || view.Tier != 3 {
		t.Fatalf("Reputation(u-1, harbor) = %+v/%v, want the accumulated row", view, ok)
	}
	if level, ok := ledger.TierOf("u-1", "harbor"); !ok || level != 3 {
		t.Fatalf("TierOf(u-1, harbor) = %d/%v, want 3", level, ok)
	}
	second := gainReputation(t, ledger, "u-2", "harbor", 120)
	if second.Total != 120 || second.Tier != 1 || second.ToNext != 380 {
		t.Fatalf("Gain = %+v, want 120 at tier 1 with 380 to the next tier", second)
	}
	wantFactionStrings(t, "TierMembers(harbor, 1)", ledger.TierMembers("harbor", 1), []string{"u-2"})
	stats := ledger.Stats()
	if stats.Gains != 2 || stats.Gained != 1320 || stats.Rejected != 0 || stats.Members != 2 {
		t.Fatalf("Stats() = %+v, want two gains over 1320", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestLoseDemotesMember(t *testing.T) {
	ledger := newReputation(t)
	declareTiers(t, ledger)
	registerFaction(t, ledger, "harbor")
	enrollReputationAccount(t, ledger, "u-1")
	gainReputation(t, ledger, "u-1", "harbor", 1200)
	view := loseReputation(t, ledger, "u-1", "harbor", 700)
	if view.Total != 500 || view.Tier != 2 || view.ToNext != 300 {
		t.Fatalf("Lose = %+v, want 500 at tier 2 with 300 to the next tier", view)
	}
	if current, ok := ledger.Reputation("u-1", "harbor"); !ok || current.Total != 500 || current.Tier != 2 {
		t.Fatalf("Reputation(u-1, harbor) = %+v/%v, want the reduced row", current, ok)
	}
	if level, ok := ledger.TopTier("harbor"); !ok || level != 2 {
		t.Fatalf("TopTier(harbor) = %d/%v, want 2", level, ok)
	}
	empty := loseReputation(t, ledger, "u-1", "harbor", 900)
	if empty.Total != 0 || empty.Tier != 0 || empty.ToNext != 100 {
		t.Fatalf("Lose past zero = %+v, want an empty total at tier 0", empty)
	}
	stats := ledger.Stats()
	if stats.Loses != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two removals", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExchangeDeductsReputation(t *testing.T) {
	ledger := newReputation(t)
	declareTiers(t, ledger)
	registerFaction(t, ledger, "harbor")
	registerExchange(t, ledger, "crown", 3, 600)
	enrollReputationAccount(t, ledger, "u-1")
	gainReputation(t, ledger, "u-1", "harbor", 1200)
	before := ledger.Generation()
	receipt := exchangeFor(t, ledger, "u-1", "harbor", "crown")
	if receipt.Account != "u-1" || receipt.Faction != "harbor" || receipt.Item != "crown" {
		t.Fatalf("Exchange = %+v, want the redeemed item for u-1 in harbor", receipt)
	}
	if receipt.Tier != 3 || receipt.Cost != 600 || receipt.Total != 600 || receipt.Level != 2 {
		t.Fatalf("Exchange = %+v, want 600 spent down to 600 at tier 2", receipt)
	}
	if got := ledger.Generation(); got != before+1 {
		t.Fatalf("Generation() = %d, want %d", got, before+1)
	}
	if view, ok := ledger.Reputation("u-1", "harbor"); !ok || view.Total != 600 {
		t.Fatalf("Reputation(u-1, harbor) = %+v/%v, want 600 left", view, ok)
	}
	wantFactionStrings(t, "Exchanges(u-1)", ledger.Exchanges("u-1"), []string{"crown"})
	if view, ok := ledger.ExchangeItem("crown"); !ok || view.Uses != 1 {
		t.Fatalf("ExchangeItem(crown) = %+v/%v, want one use", view, ok)
	}
	if view, ok := ledger.Account("u-1"); !ok || view.Exchanges != 1 || view.Factions != 1 || view.Total != 600 {
		t.Fatalf("Account(u-1) = %+v/%v, want one exchange over 600", view, ok)
	}
	stats := ledger.Stats()
	if stats.Exchanges != 1 || stats.Spent != 600 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one exchange over 600", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTierMembersTrackPromotions(t *testing.T) {
	ledger := newReputation(t)
	declareTiers(t, ledger)
	registerFaction(t, ledger, "harbor")
	registerFaction(t, ledger, "grove")
	accounts := []string{"u-1", "u-2", "u-3", "u-4"}
	for _, account := range accounts {
		enrollReputationAccount(t, ledger, account)
	}
	gainReputation(t, ledger, "u-1", "harbor", 1200)
	gainReputation(t, ledger, "u-2", "harbor", 900)
	gainReputation(t, ledger, "u-3", "harbor", 550)
	gainReputation(t, ledger, "u-4", "harbor", 100)
	wantFactionStrings(t, "TierMembers(harbor, 3)", ledger.TierMembers("harbor", 3), []string{"u-1", "u-2"})
	wantFactionStrings(t, "TierMembers(harbor, 2)", ledger.TierMembers("harbor", 2), []string{"u-3"})
	wantFactionStrings(t, "TierMembers(harbor, 1)", ledger.TierMembers("harbor", 1), []string{"u-4"})
	if view, ok := ledger.Tier(3); !ok || view.Members != 2 {
		t.Fatalf("Tier(3) = %+v/%v, want two members", view, ok)
	}
	if view, ok := ledger.Faction("harbor"); !ok || view.Members != 4 || view.Total != 2750 || view.TopTier != 3 {
		t.Fatalf("Faction(harbor) = %+v/%v, want four members at tier 3", view, ok)
	}
	gainReputation(t, ledger, "u-1", "grove", 500)
	wantFactionStrings(t, "TierMembers(grove, 2)", ledger.TierMembers("grove", 2), []string{"u-1"})
	if view, ok := ledger.Tier(2); !ok || view.Members != 2 {
		t.Fatalf("Tier(2) = %+v/%v, want the two members of every faction", view, ok)
	}
	if view, ok := ledger.Account("u-1"); !ok || view.Factions != 2 || view.Total != 1700 {
		t.Fatalf("Account(u-1) = %+v/%v, want two factions over 1700", view, ok)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedGains(t *testing.T) {
	ledger := newReputation(t)
	declareTiers(t, ledger)
	registerFaction(t, ledger, "harbor")
	enrollReputationAccount(t, ledger, "u-1")
	before := ledger.Generation()
	if _, err := ledger.Gain("", "harbor", 10); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Gain with an empty account = %v, want ErrArgument", err)
	}
	if _, err := ledger.Gain("u-1", "", 10); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Gain with an empty faction = %v, want ErrArgument", err)
	}
	if _, err := ledger.Gain("u-1", "harbor", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Gain with a zero amount = %v, want ErrArgument", err)
	}
	if _, err := ledger.Gain("u-1", "harbor", -5); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Gain with a negative amount = %v, want ErrArgument", err)
	}
	if _, err := ledger.Gain("ghost", "harbor", 10); !errors.Is(err, impl.ErrUnknownAccount) {
		t.Fatalf("Gain for an unknown account = %v, want ErrUnknownAccount", err)
	}
	if _, err := ledger.Gain("u-1", "ghost", 10); !errors.Is(err, impl.ErrUnknownFaction) {
		t.Fatalf("Gain for an unknown faction = %v, want ErrUnknownFaction", err)
	}
	if view, ok := ledger.Reputation("u-1", "harbor"); ok || view.Account != "" {
		t.Fatalf("Reputation(u-1, harbor) = %+v/%v, want no row after rejected gains", view, ok)
	}
	if got := ledger.Generation(); got != before {
		t.Fatalf("Generation() = %d, want %d after rejected gains", got, before)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectExchangesBelowTierOrCost(t *testing.T) {
	ledger := newReputation(t)
	declareTiers(t, ledger)
	registerFaction(t, ledger, "harbor")
	registerExchange(t, ledger, "banner", 1, 50)
	registerExchange(t, ledger, "crown", 3, 600)
	registerExchange(t, ledger, "relic", 3, 2000)
	enrollReputationAccount(t, ledger, "u-1")
	enrollReputationAccount(t, ledger, "u-2")
	if _, err := ledger.Exchange("u-1", "harbor", "banner"); !errors.Is(err, impl.ErrTierTooLow) {
		t.Fatalf("Exchange without any reputation = %v, want ErrTierTooLow", err)
	}
	gainReputation(t, ledger, "u-1", "harbor", 800)
	if _, err := ledger.Exchange("u-1", "harbor", "relic"); !errors.Is(err, impl.ErrInsufficientRepute) {
		t.Fatalf("Exchange above the accumulated reputation = %v, want ErrInsufficientRepute", err)
	}
	if _, err := ledger.Exchange("u-1", "harbor", "ghost"); !errors.Is(err, impl.ErrUnknownItem) {
		t.Fatalf("Exchange of an unknown item = %v, want ErrUnknownItem", err)
	}
	if _, err := ledger.Exchange("ghost", "harbor", "crown"); !errors.Is(err, impl.ErrUnknownAccount) {
		t.Fatalf("Exchange for an unknown account = %v, want ErrUnknownAccount", err)
	}
	if _, err := ledger.Exchange("u-1", "ghost", "crown"); !errors.Is(err, impl.ErrUnknownFaction) {
		t.Fatalf("Exchange for an unknown faction = %v, want ErrUnknownFaction", err)
	}
	if _, err := ledger.Exchange("u-1", "harbor", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Exchange with an empty item = %v, want ErrArgument", err)
	}
	if view, ok := ledger.Reputation("u-1", "harbor"); !ok || view.Total != 800 {
		t.Fatalf("Reputation(u-1, harbor) = %+v/%v, want the total untouched by rejected exchanges", view, ok)
	}
	if got := ledger.Exchanges("u-1"); len(got) != 0 {
		t.Fatalf("Exchanges(u-1) = %v, want none", got)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectedCallsLeaveLedgerUnchanged(t *testing.T) {
	ledger := newReputation(t)
	declareTiers(t, ledger)
	registerFaction(t, ledger, "harbor")
	registerExchange(t, ledger, "banner", 1, 50)
	registerExchange(t, ledger, "crown", 3, 600)
	enrollReputationAccount(t, ledger, "u-1")
	enrollReputationAccount(t, ledger, "u-2")
	gainReputation(t, ledger, "u-1", "harbor", 1200)
	gainReputation(t, ledger, "u-2", "harbor", 100)
	before := ledger.Generation()
	rejections := 0
	for _, call := range []func() error{
		func() error { return ledger.RegisterFaction("harbor") },
		func() error { return ledger.RegisterFaction("") },
		func() error { _, err := ledger.Enroll("u-1"); return err },
		func() error { _, err := ledger.Enroll(""); return err },
		func() error { return ledger.DeclareTier(impl.TierSpec{Level: 3, Threshold: 900}) },
		func() error { return ledger.DeclareTier(impl.TierSpec{Level: 5, Threshold: 200}) },
		func() error { return ledger.RegisterExchange(impl.ExchangeSpec{Item: "banner", Tier: 1, Cost: 50}) },
		func() error { return ledger.RegisterExchange(impl.ExchangeSpec{Item: "ghost", Tier: 8, Cost: 50}) },
		func() error { _, err := ledger.Gain("u-1", "harbor", 0); return err },
		func() error { _, err := ledger.Lose("u-1", "harbor", -1); return err },
		func() error { _, err := ledger.Exchange("u-2", "harbor", "crown"); return err },
		func() error { _, err := ledger.Exchange("u-1", "harbor", "ghost"); return err },
	} {
		if err := call(); err != nil {
			rejections++
		}
	}
	if rejections != 12 {
		t.Fatalf("rejected calls = %d, want 12", rejections)
	}
	if got := ledger.Generation(); got != before {
		t.Fatalf("Generation() = %d, want %d after rejected calls", got, before)
	}
	if view, ok := ledger.Reputation("u-1", "harbor"); !ok || view.Total != 1200 || view.Tier != 3 {
		t.Fatalf("Reputation(u-1, harbor) = %+v/%v, want the accumulated row unchanged", view, ok)
	}
	if view, ok := ledger.Reputation("u-2", "harbor"); !ok || view.Total != 100 || view.Tier != 1 {
		t.Fatalf("Reputation(u-2, harbor) = %+v/%v, want the lower tier unchanged", view, ok)
	}
	wantFactionStrings(t, "TierMembers(harbor, 3)", ledger.TierMembers("harbor", 3), []string{"u-1"})
	wantFactionStrings(t, "TierMembers(harbor, 1)", ledger.TierMembers("harbor", 1), []string{"u-2"})
	if got := ledger.TierCount(); got != 4 {
		t.Fatalf("TierCount() = %d, want 4", got)
	}
	if got := ledger.ExchangeCount(); got != 2 {
		t.Fatalf("ExchangeCount() = %d, want 2", got)
	}
	if got := ledger.Stats().Rejected; int64(rejections) != got {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestFactionTierAndCatalogueCaps(t *testing.T) {
	cfg := impl.Config{
		MaxFactions:  2,
		MaxAccounts:  3,
		MaxTiers:     2,
		MaxExchanges: 2,
		MaxScan:      16,
	}
	ledger := impl.NewFactionReputation(cfg)
	registerFaction(t, ledger, "harbor")
	registerFaction(t, ledger, "grove")
	if err := ledger.RegisterFaction("order"); !errors.Is(err, impl.ErrFactionLimit) {
		t.Fatalf("RegisterFaction past the cap = %v, want ErrFactionLimit", err)
	}
	enrollReputationAccount(t, ledger, "a-1")
	enrollReputationAccount(t, ledger, "a-2")
	enrollReputationAccount(t, ledger, "a-3")
	if _, err := ledger.Enroll("a-4"); !errors.Is(err, impl.ErrAccountLimit) {
		t.Fatalf("Enroll past the cap = %v, want ErrAccountLimit", err)
	}
	if err := ledger.DeclareTier(impl.TierSpec{Level: 1, Threshold: 100}); err != nil {
		t.Fatalf("DeclareTier(1): %v", err)
	}
	if err := ledger.DeclareTier(impl.TierSpec{Level: 2, Threshold: 500}); err != nil {
		t.Fatalf("DeclareTier(2): %v", err)
	}
	if err := ledger.DeclareTier(impl.TierSpec{Level: 3, Threshold: 900}); !errors.Is(err, impl.ErrTierLimit) {
		t.Fatalf("DeclareTier past the cap = %v, want ErrTierLimit", err)
	}
	registerExchange(t, ledger, "banner", 1, 50)
	registerExchange(t, ledger, "sigil", 2, 200)
	if err := ledger.RegisterExchange(impl.ExchangeSpec{Item: "crown", Tier: 2, Cost: 600}); !errors.Is(err, impl.ErrItemLimit) {
		t.Fatalf("RegisterExchange past the cap = %v, want ErrItemLimit", err)
	}
	gainReputation(t, ledger, "a-1", "harbor", 500)
	if view, ok := ledger.Reputation("a-1", "harbor"); !ok || view.Tier != 2 {
		t.Fatalf("Reputation(a-1, harbor) = %+v/%v, want tier 2", view, ok)
	}
	stats := ledger.Stats()
	if stats.Rejected != 4 || stats.Factions != 2 || stats.Accounts != 3 || stats.Tiers != 2 {
		t.Fatalf("Stats() = %+v, want two factions, three accounts and four rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnTierIndex(t *testing.T) {
	ledger := impl.NewFactionReputation(impl.Config{
		MaxFactions:  2,
		MaxAccounts:  6,
		MaxTiers:     4,
		MaxExchanges: 2,
		MaxScan:      16,
	})
	declareTiers(t, ledger)
	registerFaction(t, ledger, "harbor")
	accounts := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	for _, account := range accounts {
		enrollReputationAccount(t, ledger, account)
	}
	for i, account := range accounts {
		amount := int64(120 + i*200)
		gainReputation(t, ledger, account, "harbor", amount)
	}
	if got := ledger.Stats().Scanned; got < 1 || got > 16 {
		t.Fatalf("Stats().Scanned = %d, want between 1 and 16", got)
	}
	total := 0
	for level := int32(1); level <= 4; level++ {
		total += len(ledger.TierMembers("harbor", level))
	}
	if total != len(accounts) {
		t.Fatalf("tier members across the ladder = %d, want %d", total, len(accounts))
	}
	if view, ok := ledger.Faction("harbor"); !ok || view.Members != 6 {
		t.Fatalf("Faction(harbor) = %+v/%v, want six members", view, ok)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsReputation(t *testing.T) {
	source := newReputation(t)
	declareTiers(t, source)
	registerFaction(t, source, "harbor")
	registerFaction(t, source, "grove")
	registerExchange(t, source, "banner", 1, 50)
	enrollReputationAccount(t, source, "u-1")
	enrollReputationAccount(t, source, "u-2")
	gainReputation(t, source, "u-1", "harbor", 1200)
	gainReputation(t, source, "u-2", "harbor", 550)
	gainReputation(t, source, "u-1", "grove", 900)
	exchangeFor(t, source, "u-1", "harbor", "banner")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewFactionReputation(impl.Config{
		MaxFactions:  8,
		MaxAccounts:  9,
		MaxTiers:     6,
		MaxExchanges: 8,
		MaxScan:      40,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testFactionConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != source.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation())
	}
	if view, ok := fresh.Reputation("u-1", "harbor"); !ok || view.Total != 1150 || view.Tier != 3 || view.ToNext != 1350 {
		t.Fatalf("Reputation(u-1, harbor) after restore = %+v/%v, want 1150 at tier 3", view, ok)
	}
	if view, ok := fresh.Reputation("u-2", "harbor"); !ok || view.Total != 550 || view.Tier != 2 {
		t.Fatalf("Reputation(u-2, harbor) after restore = %+v/%v, want 550 at tier 2", view, ok)
	}
	if view, ok := fresh.Reputation("u-1", "grove"); !ok || view.Total != 900 || view.Tier != 3 {
		t.Fatalf("Reputation(u-1, grove) after restore = %+v/%v, want 900 at tier 3", view, ok)
	}
	wantFactionStrings(t, "TierMembers(harbor, 3) after restore", fresh.TierMembers("harbor", 3), []string{"u-1"})
	wantFactionStrings(t, "TierMembers(harbor, 2) after restore", fresh.TierMembers("harbor", 2), []string{"u-2"})
	wantFactionStrings(t, "Exchanges(u-1) after restore", fresh.Exchanges("u-1"), []string{"banner"})
	if view, ok := fresh.Faction("harbor"); !ok || view.Members != 2 || view.TopTier != 3 {
		t.Fatalf("Faction(harbor) after restore = %+v/%v, want two members at tier 3", view, ok)
	}
	next := gainReputation(t, fresh, "u-2", "grove", 300)
	if next.Total != 300 || next.Tier != 1 {
		t.Fatalf("Gain after restore = %+v, want 300 at tier 1 on a fresh faction row", next)
	}
	wantFactionStrings(t, "TierMembers(grove, 1) after one more gain", fresh.TierMembers("grove", 1), []string{"u-2"})
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	ledger := newReputation(t)
	declareTiers(t, ledger)
	registerFaction(t, ledger, "harbor")
	enrollReputationAccount(t, ledger, "u-1")
	gainReputation(t, ledger, "u-1", "harbor", 1200)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	before := ledger.Generation()
	for i, payload := range [][]byte{nil, []byte("not-a-reputation-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := ledger.Generation(); got != before {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, before)
		}
		if view, ok := ledger.Reputation("u-1", "harbor"); !ok || view.Total != 1200 || view.Tier != 3 {
			t.Fatalf("Reputation(u-1, harbor) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if got := ledger.Stats().Restores; got != 0 {
			t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
		}
	}
	if err := ledger.Restore(data); err != nil {
		t.Fatalf("Restore of the self-produced payload: %v", err)
	}
	if got := ledger.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if view, ok := ledger.Reputation("u-1", "harbor"); !ok || view.Total != 1200 || view.Tier != 3 {
		t.Fatalf("Reputation(u-1, harbor) after restore = %+v/%v, want the accumulated row", view, ok)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelGainsOnDistinctKeys(t *testing.T) {
	ledger := impl.NewFactionReputation(impl.Config{
		MaxFactions:  2,
		MaxAccounts:  6,
		MaxTiers:     4,
		MaxExchanges: 2,
		MaxScan:      16,
	})
	declareTiers(t, ledger)
	registerFaction(t, ledger, "harbor")
	registerFaction(t, ledger, "grove")
	accounts := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	for _, account := range accounts {
		enrollReputationAccount(t, ledger, account)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(accounts)*2)
	for _, account := range accounts {
		wg.Add(2)
		go func(account string) {
			defer wg.Done()
			if _, err := ledger.Gain(account, "harbor", 120); err != nil {
				failures <- err
			}
		}(account)
		go func(account string) {
			defer wg.Done()
			if _, err := ledger.Gain(account, "grove", 700); err != nil {
				failures <- err
			}
		}(account)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel gain: %v", err)
	}
	for _, account := range accounts {
		if view, ok := ledger.Reputation(account, "harbor"); !ok || view.Total != 120 || view.Tier != 1 {
			t.Fatalf("Reputation(%s, harbor) = %+v/%v, want 120 at tier 1", account, view, ok)
		}
		if view, ok := ledger.Reputation(account, "grove"); !ok || view.Total != 700 || view.Tier != 2 {
			t.Fatalf("Reputation(%s, grove) = %+v/%v, want 700 at tier 2", account, view, ok)
		}
	}
	if got := len(ledger.TierMembers("harbor", 1)); got != len(accounts) {
		t.Fatalf("TierMembers(harbor, 1) = %d members, want %d", got, len(accounts))
	}
	if got := len(ledger.TierMembers("grove", 2)); got != len(accounts) {
		t.Fatalf("TierMembers(grove, 2) = %d members, want %d", got, len(accounts))
	}
	stats := ledger.Stats()
	if stats.Gains != 12 || stats.Rejected != 0 || stats.Members != 12 {
		t.Fatalf("Stats() = %+v, want twelve parallel gains over distinct keys", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
