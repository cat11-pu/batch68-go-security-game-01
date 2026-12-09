package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch68-go-safety-auth-11"
)

var echNow = time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)

func newECHGate(t *testing.T, cfg impl.TLSECHConfig) *impl.TLSECHRetryConfigGate {
	t.Helper()
	if cfg.MaxConfigEntries == 0 {
		cfg.MaxConfigEntries = 4
	}
	if cfg.MaxRetryEntries == 0 {
		cfg.MaxRetryEntries = 4
	}
	if cfg.MaxPublicNameLen == 0 {
		cfg.MaxPublicNameLen = 64
	}
	if cfg.MaxRetryLifetime == 0 {
		cfg.MaxRetryLifetime = 5 * time.Minute
	}
	gate, err := impl.NewTLSECHRetryConfigGate(cfg)
	if err != nil {
		t.Fatalf("NewTLSECHRetryConfigGate failed: %v", err)
	}
	gate.SetNow(echNow)
	return gate
}

type echEntry struct {
	version    uint16
	configID   uint8
	publicName string
	maxName    uint8
	publicKey  []byte
	suites     []uint16
}

func defaultECHEntry(publicName string, version uint16, configID uint8) echEntry {
	return echEntry{
		version:    version,
		configID:   configID,
		publicName: publicName,
		maxName:    byte(len(publicName)),
		publicKey:  []byte("public-key-" + publicName),
		suites:     []uint16{0x1301, 0x1302},
	}
}

func appendUint16(dst []byte, value uint16) []byte {
	return append(dst, byte(value>>8), byte(value))
}

func encodeECHConfig(entry echEntry) []byte {
	body := make([]byte, 0, 64)
	body = append(body, entry.configID, entry.maxName, byte(len(entry.publicName)))
	body = append(body, entry.publicName...)
	body = appendUint16(body, uint16(len(entry.publicKey)))
	body = append(body, entry.publicKey...)
	body = append(body, byte(len(entry.suites)))
	for _, suite := range entry.suites {
		body = appendUint16(body, suite)
	}
	out := make([]byte, 0, 4+len(body))
	out = appendUint16(out, entry.version)
	out = appendUint16(out, uint16(len(body)))
	return append(out, body...)
}

func encodeECHConfigList(entries ...echEntry) []byte {
	payload := make([]byte, 0, 128)
	for _, entry := range entries {
		payload = append(payload, encodeECHConfig(entry)...)
	}
	out := make([]byte, 0, 2+len(payload))
	out = appendUint16(out, uint16(len(payload)))
	return append(out, payload...)
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	cases := []impl.TLSECHConfig{
		{},
		{MaxConfigEntries: -1, MaxRetryEntries: 4, MaxPublicNameLen: 64, MaxRetryLifetime: time.Minute},
		{MaxConfigEntries: 4, MaxRetryEntries: -1, MaxPublicNameLen: 64, MaxRetryLifetime: time.Minute},
		{MaxConfigEntries: 4, MaxRetryEntries: 4, MaxPublicNameLen: 0, MaxRetryLifetime: time.Minute},
		{MaxConfigEntries: 4, MaxRetryEntries: 4, MaxPublicNameLen: 256, MaxRetryLifetime: time.Minute},
		{MaxConfigEntries: 4, MaxRetryEntries: 4, MaxPublicNameLen: 64, MaxRetryLifetime: 0},
	}
	for index, cfg := range cases {
		if _, err := impl.NewTLSECHRetryConfigGate(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config case %d error = %v, want ErrInvalidConfig", index, err)
		}
	}
}

func TestParseECHConfigListValid(t *testing.T) {
	first := defaultECHEntry("cover.example.net", 0xfe0d, 2)
	first.publicKey = []byte{0x01, 0x02, 0x03}
	first.suites = []uint16{0x1301}
	second := defaultECHEntry("other.example.net", 0xfe0c, 7)
	configs, err := impl.ParseECHConfigList(encodeECHConfigList(first, second), 4)
	if err != nil {
		t.Fatalf("ParseECHConfigList failed: %v", err)
	}
	if len(configs) != 2 {
		t.Fatalf("parsed entries = %d, want 2", len(configs))
	}
	if configs[0].Version != 0xfe0d || configs[0].ConfigID != 2 {
		t.Fatalf("first entry version/id = %#x/%d, want 0xfe0d/2", configs[0].Version, configs[0].ConfigID)
	}
	if configs[0].PublicName != "cover.example.net" {
		t.Fatalf("first public name = %q, want cover.example.net", configs[0].PublicName)
	}
	if configs[0].MaxNameLength != uint8(len("cover.example.net")) {
		t.Fatalf("first max name length = %d, want %d", configs[0].MaxNameLength, len("cover.example.net"))
	}
	if string(configs[0].PublicKey) != string([]byte{0x01, 0x02, 0x03}) {
		t.Fatalf("first public key = %x, want 010203", configs[0].PublicKey)
	}
	if len(configs[0].CipherSuites) != 1 || configs[0].CipherSuites[0] != 0x1301 {
		t.Fatalf("first suites = %#v, want [0x1301]", configs[0].CipherSuites)
	}
	if configs[1].Version != 0xfe0c || configs[1].ConfigID != 7 || configs[1].PublicName != "other.example.net" {
		t.Fatalf("second entry = %+v, want 0xfe0c/7/other.example.net", configs[1])
	}
}

