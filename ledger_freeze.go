package task

import "encoding/json"

// FreezeLedger exports hosts, generations, key states, windows and client pins
// as an opaque byte string. The encoding is not part of the API contract.
func (l *HostKeyRotationLedger) FreezeLedger() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	state := rotationState{
		Limits:  l.limits,
		Seq:     l.seq,
		Hosts:   make([]HostView, 0, len(l.order)),
		Keys:    make([]KeyView, 0),
		Windows: make([]WindowView, 0, len(l.windowOrder)),
		Pins:    make([]ClientPin, 0, len(l.pins)),
	}
	for _, host := range l.order {
		entry := l.hosts[host]
		state.Hosts = append(state.Hosts, entry.view)
		for _, fingerprint := range entry.order {
			state.Keys = append(state.Keys, *entry.keys[fingerprint])
		}
	}
	for _, windowID := range l.windowOrder {
		state.Windows = append(state.Windows, *l.windows[windowID])
	}
	for _, clientPins := range l.pins {
		for _, pin := range clientPins {
			state.Pins = append(state.Pins, *pin)
		}
	}
	return marshalRotationState(state)
}

// LoadLedger replaces the whole ledger state with a frozen state after
// validating the complete payload. A malformed payload leaves the ledger
// untouched.
func (l *HostKeyRotationLedger) LoadLedger(data []byte) error {
	if len(data) == 0 {
		return ErrBadLedger
	}
	var state rotationState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadLedger
	}
	built, err := buildRotationState(state)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.limits = built.limits
	l.seq = built.seq
	l.hosts = built.hosts
	l.windows = built.windows
	l.pins = built.pins
	l.order = built.order
	l.windowOrder = built.windowOrder
	l.openWindows = built.openWindows
	return nil
}

// rebuiltLedger holds the validated in-memory structures produced from a
// frozen payload so LoadLedger can swap them in atomically.
type rebuiltLedger struct {
	limits      RotationLimits
	seq         uint64
	hosts       map[string]*hostEntry
	windows     map[string]*WindowView
	pins        map[string]map[string]*ClientPin
	order       []string
	windowOrder []string
	openWindows int
}

// validHostState and the helpers below keep the load validation readable.
func validHostState(state string) bool {
	switch state {
	case HostEnrolled, HostRetired:
		return true
	}
	return false
}

func validKeyState(state string) bool {
	switch state {
	case KeyOffered, KeyStaged, KeyPrimary, KeyRetired, KeyRevoked:
		return true
	}
	return false
}

func validWindowState(state string) bool {
	switch state {
	case WindowOpen, WindowSealed, WindowClosed:
		return true
	}
	return false
}

