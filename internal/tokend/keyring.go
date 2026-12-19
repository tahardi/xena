package tokend

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"
)

const grantTTL = 4 * time.Hour

type SecretStore interface {
	Get(ctx context.Context, name string) ([]byte, error)
	Version(name string) (string, error)
}

type grant struct {
	value   []byte
	version string
}

type Keyring struct {
	store  SecretStore
	now    func() time.Time
	ttl    time.Duration
	mu     sync.Mutex
	grants map[string]grant
	until  time.Time
	timer  *time.Timer
}

func NewKeyring(store SecretStore, now func() time.Time, ttl time.Duration) *Keyring {
	return &Keyring{store: store, now: now, ttl: ttl, grants: map[string]grant{}}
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

	held, ok := k.grants[name]
	if ok && held.version == version {
		return slices.Clone(held.value), nil
	}

	if ok {
		clear(held.value)
		delete(k.grants, name)
	}

	value, err := k.store.Get(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("unlocking secret %s: %w", name, err)
	}

	if len(k.grants) == 0 {
		k.until = now.Add(k.ttl)
		k.startTimer()
	}

	k.grants[name] = grant{value: value, version: version}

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
	for name, held := range k.grants {
		clear(held.value)
		delete(k.grants, name)
	}
}
