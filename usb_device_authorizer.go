package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the usb authorizer.
var (
	ErrInvalidArgument    = errors.New("invalid argument")
	ErrRuleExists         = errors.New("rule already registered")
	ErrRuleNotFound       = errors.New("rule not found")
	ErrRuleCap            = errors.New("rule capacity exhausted")
	ErrDeviceConnected    = errors.New("device already connected")
	ErrDeviceNotFound     = errors.New("device not found")
	ErrDeviceDisconnected = errors.New("device is disconnected")
	ErrDeviceBlocked      = errors.New("device is blocked")
	ErrDeviceDenied       = errors.New("device is denied by policy")
	ErrAlreadyAuthorized  = errors.New("device already authorized")
	ErrInterfaceCap       = errors.New("interface capacity exhausted")
	ErrDeviceCap          = errors.New("device capacity exhausted")
	ErrDeviceInUse        = errors.New("device is still plugged")
	ErrBadSnapshot        = errors.New("malformed snapshot")
)

// Device states kept by the authorizer.
const (
	DeviceConnected    = "connected"
	DeviceAuthorized   = "authorized"
	DeviceBlocked      = "blocked"
	DeviceDisconnected = "disconnected"
)

// AuthorizerConfig bounds one usb authorizer.
type AuthorizerConfig struct {
	MaxRules               int
	MaxDevices             int
	MaxInterfacesPerDevice int
	MaxComparisons         int
}

// Rule is one device policy rule. An empty serial or interface list acts as a
// wildcard.
type Rule struct {
	ID         string
	Vendor     string
	Product    string
	Serial     string
	Allow      bool
	Interfaces []string
}

// Device is one plugged usb device.
type Device struct {
	ID         string
	Vendor     string
	Product    string
	Serial     string
	Interfaces []string
	State      string
	Connection uint64
}

// Decision is the policy answer for one device interface.
type Decision struct {
	Allowed bool
	Rule    string
	Default bool
}

// AuthorizerStats counts the activity of one authorizer.
type AuthorizerStats struct {
	Rules       int
	Devices     int
	Connected   int
	Authorized  int
	Blocked     int
	Plugged     int
	Unplugged   int
	Admitted    int
	Denied      int
	Rejected    int
	Comparisons int
}

type policyKey struct {
	vendor  string
	product string
}

type serialPolicyKey struct {
	vendor  string
	product string
	serial  string
}

type interfacePolicyKey struct {
	vendor        string
	product       string
	interfaceName string
}

type serialInterfacePolicyKey struct {
	vendor        string
	product       string
	serial        string
	interfaceName string
}

// USBAuthorizer evaluates ordered device rules and tracks the authorization
// state of every plugged device.
type USBAuthorizer struct {
	cfg                  AuthorizerConfig
	mu                   sync.Mutex
	seq                  uint64
	ruleSeq              uint64
	rules                []*ruleEntry
	ruleIdx              map[string]*ruleEntry
	devices              map[string]*deviceEntry
	deviceOrder          []string
	defaultAllow         bool
	stats                AuthorizerStats
	wildcardRules        map[policyKey][]*ruleEntry
	serialRules          map[serialPolicyKey][]*ruleEntry
	interfaceRules       map[interfacePolicyKey][]*ruleEntry
	serialInterfaceRules map[serialInterfacePolicyKey][]*ruleEntry
}

// ruleEntry is one rule and its position in the registration order.
type ruleEntry struct {
	rule  Rule
	order uint64
}

// deviceEntry is one device record.
type deviceEntry struct {
	device  Device
	blocked bool
}

// authorizerSnapshot is the serialized form written by Snapshot.
type authorizerSnapshot struct {
	Config         AuthorizerConfig
	Seq            uint64
	Rules          []Rule
	Devices        []Device
	BlockedDevices []string
	DefaultAllow   bool
	Stats          AuthorizerStats
}

