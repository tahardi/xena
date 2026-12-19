package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/tahardi/xena/internal/secrets"
)

const nameArgs = 2

var errUsage = errors.New("usage: xena secrets put|verify|delete NAME, or xena secrets list|verify|migrate")

func runSecrets(ctx context.Context, store secrets.Store, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}

	switch {
	case args[0] == "list":
		return listSecrets(ctx, store, args[1:], out)
	case args[0] == "migrate":
		return migrateSecrets(ctx, store, args[1:], out)
	case len(args) == 1 && args[0] == "verify":
		return verifyBundle(ctx, store, out)
	}

	if len(args) != nameArgs {
		return errUsage
	}

	name := args[1]
	switch args[0] {
	case "put":
		// Put keeps the card's Shared Contracts signature, which takes no context.
		return store.Put(name, in) //nolint:contextcheck
	case "verify":
		if _, err := store.Get(ctx, name); err != nil {
			return err
		}

		_, err := fmt.Fprintln(out, "ok", name)
		return err
	case "delete":
		return store.Delete(ctx, name)
	default:
		return fmt.Errorf("%w: secrets %s", errUnknownCommand, args[0])
	}
}

func verifyBundle(ctx context.Context, store secrets.Store, out io.Writer) error {
	bundle, err := store.All(ctx)
	if err != nil {
		return err
	}

	n := len(bundle)
	for _, value := range bundle {
		clear(value)
	}

	_, err = fmt.Fprintf(out, "bundle decrypts and holds %d secrets\n", n)
	return err
}

func migrateSecrets(ctx context.Context, store secrets.Store, args []string, out io.Writer) error {
	if len(args) != 0 {
		return errUsage
	}

	moved, already, err := store.Migrate(ctx)
	if err != nil {
		return err
	}

	old := slices.Sorted(slices.Values(append(moved, already...)))
	if len(old) == 0 {
		_, err = fmt.Fprintln(out, "no old secret files to move")
		return err
	}

	files := make([]string, len(old))
	for i, name := range old {
		files[i] = name + ".age"
	}

	done := "nothing new to move"
	if len(moved) > 0 {
		done = fmt.Sprintf("moved %d secrets into one file", len(moved))
	}

	_, err = fmt.Fprintf(out, "%s, delete the old %s files when you are happy\n", done, strings.Join(files, ", "))
	return err
}

func listSecrets(ctx context.Context, store secrets.Store, args []string, out io.Writer) error {
	if len(args) != 0 {
		return errUsage
	}

	names, err := store.List(ctx)
	if err != nil {
		return err
	}

	for _, name := range names {
		if _, err := fmt.Fprintln(out, name); err != nil {
			return err
		}
	}

	return nil
}
