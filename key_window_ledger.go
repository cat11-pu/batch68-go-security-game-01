package task

// OpenWindow opens one rotation overlap window for a host. The candidate key
// must already be offered and must not be the host's primary key. During the
// overlap both the current primary and the staged candidate are acceptable.
func (l *HostKeyRotationLedger) OpenWindow(host, fingerprint string, overlap int) (WindowView, error) {
	if host == "" || fingerprint == "" {
		return WindowView{}, ErrInvalidArgument
	}
	if overlap <= 0 || overlap > l.limits.MaxOverlap {
		return WindowView{}, ErrOverlapInvalid
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.hosts[host]
	if !ok {
		return WindowView{}, ErrHostUnknown
	}
	if entry.view.State == HostRetired {
		return WindowView{}, ErrHostRetired
	}
	if entry.window != "" {
		return WindowView{}, ErrWindowExists
	}
	key, ok := entry.keys[fingerprint]
	if !ok {
		return WindowView{}, ErrKeyUnknown
	}
	switch key.State {
	case KeyRevoked:
		return WindowView{}, ErrKeyRevoked
	case KeyRetired:
		return WindowView{}, ErrKeyRetired
	case KeyPrimary, KeyStaged:
		return WindowView{}, ErrInvalidArgument
	}
	if key.Generation != entry.view.Generation {
		return WindowView{}, ErrGenerationMismatch
	}
	if l.openWindows >= l.limits.MaxOpenWindows {
		return WindowView{}, ErrWindowCap
	}
	window := &WindowView{
		WindowID:       l.nextWindowID(),
		Host:           host,
		Candidate:      fingerprint,
		FromGeneration: entry.view.Generation,
		ToGeneration:   entry.view.Generation + 1,
		State:          WindowOpen,
		Remaining:      overlap,
	}
	l.windows[window.WindowID] = window
	entry.window = window.WindowID
	l.windowOrder = append(l.windowOrder, window.WindowID)
	key.State = KeyStaged
	entry.view.Staged = 1
	l.openWindows++
	return *window, nil
}

// WindowOf returns the public view of one rotation window.
func (l *HostKeyRotationLedger) WindowOf(windowID string) (WindowView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	window, ok := l.windows[windowID]
	if !ok {
		return WindowView{}, false
	}
	return *window, true
}

// WindowsOf lists the rotation windows of one host in open order.
func (l *HostKeyRotationLedger) WindowsOf(host string) []WindowView {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.hosts[host]; !ok {
		return nil
	}
	windows := make([]WindowView, 0)
	for _, windowID := range l.windowOrder {
		window := l.windows[windowID]
		if window.Host == host {
			windows = append(windows, *window)
		}
	}
	return windows
}

// SealWindow promotes the staged candidate to primary, retires the previous
// primary and advances the host generation.
func (l *HostKeyRotationLedger) SealWindow(windowID string) (HostView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	window, ok := l.windows[windowID]
	if !ok {
		return HostView{}, ErrWindowUnknown
	}
	if window.State == WindowSealed {
		return HostView{}, ErrWindowSealed
	}
	if window.State == WindowClosed {
		return HostView{}, ErrWindowClosed
	}
	entry, ok := l.hosts[window.Host]
	if !ok {
		return HostView{}, ErrHostUnknown
	}
	if entry.view.State == HostRetired {
		return HostView{}, ErrHostRetired
	}
	candidate, ok := entry.keys[window.Candidate]
	if !ok {
		return HostView{}, ErrKeyUnknown
	}
	if candidate.State == KeyRevoked {
		return HostView{}, ErrKeyRevoked
	}
	if candidate.State != KeyStaged {
		return HostView{}, ErrBadLedger
	}
	previous, ok := entry.keys[entry.view.Primary]
	if !ok || previous.State != KeyPrimary {
		return HostView{}, ErrBadLedger
	}
	previous.State = KeyRetired
	candidate.State = KeyPrimary
	candidate.Generation = window.ToGeneration
	entry.view.Primary = window.Candidate
	entry.view.Generation = window.ToGeneration
	entry.view.Staged = 0
	entry.window = ""
	window.State = WindowSealed
	window.Remaining = 0
	l.openWindows--
	return entry.view, nil
}

// CloseWindow closes one overlap window without promoting its candidate. The
// staged candidate is retired and the previous primary remains current.
func (l *HostKeyRotationLedger) CloseWindow(windowID string) (WindowView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	window, ok := l.windows[windowID]
	if !ok {
		return WindowView{}, ErrWindowUnknown
	}
	if window.State == WindowSealed {
		return WindowView{}, ErrWindowSealed
	}
	if window.State == WindowClosed {
		return WindowView{}, ErrWindowClosed
	}
	entry, ok := l.hosts[window.Host]
	if !ok {
		return WindowView{}, ErrHostUnknown
	}
	candidate, ok := entry.keys[window.Candidate]
	if !ok {
		return WindowView{}, ErrKeyUnknown
	}
	candidate.State = KeyRetired
	window.State = WindowClosed
	window.Remaining = 0
	entry.window = ""
	entry.view.Staged = 0
	l.openWindows--
	return *window, nil
}

// RevokeKey revokes one host key. A revoked primary stops verifying offers
// until another key is promoted.
func (l *HostKeyRotationLedger) RevokeKey(host, fingerprint string) (KeyView, error) {
	if host == "" || fingerprint == "" {
		return KeyView{}, ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.hosts[host]
	if !ok {
		return KeyView{}, ErrHostUnknown
	}
	key, ok := entry.keys[fingerprint]
	if !ok {
		return KeyView{}, ErrKeyUnknown
	}
	if key.State == KeyRevoked {
		return *key, ErrKeyRevoked
	}
	key.State = KeyRevoked
	return *key, nil
}

// KeyCount reports how many keys one host holds.
func (l *HostKeyRotationLedger) KeyCount(host string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.hosts[host]
	if !ok {
		return 0
	}
	return len(entry.order)
}

// WindowCount reports how many rotation windows are held.
func (l *HostKeyRotationLedger) WindowCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.windows)
}