// NewUSBAuthorizer builds an empty authorizer with the given bounds.
func NewUSBAuthorizer(cfg AuthorizerConfig) *USBAuthorizer {
	return &USBAuthorizer{
		cfg:                  cfg,
		seq:                  1,
		ruleIdx:              make(map[string]*ruleEntry),
		devices:              make(map[string]*deviceEntry),
		wildcardRules:        make(map[policyKey][]*ruleEntry),
		serialRules:          make(map[serialPolicyKey][]*ruleEntry),
		interfaceRules:       make(map[interfacePolicyKey][]*ruleEntry),
		serialInterfaceRules: make(map[serialInterfacePolicyKey][]*ruleEntry),
	}
}

// Configure replaces the bounds of the authorizer.
func (a *USBAuthorizer) Configure(cfg AuthorizerConfig) error {
	if !validAuthorizerConfig(cfg) {
		return ErrInvalidArgument
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = cfg
	return nil
}

// Config returns the bounds the authorizer was built with.
func (a *USBAuthorizer) Config() AuthorizerConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// Sequence reports the next logical connection sequence number.
func (a *USBAuthorizer) Sequence() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.seq
}

// AddRule appends one device policy rule.
func (a *USBAuthorizer) AddRule(id, vendor, product, serial string, allow bool, interfaces []string) (Rule, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validRuleInput(id, vendor, product, interfaces) {
		a.stats.Rejected++
		return Rule{}, ErrInvalidArgument
	}
	if _, exists := a.ruleIdx[id]; exists {
		return Rule{}, ErrRuleExists
	}
	if len(a.rules) >= a.cfg.MaxRules {
		a.stats.Rejected++
		return Rule{}, ErrRuleCap
	}

	rule := Rule{
		ID:         id,
		Vendor:     vendor,
		Product:    product,
		Serial:     serial,
		Allow:      allow,
		Interfaces: cloneStrings(interfaces),
	}
	entry := &ruleEntry{rule: rule, order: a.ruleSeq + 1}
	a.ruleSeq++
	a.rules = append(a.rules, entry)
	a.ruleIdx[id] = entry
	a.indexRule(entry)
	return cloneRule(rule), nil
}

// RemoveRule drops one policy rule.
func (a *USBAuthorizer) RemoveRule(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	entry, ok := a.ruleIdx[id]
	if !ok {
		a.stats.Rejected++
		return ErrRuleNotFound
	}

	a.unindexRule(entry)
	delete(a.ruleIdx, id)
	active := a.rules[:0]
	for _, candidate := range a.rules {
		if candidate != entry {
			active = append(active, candidate)
		}
	}
	clear(active[len(active):])
	a.rules = active
	return nil
}

// Rule returns one policy rule.
func (a *USBAuthorizer) Rule(id string) (Rule, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.ruleIdx[id]
	if !ok {
		return Rule{}, false
	}
	return cloneRule(entry.rule), true
}

// Rules lists the policy rules in match order.
func (a *USBAuthorizer) Rules() []Rule {
	a.mu.Lock()
	defer a.mu.Unlock()
	rules := make([]Rule, 0, len(a.rules))
	for _, entry := range a.rules {
		rules = append(rules, cloneRule(entry.rule))
	}
	return rules
}

// SetDefaultPolicy replaces the answer used when no rule matches.
func (a *USBAuthorizer) SetDefaultPolicy(allow bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.defaultAllow = allow
	return nil
}

// DefaultPolicy reports the answer used when no rule matches.
func (a *USBAuthorizer) DefaultPolicy() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.defaultAllow
}