func TestParseECHConfigListRejectsInvalidEntries(t *testing.T) {
	valid := encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 1))
	if _, err := impl.ParseECHConfigList(nil, 4); !errors.Is(err, impl.ErrEmptyConfigList) {
		t.Fatalf("nil data error = %v, want ErrEmptyConfigList", err)
	}
	if _, err := impl.ParseECHConfigList(valid, 0); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero entry bound error = %v, want ErrInvalidConfig", err)
	}
	if _, err := impl.ParseECHConfigList(valid[:len(valid)-3], 4); !errors.Is(err, impl.ErrMalformedConfigList) {
		t.Fatalf("truncated data error = %v, want ErrMalformedConfigList", err)
	}
	badLength := append([]byte(nil), valid...)
	badLength[0], badLength[1] = 0, 0
	if _, err := impl.ParseECHConfigList(badLength, 4); !errors.Is(err, impl.ErrMalformedConfigList) {
		t.Fatalf("bad total length error = %v, want ErrMalformedConfigList", err)
	}
	three := encodeECHConfigList(
		defaultECHEntry("a.example.net", 0xfe0d, 1),
		defaultECHEntry("b.example.net", 0xfe0d, 2),
		defaultECHEntry("c.example.net", 0xfe0d, 3),
	)
	if _, err := impl.ParseECHConfigList(three, 2); !errors.Is(err, impl.ErrConfigListLimit) {
		t.Fatalf("entry limit error = %v, want ErrConfigListLimit", err)
	}
	duplicateID := encodeECHConfigList(
		defaultECHEntry("a.example.net", 0xfe0d, 1),
		defaultECHEntry("b.example.net", 0xfe0d, 1),
	)
	if _, err := impl.ParseECHConfigList(duplicateID, 4); !errors.Is(err, impl.ErrDuplicateConfigID) {
		t.Fatalf("duplicate config id error = %v, want ErrDuplicateConfigID", err)
	}
	duplicateName := encodeECHConfigList(
		defaultECHEntry("a.example.net", 0xfe0d, 1),
		defaultECHEntry("a.example.net", 0xfe0d, 2),
	)
	if _, err := impl.ParseECHConfigList(duplicateName, 4); !errors.Is(err, impl.ErrDuplicatePublicName) {
		t.Fatalf("duplicate public name error = %v, want ErrDuplicatePublicName", err)
	}
	emptyName := encodeECHConfigList(defaultECHEntry("", 0xfe0d, 1))
	if _, err := impl.ParseECHConfigList(emptyName, 4); !errors.Is(err, impl.ErrInvalidPublicName) {
		t.Fatalf("empty public name error = %v, want ErrInvalidPublicName", err)
	}
	emptyKey := defaultECHEntry("a.example.net", 0xfe0d, 1)
	emptyKey.publicKey = nil
	if _, err := impl.ParseECHConfigList(encodeECHConfigList(emptyKey), 4); !errors.Is(err, impl.ErrMalformedConfigList) {
		t.Fatalf("empty public key error = %v, want ErrMalformedConfigList", err)
	}
	emptySuites := defaultECHEntry("a.example.net", 0xfe0d, 1)
	emptySuites.suites = nil
	if _, err := impl.ParseECHConfigList(encodeECHConfigList(emptySuites), 4); !errors.Is(err, impl.ErrMalformedConfigList) {
		t.Fatalf("empty suite list error = %v, want ErrMalformedConfigList", err)
	}
}

