package tokend

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

const grantTTL = 4 * time.Hour

var ErrNotHeld = errors.New("secret is not in the secrets file")

type SecretStore interface {
	All(ctx context.Context) (map[string][]byte, error)
	Version(name string) (string, error)
}

type Keyring struct {
	store   SecretStore
	now     func() time.Time
	ttl     time.Duration
	mu      sync.Mutex
	grants  map[string][]byte
	version string
	until   time.Time
	timer   *time.Timer
}

func NewKeyring(store SecretStore, now func() time.Time, ttl time.Duration) *Keyring {
	return &Keyring{store: store, now: now, ttl: ttl, grants: map[string][]byte{}}
}

func NewDefaultKeyring(store SecretStore) *Keyring {
	return NewKeyring(store, time.Now, grantTTL)
}

func (k *Keyring) Get(ctx context.Context, name string) ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	now := k.now()

	if !now.Before(k.until) {
		k.clear()
	}

	version, err := k.store.Version(name)
	if err != nil {
		return nil, fmt.Errorf("checking secret %s: %w", name, err)
	}

	if value, ok := k.grants[name]; ok && k.version == version {
		return slices.Clone(value), nil
	}

	fresh := len(k.grants) == 0
	k.clear()

	values, err := k.store.All(ctx)
	if err != nil {
		return nil, fmt.Errorf("unlocking secrets for %s: %w", name, err)
	}

	if fresh {
		k.until = now.Add(k.ttl)
		k.startTimer()
	}

	k.grants = values
	k.version = version

	value, ok := values[name]
	if !ok {
		return nil, fmt.Errorf("reading secret %s: %w", name, ErrNotHeld)
	}

	return slices.Clone(value), nil
}

func (k *Keyring) startTimer() {
	if k.timer != nil {
		k.timer.Stop()
	}

	k.timer = time.AfterFunc(k.ttl, k.expire)
}

func (k *Keyring) expire() {
	k.mu.Lock()
	defer k.mu.Unlock()

	k.clear()
}

func (k *Keyring) clear() {
	for name, value := range k.grants {
		clear(value)
		delete(k.grants, name)
	}
}