// Evaluate answers one interface against the ordered rules.
func (a *USBAuthorizer) Evaluate(vendor, product, serial, iface string) (Decision, error) {
	if vendor == "" || product == "" || iface == "" {
		return Decision{}, ErrInvalidArgument
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.evaluateLocked(vendor, product, serial, iface), nil
}

// Plug records one connected device and assigns a connection generation.
func (a *USBAuthorizer) Plug(id, vendor, product, serial string, interfaces []string) (Device, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validDeviceInput(id, vendor, product, interfaces, a.cfg.MaxInterfacesPerDevice) {
		a.stats.Rejected++
		if len(interfaces) > a.cfg.MaxInterfacesPerDevice {
			return Device{}, ErrInterfaceCap
		}
		return Device{}, ErrInvalidArgument
	}

	if existing, ok := a.devices[id]; ok {
		if existing.device.State != DeviceDisconnected {
			return Device{}, ErrDeviceConnected
		}
		existing.device.Vendor = vendor
		existing.device.Product = product
		existing.device.Serial = serial
		existing.device.Interfaces = cloneStrings(interfaces)
		if existing.blocked {
			existing.device.State = DeviceBlocked
		} else {
			existing.device.State = DeviceConnected
		}
		existing.device.Connection = a.seq
		a.seq++
		a.stats.Plugged++
		return cloneDevice(existing.device), nil
	}

	if len(a.devices) >= a.cfg.MaxDevices {
		a.stats.Rejected++
		return Device{}, ErrDeviceCap
	}

	device := Device{
		ID:         id,
		Vendor:     vendor,
		Product:    product,
		Serial:     serial,
		Interfaces: cloneStrings(interfaces),
		State:      DeviceConnected,
		Connection: a.seq,
	}
	a.seq++
	a.devices[id] = &deviceEntry{device: device}
	a.deviceOrder = append(a.deviceOrder, id)
	a.stats.Plugged++
	return cloneDevice(device), nil
}

// Unplug marks one device as disconnected.
func (a *USBAuthorizer) Unplug(id string) (Device, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	entry, ok := a.devices[id]
	if !ok {
		a.stats.Rejected++
		return Device{}, ErrDeviceNotFound
	}
	if entry.device.State == DeviceDisconnected {
		return Device{}, ErrDeviceDisconnected
	}

	entry.device.State = DeviceDisconnected
	a.stats.Unplugged++
	return cloneDevice(entry.device), nil
}

// Forget removes one disconnected device record.
func (a *USBAuthorizer) Forget(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	entry, ok := a.devices[id]
	if !ok {
		a.stats.Rejected++
		return ErrDeviceNotFound
	}
	if entry.device.State != DeviceDisconnected {
		a.stats.Rejected++
		return ErrDeviceInUse
	}

	delete(a.devices, id)
	order := a.deviceOrder[:0]
	for _, candidate := range a.deviceOrder {
		if candidate != id {
			order = append(order, candidate)
		}
	}
	clear(order[len(order):])
	a.deviceOrder = order
	return nil
}

// Authorize admits one connected device if every interface is allowed.
func (a *USBAuthorizer) Authorize(id string) (Device, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	entry, ok := a.devices[id]
	if !ok {
		a.stats.Rejected++
		return Device{}, ErrDeviceNotFound
	}

	switch entry.device.State {
	case DeviceAuthorized:
		return Device{}, ErrAlreadyAuthorized
	case DeviceBlocked:
		a.stats.Rejected++
		return Device{}, ErrDeviceBlocked
	case DeviceDisconnected:
		a.stats.Rejected++
		return Device{}, ErrDeviceDisconnected
	}

	return a.authorizeConnectedLocked(entry)
}

// Deauthorize returns one authorized device to the connected state.
func (a *USBAuthorizer) Deauthorize(id string) (Device, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	entry, ok := a.devices[id]
	if !ok {
		a.stats.Rejected++
		return Device{}, ErrDeviceNotFound
	}

	switch entry.device.State {
	case DeviceAuthorized:
		entry.device.State = DeviceConnected
		return cloneDevice(entry.device), nil
	case DeviceDisconnected:
		a.stats.Rejected++
		return Device{}, ErrDeviceDisconnected
	case DeviceBlocked:
		a.stats.Rejected++
		return Device{}, ErrDeviceBlocked
	default:
		return Device{}, ErrDeviceConnected
	}
}

// Block blocks one plugged device.
func (a *USBAuthorizer) Block(id string) (Device, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	entry, ok := a.devices[id]
	if !ok {
		a.stats.Rejected++
		return Device{}, ErrDeviceNotFound
	}

	switch entry.device.State {
	case DeviceBlocked:
		return Device{}, ErrDeviceBlocked
	case DeviceDisconnected:
		a.stats.Rejected++
		return Device{}, ErrDeviceDisconnected
	}

	entry.device.State = DeviceBlocked
	entry.blocked = true
	a.stats.Blocked++
	return cloneDevice(entry.device), nil
}

// AuthorizeAll admits every connected device that policy allows.
func (a *USBAuthorizer) AuthorizeAll() int {
	a.mu.Lock()
	defer a.mu.Unlock()

	admitted := 0
	for _, id := range a.deviceOrder {
		entry := a.devices[id]
		if entry == nil || entry.device.State != DeviceConnected {
			continue
		}
		if _, err := a.authorizeConnectedLocked(entry); err == nil {
			admitted++
		}
	}
	return admitted
}

// Device returns one device record.
func (a *USBAuthorizer) Device(id string) (Device, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.devices[id]
	if !ok {
		return Device{}, false
	}
	return cloneDevice(entry.device), true
}

// Devices reports how many device records exist.
func (a *USBAuthorizer) Devices() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.devices)
}