// buildRotationState validates every cross-reference inside a frozen payload
// and rebuilds the indexed in-memory representation.
func buildRotationState(state rotationState) (rebuiltLedger, error) {
	built := rebuiltLedger{
		limits:  state.Limits,
		seq:     state.Seq,
		hosts:   make(map[string]*hostEntry),
		windows: make(map[string]*WindowView),
		pins:    make(map[string]map[string]*ClientPin),
	}
	if !validRotationLimits(state.Limits) {
		return built, ErrBadLedger
	}
	if len(state.Hosts) > state.Limits.MaxHosts {
		return built, ErrBadLedger
	}
	hostSeen := make(map[string]bool, len(state.Hosts))
	for _, host := range state.Hosts {
		if host.Host == "" || host.Generation <= 0 || !validHostState(host.State) {
			return built, ErrBadLedger
		}
		if hostSeen[host.Host] {
			return built, ErrBadLedger
		}
		hostSeen[host.Host] = true
		built.hosts[host.Host] = &hostEntry{view: host, keys: make(map[string]*KeyView)}
		built.order = append(built.order, host.Host)
	}
	keyCount := make(map[string]int)
	primaryGenerations := make(map[string]map[int]bool)
	for _, key := range state.Keys {
		if key.Host == "" || key.Fingerprint == "" || key.Generation <= 0 || !validKeyState(key.State) {
			return built, ErrBadLedger
		}
		entry, ok := built.hosts[key.Host]
		if !ok {
			return built, ErrBadLedger
		}
		if _, exists := entry.keys[key.Fingerprint]; exists {
			return built, ErrBadLedger
		}
		keyCount[key.Host]++
		if keyCount[key.Host] > state.Limits.MaxKeysPerHost {
			return built, ErrBadLedger
		}
		stored := key
		entry.order = append(entry.order, key.Fingerprint)
		entry.keys[key.Fingerprint] = &stored
		if key.State == KeyPrimary {
			if primaryGenerations[key.Host] == nil {
				primaryGenerations[key.Host] = make(map[int]bool)
			}
			if primaryGenerations[key.Host][key.Generation] {
				return built, ErrBadLedger
			}
			primaryGenerations[key.Host][key.Generation] = true
			entry.view.Primary = key.Fingerprint
		}
	}
	for _, entry := range built.hosts {
		if entry.view.State == HostEnrolled && len(entry.order) > 0 && entry.view.Primary == "" {
			return built, ErrBadLedger
		}
		if entry.view.Primary != "" {
			primary, ok := entry.keys[entry.view.Primary]
			if !ok || primary.State != KeyPrimary || primary.Generation != entry.view.Generation {
				return built, ErrBadLedger
			}
		}
	}
	windowSeen := make(map[string]bool, len(state.Windows))
	for _, window := range state.Windows {
		if window.WindowID == "" || !validWindowState(window.State) {
			return built, ErrBadLedger
		}
		if windowSeen[window.WindowID] {
			return built, ErrBadLedger
		}
		windowSeen[window.WindowID] = true
		entry, ok := built.hosts[window.Host]
		if !ok {
			return built, ErrBadLedger
		}
		candidate, ok := entry.keys[window.Candidate]
		if !ok {
			return built, ErrBadLedger
		}
		if window.FromGeneration <= 0 || window.ToGeneration != window.FromGeneration+1 ||
			window.Remaining < 0 || window.FromGeneration > entry.view.Generation {
			return built, ErrBadLedger
		}
		stored := window
		built.windows[window.WindowID] = &stored
		built.windowOrder = append(built.windowOrder, window.WindowID)
		switch window.State {
		case WindowOpen:
			if window.Remaining <= 0 || window.Remaining > state.Limits.MaxOverlap {
				return built, ErrBadLedger
			}
			if entry.window != "" || candidate.State != KeyStaged ||
				candidate.Generation != window.FromGeneration || entry.view.Staged != 1 {
				return built, ErrBadLedger
			}
			entry.window = window.WindowID
			built.openWindows++
		case WindowSealed:
			if window.Remaining != 0 || candidate.State != KeyPrimary ||
				candidate.Generation != window.ToGeneration {
				return built, ErrBadLedger
			}
		case WindowClosed:
			if window.Remaining != 0 || candidate.State != KeyRetired {
				return built, ErrBadLedger
			}
		}
	}
	if built.openWindows > state.Limits.MaxOpenWindows {
		return built, ErrBadLedger
	}
	for _, pin := range state.Pins {
		if pin.Client == "" || pin.Host == "" || pin.Fingerprint == "" || pin.Generation <= 0 {
			return built, ErrBadLedger
		}
		if _, ok := built.hosts[pin.Host]; !ok {
			return built, ErrBadLedger
		}
		hostEntry, ok := built.hosts[pin.Host]
		if !ok {
			return built, ErrBadLedger
		}
		key, ok := hostEntry.keys[pin.Fingerprint]
		if !ok || key.Generation != pin.Generation {
			return built, ErrBadLedger
		}
		if built.pins[pin.Client] == nil {
			built.pins[pin.Client] = make(map[string]*ClientPin)
		}
		if _, exists := built.pins[pin.Client][pin.Host]; exists {
			return built, ErrBadLedger
		}
		stored := pin
		built.pins[pin.Client][pin.Host] = &stored
	}
	return built, nil
}

// rotationState is the internal form sealed inside the opaque frozen ledger. It
// carries host generations, window states, pins and key order so a loaded
// ledger verifies offers at the same generation.
type rotationState struct {
	Limits  RotationLimits
	Seq     uint64
	Hosts   []HostView
	Keys    []KeyView
	Windows []WindowView
	Pins    []ClientPin
}

// marshalRotationState encodes the payload that FreezeLedger seals into its
// opaque envelope.
func marshalRotationState(state rotationState) ([]byte, error) {
	return json.Marshal(state)
}