func TestInstallConfigListRejectsGenerationConflicts(t *testing.T) {
	gate := newECHGate(t, impl.TLSECHConfig{})
	data := encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 1))
	if err := gate.InstallConfigList(0, data); !errors.Is(err, impl.ErrInvalidGeneration) {
		t.Fatalf("zero generation error = %v, want ErrInvalidGeneration", err)
	}
	if err := gate.InstallConfigList(-2, data); !errors.Is(err, impl.ErrInvalidGeneration) {
		t.Fatalf("negative generation error = %v, want ErrInvalidGeneration", err)
	}
	if err := gate.InstallConfigList(2, data); err != nil {
		t.Fatalf("first install failed: %v", err)
	}
	if got := gate.CurrentGeneration(); got != 2 {
		t.Fatalf("current generation = %d, want 2", got)
	}
	if err := gate.InstallConfigList(2, data); !errors.Is(err, impl.ErrDuplicateGeneration) {
		t.Fatalf("duplicate generation error = %v, want ErrDuplicateGeneration", err)
	}
	if err := gate.InstallConfigList(1, data); !errors.Is(err, impl.ErrGenerationRollback) {
		t.Fatalf("generation rollback error = %v, want ErrGenerationRollback", err)
	}
	configs, ok := gate.ConfigList(2)
	if !ok || len(configs) != 1 {
		t.Fatalf("ConfigList(2) = %d/%v, want one entry", len(configs), ok)
	}
	if _, ok := gate.ConfigList(1); ok {
		t.Fatal("ConfigList(1) reported a list that was never installed")
	}
	if _, ok := gate.ConfigList(3); ok {
		t.Fatal("ConfigList(3) reported a future generation")
	}
}

func TestInstallConfigListEnforcesEntryAndNameLimits(t *testing.T) {
	gate := newECHGate(t, impl.TLSECHConfig{MaxConfigEntries: 2, MaxPublicNameLen: 12})
	tooMany := encodeECHConfigList(
		defaultECHEntry("a.example.net", 0xfe0d, 1),
		defaultECHEntry("b.example.net", 0xfe0d, 2),
		defaultECHEntry("c.example.net", 0xfe0d, 3),
	)
	if err := gate.InstallConfigList(1, tooMany); !errors.Is(err, impl.ErrConfigListLimit) {
		t.Fatalf("entry bound error = %v, want ErrConfigListLimit", err)
	}
	if got := gate.CurrentGeneration(); got != 0 {
		t.Fatalf("generation after rejected entry bound = %d, want 0", got)
	}
	longName := defaultECHEntry("cover-name-too-long.example", 0xfe0d, 1)
	if err := gate.InstallConfigList(1, encodeECHConfigList(longName)); !errors.Is(err, impl.ErrInvalidPublicName) {
		t.Fatalf("public name bound error = %v, want ErrInvalidPublicName", err)
	}
	if got := gate.CurrentGeneration(); got != 0 {
		t.Fatalf("generation after rejected name = %d, want 0", got)
	}
	if _, ok := gate.ConfigList(0); ok {
		t.Fatal("ConfigList(0) reported an installed list")
	}
}

func TestSelectBindsPublicNameToOuterSNI(t *testing.T) {
	gate := newECHGate(t, impl.TLSECHConfig{})
	data := encodeECHConfigList(
		defaultECHEntry("cover.example.net", 0xfe0d, 2),
		defaultECHEntry("other.example.net", 0xfe0d, 3),
	)
	if err := gate.InstallConfigList(1, data); err != nil {
		t.Fatalf("InstallConfigList failed: %v", err)
	}
	selection, err := gate.Select("cover.example.net", []uint16{0xfe0d})
	if err != nil {
		t.Fatalf("Select cover failed: %v", err)
	}
	if selection.PublicName != "cover.example.net" || selection.OuterSNI != "cover.example.net" {
		t.Fatalf("selection names = %q/%q, want exact binding", selection.PublicName, selection.OuterSNI)
	}
	if selection.ConfigID != 2 || selection.Version != 0xfe0d || selection.Generation != 1 {
		t.Fatalf("selection = %+v, want id 2 version 0xfe0d generation 1", selection)
	}
	if selection.Retry {
		t.Fatal("selection from installed list reported retry")
	}
	other, err := gate.Select("other.example.net", []uint16{0xfe0d})
	if err != nil || other.ConfigID != 3 {
		t.Fatalf("Select other = %+v/%v, want id 3", other, err)
	}
	if _, err := gate.Select("example.net", []uint16{0xfe0d}); !errors.Is(err, impl.ErrOuterSNIMismatch) {
		t.Fatalf("suffix-only name error = %v, want ErrOuterSNIMismatch", err)
	}
	if _, err := gate.Select("api.example.com", []uint16{0xfe0d}); !errors.Is(err, impl.ErrOuterSNIMismatch) {
		t.Fatalf("unbound name error = %v, want ErrOuterSNIMismatch", err)
	}
	if _, err := gate.Select("", []uint16{0xfe0d}); !errors.Is(err, impl.ErrInvalidPublicName) {
		t.Fatalf("empty outer name error = %v, want ErrInvalidPublicName", err)
	}
	if _, err := gate.Select("Cover.Example.Net", []uint16{0xfe0d}); !errors.Is(err, impl.ErrInvalidPublicName) {
		t.Fatalf("uppercase outer name error = %v, want ErrInvalidPublicName", err)
	}
	if _, err := gate.Select("cover.example.net.", []uint16{0xfe0d}); !errors.Is(err, impl.ErrInvalidPublicName) {
		t.Fatalf("trailing dot error = %v, want ErrInvalidPublicName", err)
	}
	if got := gate.Stats().Selected; got != 2 {
		t.Fatalf("selected counter = %d, want 2", got)
	}
}

