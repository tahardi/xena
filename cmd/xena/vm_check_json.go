package main

import (
	"encoding/json"
	"errors"
	"io"

	"github.com/tahardi/xena/internal/vm"
)

const vmCheckVersion = 1

type vmCheckJSON struct {
	Version          int             `json:"version"`
	UpToDate         bool            `json:"up_to_date"`
	NeedsRebuild     bool            `json:"needs_rebuild"`
	Recorded         bool            `json:"recorded"`
	DotclaudeChecked bool            `json:"dotclaude_checked"`
	Summary          string          `json:"summary"`
	Changes          []vmCheckChange `json:"changes"`
}

type vmCheckChange struct {
	Part    string `json:"part"`
	InPlace bool   `json:"in_place"`
}

func printVMCheckJSON(out io.Writer, check vm.RecipeCheck, err error) error {
	if err != nil && !errors.Is(err, vm.ErrStale) {
		return err
	}

	result := vmCheckJSON{
		Version:          vmCheckVersion,
		UpToDate:         err == nil,
		NeedsRebuild:     !check.Recorded,
		Recorded:         check.Recorded,
		DotclaudeChecked: check.DotclaudeChecked,
		Summary:          check.Detail,
		Changes:          []vmCheckChange{},
	}

	for _, c := range check.Changes {
		result.Changes = append(result.Changes, vmCheckChange{Part: c.Part, InPlace: c.InPlace()})
		if !c.InPlace() {
			result.NeedsRebuild = true
		}
	}

	if encodeErr := json.NewEncoder(out).Encode(result); encodeErr != nil {
		return encodeErr
	}

	return err
}
