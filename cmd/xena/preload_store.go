package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/tahardi/xena/internal/secrets"
)

var errNotLoaded = errors.New("refusing to save a secret before the secrets are loaded")

type bundleStore interface {
	All(ctx context.Context) (map[string][]byte, error)
	WriteAll(ctx context.Context, bundle map[string][]byte, stamp string) error
	Stamp() (string, error)
}

type preloadStore struct {
	store    bundleStore
	announce func(ctx context.Context)
	values   map[string][]byte
	stamp    string
	loaded   bool
}

func newPreloadStore(store bundleStore, announce func(ctx context.Context)) *preloadStore {
	return &preloadStore{store: store, announce: announce, values: map[string][]byte{}}
}

func (s *preloadStore) Load(ctx context.Context, names ...string) error {
	s.announce(ctx)

	stamp, err := s.store.Stamp()
	if err != nil {
		return fmt.Errorf("preloading secrets: %w", err)
	}

	values, err := s.store.All(ctx)
	if err != nil {
		return fmt.Errorf("preloading secrets: %w", err)
	}

	s.Close()
	s.values = values
	s.stamp = stamp

	for _, name := range names {
		if _, ok := values[name]; !ok {
			s.Close()
			return fmt.Errorf("preloading secrets: %s: %w", name, secrets.ErrNotFound)
		}
	}

	s.loaded = true

	return nil
}

func (s *preloadStore) Get(_ context.Context, name string) ([]byte, error) {
	value, ok := s.values[name]
	if !ok {
		return nil, fmt.Errorf("reading secret %s: %w", name, secrets.ErrNotFound)
	}

	return slices.Clone(value), nil
}

func (s *preloadStore) Put(name string, value io.Reader) error {
	if !s.loaded {
		return errNotLoaded
	}

	data, err := io.ReadAll(value)
	if err != nil {
		clear(data)
		return fmt.Errorf("reading secret %s: %w", name, err)
	}

	next := maps.Clone(s.values)
	next[name] = data

	if err := s.store.WriteAll(context.Background(), next, s.stamp); err != nil {
		clear(data)
		return fmt.Errorf("saving secret %s: %w", name, err)
	}

	clear(s.values[name])
	s.values[name] = data

	stamp, err := s.store.Stamp()
	if err != nil {
		return fmt.Errorf("checking saved secret %s: %w", name, err)
	}

	s.stamp = stamp

	return nil
}

func (s *preloadStore) Close() {
	for name, value := range s.values {
		clear(value)
		delete(s.values, name)
	}

	s.loaded = false
}