func TestSelectVersionPreferenceAndRejection(t *testing.T) {
	gate := newECHGate(t, impl.TLSECHConfig{})
	data := encodeECHConfigList(
		defaultECHEntry("cover.example.net", 0xfe0c, 1),
		defaultECHEntry("cover.example.net", 0xfe0d, 2),
	)
	if err := gate.InstallConfigList(1, data); err != nil {
		t.Fatalf("InstallConfigList failed: %v", err)
	}
	low, err := gate.Select("cover.example.net", []uint16{0xfe0c})
	if err != nil {
		t.Fatalf("Select single version failed: %v", err)
	}
	if low.Version != 0xfe0c || low.ConfigID != 1 {
		t.Fatalf("single version selection = %+v, want 0xfe0c/1", low)
	}
	high, err := gate.Select("cover.example.net", []uint16{0xfe0c, 0xfe0d})
	if err != nil {
		t.Fatalf("Select preferred version failed: %v", err)
	}
	if high.Version != 0xfe0d || high.ConfigID != 2 {
		t.Fatalf("preferred selection = %+v, want 0xfe0d/2", high)
	}
	highest, err := gate.Select("cover.example.net", []uint16{0xfe0d})
	if err != nil || highest.Version != 0xfe0d || highest.ConfigID != 2 {
		t.Fatalf("Select highest = %+v/%v, want 0xfe0d/2", highest, err)
	}
	if _, err := gate.Select("cover.example.net", nil); !errors.Is(err, impl.ErrNoVersion) {
		t.Fatalf("empty version list error = %v, want ErrNoVersion", err)
	}
	if _, err := gate.Select("cover.example.net", []uint16{0x1234}); !errors.Is(err, impl.ErrNoVersion) {
		t.Fatalf("unsupported version error = %v, want ErrNoVersion", err)
	}
	if got := gate.Stats().Selected; got != 3 {
		t.Fatalf("selected counter = %d, want 3", got)
	}
}

func TestSelectRequiresInstalledGeneration(t *testing.T) {
	gate := newECHGate(t, impl.TLSECHConfig{})
	if _, err := gate.Select("cover.example.net", []uint16{0xfe0d}); !errors.Is(err, impl.ErrNoConfig) {
		t.Fatalf("empty gate selection error = %v, want ErrNoConfig", err)
	}
	if err := gate.InstallConfigList(1, []byte{0x00, 0x00}); !errors.Is(err, impl.ErrEmptyConfigList) {
		t.Fatalf("empty list install error = %v, want ErrEmptyConfigList", err)
	}
	if got := gate.CurrentGeneration(); got != 0 {
		t.Fatalf("generation after empty install = %d, want 0", got)
	}
	if _, err := gate.Select("cover.example.net", []uint16{0xfe0d}); !errors.Is(err, impl.ErrNoConfig) {
		t.Fatalf("selection after empty install error = %v, want ErrNoConfig", err)
	}
	if _, ok := gate.ConfigList(1); ok {
		t.Fatal("ConfigList(1) reported a list after empty install")
	}
}

