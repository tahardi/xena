package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"

	"github.com/tahardi/xena/internal/vm"
)

type preloadStore struct {
	store  vm.SecretStore
	values map[string][]byte
}

func newPreloadStore(ctx context.Context, store vm.SecretStore, names ...string) (*preloadStore, error) {
	s := &preloadStore{store: store, values: make(map[string][]byte, len(names))}

	for _, name := range names {
		value, err := store.Get(ctx, name)
		if err != nil {
			s.Close()
			return nil, fmt.Errorf("preloading secrets: %w", err)
		}

		s.values[name] = value
	}

	return s, nil
}

func (s *preloadStore) Get(ctx context.Context, name string) ([]byte, error) {
	if value, ok := s.values[name]; ok {
		return slices.Clone(value), nil
	}

	return s.store.Get(ctx, name)
}

func (s *preloadStore) Put(name string, value io.Reader) error {
	data, err := io.ReadAll(value)
	if err != nil {
		clear(data)
		return fmt.Errorf("reading secret %s: %w", name, err)
	}

	if err := s.store.Put(name, bytes.NewReader(data)); err != nil {
		clear(data)
		return err
	}

	clear(s.values[name])
	s.values[name] = data

	return nil
}

func (s *preloadStore) Close() {
	for name, value := range s.values {
		clear(value)
		delete(s.values, name)
	}
}