// ConnectedDevices reports how many devices are physically plugged.
func (a *USBAuthorizer) ConnectedDevices() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	count := 0
	for _, entry := range a.devices {
		if entry.device.State != DeviceDisconnected {
			count++
		}
	}
	return count
}

// InterfacesOf lists the interfaces of one device.
func (a *USBAuthorizer) InterfacesOf(id string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.devices[id]
	if !ok {
		return nil
	}
	return cloneStrings(entry.device.Interfaces)
}

// Stats reports the counters of the authorizer.
func (a *USBAuthorizer) Stats() AuthorizerStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.statsSnapshotLocked()
}

// Snapshot exports rules, devices, the default policy and counters.
func (a *USBAuthorizer) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snapshot := authorizerSnapshot{
		Config:       a.cfg,
		Seq:          a.seq,
		Rules:        make([]Rule, 0, len(a.rules)),
		Devices:      make([]Device, 0, len(a.deviceOrder)),
		DefaultAllow: a.defaultAllow,
		Stats:        a.statsSnapshotLocked(),
	}
	for _, entry := range a.rules {
		snapshot.Rules = append(snapshot.Rules, cloneRule(entry.rule))
	}
	for _, id := range a.deviceOrder {
		entry := a.devices[id]
		if entry != nil {
			snapshot.Devices = append(snapshot.Devices, cloneDevice(entry.device))
			if entry.blocked {
				snapshot.BlockedDevices = append(snapshot.BlockedDevices, entry.device.ID)
			}
		}
	}
	return marshalAuthorizerSnapshot(snapshot)
}

// Restore replaces the whole authorizer state with a snapshot.
func (a *USBAuthorizer) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot authorizerSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil || !validAuthorizerSnapshot(snapshot) {
		return ErrBadSnapshot
	}

	next := NewUSBAuthorizer(snapshot.Config)
	next.seq = snapshot.Seq
	next.ruleSeq = uint64(len(snapshot.Rules))
	next.defaultAllow = snapshot.DefaultAllow
	next.stats = snapshot.Stats
	blockedIDs := make(map[string]struct{}, len(snapshot.BlockedDevices))
	for _, id := range snapshot.BlockedDevices {
		blockedIDs[id] = struct{}{}
	}

	for index, rule := range snapshot.Rules {
		stored := cloneRule(rule)
		entry := &ruleEntry{rule: stored, order: uint64(index + 1)}
		next.rules = append(next.rules, entry)
		next.ruleIdx[stored.ID] = entry
		next.indexRule(entry)
	}
	for _, device := range snapshot.Devices {
		stored := cloneDevice(device)
		entry := &deviceEntry{device: stored}
		if _, blocked := blockedIDs[stored.ID]; blocked || stored.State == DeviceBlocked {
			entry.blocked = true
		}
		next.devices[stored.ID] = entry
		next.deviceOrder = append(next.deviceOrder, stored.ID)
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = next.cfg
	a.seq = next.seq
	a.ruleSeq = next.ruleSeq
	a.rules = next.rules
	a.ruleIdx = next.ruleIdx
	a.devices = next.devices
	a.deviceOrder = next.deviceOrder
	a.defaultAllow = next.defaultAllow
	a.stats = next.stats
	a.wildcardRules = next.wildcardRules
	a.serialRules = next.serialRules
	a.interfaceRules = next.interfaceRules
	a.serialInterfaceRules = next.serialInterfaceRules
	return nil
}