func TestRotationReplacesSelectionAndKeepsHistory(t *testing.T) {
	gate := newECHGate(t, impl.TLSECHConfig{})
	if err := gate.InstallConfigList(1, encodeECHConfigList(defaultECHEntry("cover.one.example", 0xfe0d, 1))); err != nil {
		t.Fatalf("first install failed: %v", err)
	}
	if _, err := gate.Select("cover.one.example", []uint16{0xfe0d}); err != nil {
		t.Fatalf("selection before rotation failed: %v", err)
	}
	if err := gate.InstallConfigList(2, encodeECHConfigList(defaultECHEntry("cover.two.example", 0xfe0d, 2))); err != nil {
		t.Fatalf("rotation install failed: %v", err)
	}
	if got := gate.CurrentGeneration(); got != 2 {
		t.Fatalf("generation after rotation = %d, want 2", got)
	}
	if _, err := gate.Select("cover.one.example", []uint16{0xfe0d}); !errors.Is(err, impl.ErrOuterSNIMismatch) {
		t.Fatalf("old name after rotation error = %v, want ErrOuterSNIMismatch", err)
	}
	selection, err := gate.Select("cover.two.example", []uint16{0xfe0d})
	if err != nil {
		t.Fatalf("new name selection failed: %v", err)
	}
	if selection.Generation != 2 || selection.ConfigID != 2 {
		t.Fatalf("new selection = %+v, want generation 2 id 2", selection)
	}
	old, ok := gate.ConfigList(1)
	if !ok || len(old) != 1 || old[0].PublicName != "cover.one.example" {
		t.Fatalf("history ConfigList(1) = %+v/%v, want old entry", old, ok)
	}
	stats := gate.Stats()
	if stats.Installed != 2 || stats.Rotated != 1 {
		t.Fatalf("stats = %+v, want 2 installed and 1 rotation", stats)
	}
}

func TestAcceptRetryConfigsValidatesWindowAndLimits(t *testing.T) {
	gate := newECHGate(t, impl.TLSECHConfig{MaxRetryEntries: 2, MaxRetryLifetime: 2 * time.Minute})
	if err := gate.InstallConfigList(1, encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 1))); err != nil {
		t.Fatalf("InstallConfigList failed: %v", err)
	}
	badName := impl.RetryConfigs{
		Generation: 2,
		ValidUntil: echNow.Add(time.Minute),
		Data:       encodeECHConfigList(defaultECHEntry("other.example.net", 0xfe0d, 2)),
	}
	if err := gate.AcceptRetryConfigs("cover.example.net", badName); !errors.Is(err, impl.ErrOuterSNIMismatch) {
		t.Fatalf("retry name mismatch error = %v, want ErrOuterSNIMismatch", err)
	}
	tooMany := impl.RetryConfigs{
		Generation: 2,
		ValidUntil: echNow.Add(time.Minute),
		Data: encodeECHConfigList(
			defaultECHEntry("cover.example.net", 0xfe0d, 1),
			defaultECHEntry("cover.example.net", 0xfe0c, 2),
			defaultECHEntry("cover.example.net", 0xfe0b, 3),
		),
	}
	if err := gate.AcceptRetryConfigs("cover.example.net", tooMany); !errors.Is(err, impl.ErrRetryLimit) {
		t.Fatalf("retry entry limit error = %v, want ErrRetryLimit", err)
	}
	empty := impl.RetryConfigs{Generation: 2, ValidUntil: echNow.Add(time.Minute)}
	if err := gate.AcceptRetryConfigs("cover.example.net", empty); !errors.Is(err, impl.ErrEmptyConfigList) {
		t.Fatalf("empty retry error = %v, want ErrEmptyConfigList", err)
	}
	expiredAtAccept := impl.RetryConfigs{
		Generation: 2,
		ValidUntil: echNow,
		Data:       encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 2)),
	}
	if err := gate.AcceptRetryConfigs("cover.example.net", expiredAtAccept); !errors.Is(err, impl.ErrRetryWindow) {
		t.Fatalf("zero window error = %v, want ErrRetryWindow", err)
	}
	tooLong := impl.RetryConfigs{
		Generation: 2,
		ValidUntil: echNow.Add(3 * time.Minute),
		Data:       encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 2)),
	}
	if err := gate.AcceptRetryConfigs("cover.example.net", tooLong); !errors.Is(err, impl.ErrRetryWindow) {
		t.Fatalf("oversized window error = %v, want ErrRetryWindow", err)
	}
	zeroGeneration := impl.RetryConfigs{
		Generation: 0,
		ValidUntil: echNow.Add(time.Minute),
		Data:       encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 2)),
	}
	if err := gate.AcceptRetryConfigs("cover.example.net", zeroGeneration); !errors.Is(err, impl.ErrRetryGeneration) {
		t.Fatalf("zero generation error = %v, want ErrRetryGeneration", err)
	}
	if _, ok := gate.RetryCache("cover.example.net"); ok {
		t.Fatal("retry cache reported an entry after rejected payloads")
	}
	good := impl.RetryConfigs{
		Generation: 2,
		ValidUntil: echNow.Add(time.Minute),
		Data:       encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 2)),
	}
	if err := gate.AcceptRetryConfigs("cover.example.net", good); err != nil {
		t.Fatalf("valid retry rejected: %v", err)
	}
	entry, ok := gate.RetryCache("cover.example.net")
	if !ok || entry.Generation != 2 || len(entry.Configs) != 1 {
		t.Fatalf("retry cache = %+v/%v, want generation 2", entry, ok)
	}
	if !entry.ValidUntil.Equal(good.ValidUntil) {
		t.Fatalf("cached valid until = %v, want %v", entry.ValidUntil, good.ValidUntil)
	}
}

