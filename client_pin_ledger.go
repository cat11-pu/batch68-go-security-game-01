package task

// VerifyOffer checks one client offer against the host's current primary key or
// the staged candidate of an open overlap window. A client with a pin for the
// host must present the pinned fingerprint and no older generation.
func (l *HostKeyRotationLedger) VerifyOffer(client, host, fingerprint string, generation int) (Verification, error) {
	if client == "" || host == "" || fingerprint == "" || generation <= 0 {
		return Verification{}, ErrInvalidArgument
	}
	l.mu.Lock()
	entry, ok := l.hosts[host]
	if !ok {
		l.mu.Unlock()
		return Verification{}, ErrHostUnknown
	}
	if entry.view.State == HostRetired {
		l.mu.Unlock()
		return Verification{}, ErrHostRetired
	}
	pin, pinned := l.pins[client][host]
	if pinned {
		if fingerprint != pin.Fingerprint {
			l.mu.Unlock()
			return Verification{}, ErrPinMismatch
		}
		if generation < pin.Generation {
			l.mu.Unlock()
			return Verification{}, ErrGenerationMismatch
		}
	}
	key, ok := entry.keys[fingerprint]
	if !ok {
		l.mu.Unlock()
		return Verification{Host: host, Fingerprint: fingerprint, Generation: generation, Comparisons: 0}, ErrKeyUnknown
	}
	switch key.State {
	case KeyRevoked:
		l.mu.Unlock()
		return Verification{Host: host, Fingerprint: fingerprint, Generation: generation, Comparisons: 1}, ErrKeyRevoked
	case KeyRetired:
		l.mu.Unlock()
		return Verification{Host: host, Fingerprint: fingerprint, Generation: generation, Comparisons: 1}, ErrKeyRetired
	}
	if generation != key.Generation {
		l.mu.Unlock()
		return Verification{Host: host, Fingerprint: fingerprint, Generation: generation, Comparisons: 1}, ErrGenerationMismatch
	}
	trusted := false
	switch key.State {
	case KeyPrimary:
		trusted = entry.view.Generation == key.Generation && entry.view.Primary == fingerprint
	case KeyStaged:
		windowID := entry.window
		window, open := l.windows[windowID]
		trusted = open && window.State == WindowOpen && window.Candidate == fingerprint &&
			window.FromGeneration == entry.view.Generation
	}
	l.mu.Unlock()
	return Verification{
		Host:        host,
		Fingerprint: fingerprint,
		Generation:  key.Generation,
		Trusted:     trusted,
		Comparisons: 1,
	}, nil
}

// PinClient records or replaces one client side host key pin.
func (l *HostKeyRotationLedger) PinClient(client, host, fingerprint string, generation int) (ClientPin, error) {
	if client == "" || host == "" || fingerprint == "" || generation <= 0 {
		return ClientPin{}, ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.hosts[host]
	if !ok {
		return ClientPin{}, ErrHostUnknown
	}
	if entry.view.State == HostRetired {
		return ClientPin{}, ErrHostRetired
	}
	key, ok := entry.keys[fingerprint]
	if !ok {
		return ClientPin{}, ErrKeyUnknown
	}
	if generation != key.Generation {
		return ClientPin{}, ErrGenerationMismatch
	}
	pin := &ClientPin{
		Client:      client,
		Host:        host,
		Fingerprint: fingerprint,
		Generation:  generation,
	}
	if l.pins[client] == nil {
		l.pins[client] = make(map[string]*ClientPin)
	}
	l.pins[client][host] = pin
	return *pin, nil
}

// PinOf returns the pin one client holds for one host.
func (l *HostKeyRotationLedger) PinOf(client, host string) (ClientPin, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	pin, ok := l.pins[client][host]
	if !ok {
		return ClientPin{}, false
	}
	return *pin, true
}

// ForgetClient removes every pin held by one client and returns how many pins
// were removed.
func (l *HostKeyRotationLedger) ForgetClient(client string) (int, error) {
	if client == "" {
		return 0, ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	removed := 0
	if clientPins, ok := l.pins[client]; ok {
		removed = len(clientPins)
		delete(l.pins, client)
	}
	return removed, nil
}