func (a *USBAuthorizer) authorizeConnectedLocked(entry *deviceEntry) (Device, error) {
	for _, iface := range entry.device.Interfaces {
		decision := a.evaluateLocked(entry.device.Vendor, entry.device.Product, entry.device.Serial, iface)
		if !decision.Allowed {
			a.stats.Denied++
			a.stats.Rejected++
			return Device{}, ErrDeviceDenied
		}
	}

	entry.device.State = DeviceAuthorized
	a.stats.Admitted++
	return cloneDevice(entry.device), nil
}

// evaluateLocked finds the earliest ordered rule covering one interface.
//
// The four indexes partition rules by the two wildcard dimensions. Each
// posting list is already in registration order, so at most four list heads
// must be compared to recover the globally first matching rule.
func (a *USBAuthorizer) evaluateLocked(vendor, product, serial, iface string) Decision {
	var candidates [4]*ruleEntry
	count := 0

	if list := a.wildcardRules[policyKey{vendor: vendor, product: product}]; len(list) > 0 {
		candidates[count] = list[0]
		count++
	}
	if list := a.serialRules[serialPolicyKey{vendor: vendor, product: product, serial: serial}]; len(list) > 0 {
		candidates[count] = list[0]
		count++
	}
	if list := a.interfaceRules[interfacePolicyKey{vendor: vendor, product: product, interfaceName: iface}]; len(list) > 0 {
		candidates[count] = list[0]
		count++
	}
	if list := a.serialInterfaceRules[serialInterfacePolicyKey{
		vendor:        vendor,
		product:       product,
		serial:        serial,
		interfaceName: iface,
	}]; len(list) > 0 {
		candidates[count] = list[0]
		count++
	}

	a.stats.Comparisons += count
	if count == 0 {
		return Decision{Allowed: a.defaultAllow, Default: true}
	}

	best := candidates[0]
	for index := 1; index < count; index++ {
		if candidates[index].order < best.order {
			best = candidates[index]
		}
	}
	return Decision{Allowed: best.rule.Allow, Rule: best.rule.ID}
}

func (a *USBAuthorizer) indexRule(entry *ruleEntry) {
	rule := entry.rule
	policyKey := policyKey{vendor: rule.Vendor, product: rule.Product}

	if rule.Serial == "" {
		if len(rule.Interfaces) == 0 {
			a.wildcardRules[policyKey] = append(a.wildcardRules[policyKey], entry)
			return
		}
		for _, iface := range rule.Interfaces {
			key := interfacePolicyKey{vendor: rule.Vendor, product: rule.Product, interfaceName: iface}
			a.interfaceRules[key] = append(a.interfaceRules[key], entry)
		}
		return
	}

	if len(rule.Interfaces) == 0 {
		key := serialPolicyKey{vendor: rule.Vendor, product: rule.Product, serial: rule.Serial}
		a.serialRules[key] = append(a.serialRules[key], entry)
		return
	}

	for _, iface := range rule.Interfaces {
		key := serialInterfacePolicyKey{
			vendor:        rule.Vendor,
			product:       rule.Product,
			serial:        rule.Serial,
			interfaceName: iface,
		}
		a.serialInterfaceRules[key] = append(a.serialInterfaceRules[key], entry)
	}
}

func (a *USBAuthorizer) unindexRule(entry *ruleEntry) {
	rule := entry.rule
	policyKey := policyKey{vendor: rule.Vendor, product: rule.Product}

	if rule.Serial == "" {
		if len(rule.Interfaces) == 0 {
			a.wildcardRules[policyKey] = removeRulePointer(a.wildcardRules[policyKey], entry)
			if len(a.wildcardRules[policyKey]) == 0 {
				delete(a.wildcardRules, policyKey)
			}
			return
		}
		for _, iface := range rule.Interfaces {
			key := interfacePolicyKey{vendor: rule.Vendor, product: rule.Product, interfaceName: iface}
			a.interfaceRules[key] = removeRulePointer(a.interfaceRules[key], entry)
			if len(a.interfaceRules[key]) == 0 {
				delete(a.interfaceRules, key)
			}
		}
		return
	}

	if len(rule.Interfaces) == 0 {
		key := serialPolicyKey{vendor: rule.Vendor, product: rule.Product, serial: rule.Serial}
		a.serialRules[key] = removeRulePointer(a.serialRules[key], entry)
		if len(a.serialRules[key]) == 0 {
			delete(a.serialRules, key)
		}
		return
	}

	for _, iface := range rule.Interfaces {
		key := serialInterfacePolicyKey{
			vendor:        rule.Vendor,
			product:       rule.Product,
			serial:        rule.Serial,
			interfaceName: iface,
		}
		a.serialInterfaceRules[key] = removeRulePointer(a.serialInterfaceRules[key], entry)
		if len(a.serialInterfaceRules[key]) == 0 {
			delete(a.serialInterfaceRules, key)
		}
	}
}