func TestAcceptRetryConfigsRejectsStaleGenerationAndDowngrade(t *testing.T) {
	gate := newECHGate(t, impl.TLSECHConfig{})
	if err := gate.InstallConfigList(5, encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 1))); err != nil {
		t.Fatalf("InstallConfigList failed: %v", err)
	}
	staleSame := impl.RetryConfigs{
		Generation: 5,
		ValidUntil: echNow.Add(time.Minute),
		Data:       encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 2)),
	}
	if err := gate.AcceptRetryConfigs("cover.example.net", staleSame); !errors.Is(err, impl.ErrRetryGeneration) {
		t.Fatalf("same generation error = %v, want ErrRetryGeneration", err)
	}
	staleOlder := impl.RetryConfigs{
		Generation: 4,
		ValidUntil: echNow.Add(time.Minute),
		Data:       encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 2)),
	}
	if err := gate.AcceptRetryConfigs("cover.example.net", staleOlder); !errors.Is(err, impl.ErrRetryGeneration) {
		t.Fatalf("older generation error = %v, want ErrRetryGeneration", err)
	}
	downgrade := impl.RetryConfigs{
		Generation: 6,
		ValidUntil: echNow.Add(time.Minute),
		Data:       encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0c, 2)),
	}
	if err := gate.AcceptRetryConfigs("cover.example.net", downgrade); !errors.Is(err, impl.ErrDowngrade) {
		t.Fatalf("version downgrade error = %v, want ErrDowngrade", err)
	}
	good := impl.RetryConfigs{
		Generation: 6,
		ValidUntil: echNow.Add(time.Minute),
		Data:       encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 2)),
	}
	if err := gate.AcceptRetryConfigs("cover.example.net", good); err != nil {
		t.Fatalf("valid retry rejected: %v", err)
	}
	repeat := impl.RetryConfigs{
		Generation: 6,
		ValidUntil: echNow.Add(time.Minute),
		Data:       encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 3)),
	}
	if err := gate.AcceptRetryConfigs("cover.example.net", repeat); !errors.Is(err, impl.ErrRetryGeneration) {
		t.Fatalf("cached generation repeat error = %v, want ErrRetryGeneration", err)
	}
	newer := impl.RetryConfigs{
		Generation: 7,
		ValidUntil: echNow.Add(time.Minute),
		Data:       encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 4)),
	}
	if err := gate.AcceptRetryConfigs("cover.example.net", newer); err != nil {
		t.Fatalf("newer retry rejected: %v", err)
	}
	entry, ok := gate.RetryCache("cover.example.net")
	if !ok || entry.Generation != 7 {
		t.Fatalf("retry cache after newer = %+v/%v, want generation 7", entry, ok)
	}
}

func TestRetryCacheExpiryAndRevoke(t *testing.T) {
	gate := newECHGate(t, impl.TLSECHConfig{})
	if err := gate.InstallConfigList(1, encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 1))); err != nil {
		t.Fatalf("InstallConfigList failed: %v", err)
	}
	validUntil := echNow.Add(30 * time.Second)
	retry := impl.RetryConfigs{
		Generation: 2,
		ValidUntil: validUntil,
		Data:       encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 2)),
	}
	if err := gate.AcceptRetryConfigs("cover.example.net", retry); err != nil {
		t.Fatalf("AcceptRetryConfigs failed: %v", err)
	}
	entry, ok := gate.RetryCache("cover.example.net")
	if !ok || entry.Generation != 2 || !entry.ValidUntil.Equal(validUntil) {
		t.Fatalf("retry cache = %+v/%v, want generation 2", entry, ok)
	}
	selection, err := gate.UseRetryConfig("cover.example.net")
	if err != nil {
		t.Fatalf("UseRetryConfig failed: %v", err)
	}
	if !selection.Retry || selection.Generation != 2 || selection.ConfigID != 2 || selection.Version != 0xfe0d {
		t.Fatalf("retry selection = %+v, want retry generation 2 id 2", selection)
	}
	if selection.PublicName != "cover.example.net" || selection.OuterSNI != "cover.example.net" {
		t.Fatalf("retry selection names = %q/%q, want exact binding", selection.PublicName, selection.OuterSNI)
	}
	if !selection.ExpiresAt.Equal(validUntil) {
		t.Fatalf("retry selection expires at = %v, want %v", selection.ExpiresAt, validUntil)
	}
	if err := gate.RevokeRetry("cover.example.net"); err != nil {
		t.Fatalf("RevokeRetry failed: %v", err)
	}
	if _, ok := gate.RetryCache("cover.example.net"); ok {
		t.Fatal("retry cache still visible after revoke")
	}
	if _, err := gate.UseRetryConfig("cover.example.net"); !errors.Is(err, impl.ErrNoRetryConfig) {
		t.Fatalf("use after revoke error = %v, want ErrNoRetryConfig", err)
	}
	if err := gate.RevokeRetry("cover.example.net"); !errors.Is(err, impl.ErrNoRetryConfig) {
		t.Fatalf("second revoke error = %v, want ErrNoRetryConfig", err)
	}
	shortLived := impl.RetryConfigs{
		Generation: 2,
		ValidUntil: echNow.Add(20 * time.Second),
		Data:       encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 3)),
	}
	if err := gate.AcceptRetryConfigs("cover.example.net", shortLived); err != nil {
		t.Fatalf("second AcceptRetryConfigs failed: %v", err)
	}
	gate.SetNow(echNow.Add(20 * time.Second))
	if _, ok := gate.RetryCache("cover.example.net"); ok {
		t.Fatal("retry cache visible at expiry instant")
	}
	if _, err := gate.UseRetryConfig("cover.example.net"); !errors.Is(err, impl.ErrRetryExpired) {
		t.Fatalf("expired retry use error = %v, want ErrRetryExpired", err)
	}
	stats := gate.Stats()
	if stats.RetryHits != 1 || stats.Revoked != 1 || stats.RetryStored != 2 {
		t.Fatalf("retry stats = %+v, want 1 hit, 1 revoke, 2 stored", stats)
	}
}

func TestRetryCacheStaleAfterRotation(t *testing.T) {
	gate := newECHGate(t, impl.TLSECHConfig{})
	if err := gate.InstallConfigList(1, encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 1))); err != nil {
		t.Fatalf("first install failed: %v", err)
	}
	retry := impl.RetryConfigs{
		Generation: 2,
		ValidUntil: echNow.Add(2 * time.Minute),
		Data:       encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 2)),
	}
	if err := gate.AcceptRetryConfigs("cover.example.net", retry); err != nil {
		t.Fatalf("AcceptRetryConfigs failed: %v", err)
	}
	if _, err := gate.UseRetryConfig("cover.example.net"); err != nil {
		t.Fatalf("retry before rotation failed: %v", err)
	}
	if err := gate.InstallConfigList(2, encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 3))); err != nil {
		t.Fatalf("rotation install failed: %v", err)
	}
	if _, err := gate.UseRetryConfig("cover.example.net"); !errors.Is(err, impl.ErrRetryGeneration) {
		t.Fatalf("stale retry after rotation error = %v, want ErrRetryGeneration", err)
	}
	entry, ok := gate.RetryCache("cover.example.net")
	if !ok || entry.Generation != 2 {
		t.Fatalf("stale cache entry = %+v/%v, want generation 2 still visible", entry, ok)
	}
	if err := gate.InstallConfigList(3, encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 4))); err != nil {
		t.Fatalf("second rotation install failed: %v", err)
	}
	if _, err := gate.UseRetryConfig("cover.example.net"); !errors.Is(err, impl.ErrRetryGeneration) {
		t.Fatalf("stale retry after second rotation error = %v, want ErrRetryGeneration", err)
	}
}