func (a *USBAuthorizer) statsSnapshotLocked() AuthorizerStats {
	stats := a.stats
	stats.Rules = len(a.rules)
	stats.Devices = len(a.devices)
	stats.Connected = 0
	stats.Authorized = 0
	for _, entry := range a.devices {
		switch entry.device.State {
		case DeviceConnected:
			stats.Connected++
		case DeviceAuthorized:
			stats.Authorized++
		}
	}
	return stats
}

func validRuleInput(id, vendor, product string, interfaces []string) bool {
	if id == "" || vendor == "" || product == "" {
		return false
	}
	for _, iface := range interfaces {
		if iface == "" {
			return false
		}
	}
	return true
}

func validDeviceInput(id, vendor, product string, interfaces []string, maxInterfaces int) bool {
	if id == "" || vendor == "" || product == "" {
		return false
	}
	if len(interfaces) > maxInterfaces {
		return false
	}
	for _, iface := range interfaces {
		if iface == "" {
			return false
		}
	}
	return true
}

func validAuthorizerConfig(cfg AuthorizerConfig) bool {
	return cfg.MaxRules > 0 && cfg.MaxDevices > 0 && cfg.MaxInterfacesPerDevice > 0 && cfg.MaxComparisons > 0
}

func validAuthorizerSnapshot(snapshot authorizerSnapshot) bool {
	if !validAuthorizerConfig(snapshot.Config) || snapshot.Seq == 0 {
		return false
	}

	ruleIDs := make(map[string]struct{}, len(snapshot.Rules))
	for _, rule := range snapshot.Rules {
		if rule.ID == "" || rule.Vendor == "" || rule.Product == "" {
			return false
		}
		if _, exists := ruleIDs[rule.ID]; exists {
			return false
		}
		ruleIDs[rule.ID] = struct{}{}
		for _, iface := range rule.Interfaces {
			if iface == "" {
				return false
			}
		}
	}

	deviceIDs := make(map[string]struct{}, len(snapshot.Devices))
	for _, device := range snapshot.Devices {
		if device.ID == "" || device.Vendor == "" || device.Product == "" || device.Connection == 0 {
			return false
		}
		switch device.State {
		case DeviceConnected, DeviceAuthorized, DeviceBlocked, DeviceDisconnected:
		default:
			return false
		}
		if _, exists := deviceIDs[device.ID]; exists {
			return false
		}
		deviceIDs[device.ID] = struct{}{}
		for _, iface := range device.Interfaces {
			if iface == "" {
				return false
			}
		}
	}

	blockedIDs := make(map[string]struct{}, len(snapshot.BlockedDevices))
	for _, id := range snapshot.BlockedDevices {
		if id == "" {
			return false
		}
		if _, exists := deviceIDs[id]; !exists {
			return false
		}
		if _, exists := blockedIDs[id]; exists {
			return false
		}
		blockedIDs[id] = struct{}{}
	}
	return true
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func cloneRule(rule Rule) Rule {
	rule.Interfaces = cloneStrings(rule.Interfaces)
	return rule
}

func cloneDevice(device Device) Device {
	device.Interfaces = cloneStrings(device.Interfaces)
	return device
}

func removeRulePointer(list []*ruleEntry, target *ruleEntry) []*ruleEntry {
	filtered := make([]*ruleEntry, 0, len(list))
	for _, entry := range list {
		if entry != target {
			filtered = append(filtered, entry)
		}
	}
	return filtered
}

// marshalAuthorizerSnapshot encodes a snapshot.
func marshalAuthorizerSnapshot(snapshot authorizerSnapshot) ([]byte, error) {
	return json.Marshal(snapshot)
}