func TestConcurrentInstallAndSelectLinearize(t *testing.T) {
	gate := newECHGate(t, impl.TLSECHConfig{})
	base := encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 1))
	if err := gate.InstallConfigList(1, base); err != nil {
		t.Fatalf("base install failed: %v", err)
	}
	const installers = 12
	const selectors = 16
	const rounds = 40
	var wg sync.WaitGroup
	start := make(chan struct{})
	selectionErrs := make(chan error, selectors*rounds)
	selectionGens := make(chan int, selectors*rounds)
	for i := 0; i < selectors; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for round := 0; round < rounds; round++ {
				selection, err := gate.Select("cover.example.net", []uint16{0xfe0d})
				selectionErrs <- err
				if err == nil {
					selectionGens <- selection.Generation
				}
			}
		}()
	}
	installResults := make(chan error, installers)
	for i := 0; i < installers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			installResults <- gate.InstallConfigList(2, base)
		}()
	}
	close(start)
	wg.Wait()
	close(selectionErrs)
	close(selectionGens)
	close(installResults)
	for err := range selectionErrs {
		if err != nil {
			t.Fatalf("concurrent select error = %v, want nil", err)
		}
	}
	for generation := range selectionGens {
		if generation != 1 && generation != 2 {
			t.Fatalf("concurrent selection generation = %d, want 1 or 2", generation)
		}
	}
	installed, duplicates := 0, 0
	for err := range installResults {
		switch {
		case err == nil:
			installed += 1
		case errors.Is(err, impl.ErrDuplicateGeneration):
			duplicates += 1
		default:
			t.Fatalf("concurrent install error = %v, want nil or ErrDuplicateGeneration", err)
		}
	}
	if installed != 1 || duplicates != installers-1 {
		t.Fatalf("concurrent installs = %d installed and %d duplicates, want 1 and %d", installed, duplicates, installers-1)
	}
	if got := gate.CurrentGeneration(); got != 2 {
		t.Fatalf("generation after concurrent installs = %d, want 2", got)
	}
	if _, err := gate.Select("cover.example.net", []uint16{0xfe0d}); err != nil {
		t.Fatalf("selection after concurrent rotation failed: %v", err)
	}
	if got := gate.Stats().Selected; got != selectors*rounds+1 {
		t.Fatalf("selected counter = %d, want %d", got, selectors*rounds+1)
	}
}

func TestSnapshotRestoreAndFailureAtomicity(t *testing.T) {
	gate := newECHGate(t, impl.TLSECHConfig{})
	if err := gate.InstallConfigList(1, encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 1))); err != nil {
		t.Fatalf("InstallConfigList failed: %v", err)
	}
	retry := impl.RetryConfigs{
		Generation: 2,
		ValidUntil: echNow.Add(2 * time.Minute),
		Data:       encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 2)),
	}
	if err := gate.AcceptRetryConfigs("cover.example.net", retry); err != nil {
		t.Fatalf("AcceptRetryConfigs failed: %v", err)
	}
	if _, err := gate.Select("cover.example.net", []uint16{0xfe0d}); err != nil {
		t.Fatalf("pre-snapshot selection failed: %v", err)
	}
	wantStats := gate.Stats()
	data, err := gate.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned empty data")
	}
	restored := newECHGate(t, impl.TLSECHConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Stats(); got != wantStats {
		t.Fatalf("restored stats = %+v, want %+v", got, wantStats)
	}
	if got := restored.CurrentGeneration(); got != 1 {
		t.Fatalf("restored generation = %d, want 1", got)
	}
	configs, ok := restored.ConfigList(1)
	if !ok || len(configs) != 1 || configs[0].PublicName != "cover.example.net" {
		t.Fatalf("restored ConfigList(1) = %+v/%v, want cover entry", configs, ok)
	}
	selection, err := restored.Select("cover.example.net", []uint16{0xfe0d})
	if err != nil || selection.Generation != 1 {
		t.Fatalf("restored selection = %+v/%v, want generation 1", selection, err)
	}
	entry, ok := restored.RetryCache("cover.example.net")
	if !ok || entry.Generation != 2 {
		t.Fatalf("restored retry cache = %+v/%v, want generation 2", entry, ok)
	}
	retrySelection, err := restored.UseRetryConfig("cover.example.net")
	if err != nil || !retrySelection.Retry || retrySelection.Generation != 2 {
		t.Fatalf("restored retry selection = %+v/%v, want retry generation 2", retrySelection, err)
	}
	beforeFailure := gate.Stats()
	if err := gate.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if got := gate.CurrentGeneration(); got != 1 {
		t.Fatalf("generation after failed restore = %d, want 1", got)
	}
	if _, err := gate.Select("cover.example.net", []uint16{0xfe0d}); err != nil {
		t.Fatalf("selection after failed restore failed: %v", err)
	}
	if entry, ok := gate.RetryCache("cover.example.net"); !ok || entry.Generation != 2 {
		t.Fatalf("retry cache after failed restore = %+v/%v, want generation 2", entry, ok)
	}
	afterFailure := gate.Stats()
	if afterFailure.Installed != beforeFailure.Installed ||
		afterFailure.Rotated != beforeFailure.Rotated ||
		afterFailure.RetryStored != beforeFailure.RetryStored ||
		afterFailure.RetryHits != beforeFailure.RetryHits ||
		afterFailure.Rejected != beforeFailure.Rejected ||
		afterFailure.Revoked != beforeFailure.Revoked ||
		afterFailure.Selected != beforeFailure.Selected+1 {
		t.Fatalf("stats after failed restore = %+v, want %+v plus one selection", afterFailure, beforeFailure)
	}
}
