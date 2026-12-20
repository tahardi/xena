package vm

import (
	"slices"
	"strings"
)

var rebuildParts = map[string]bool{
	"image":                               true,
	"disk":                                true,
	"machine":                             true,
	"network":                             true,
	cloudInitDir + "/user-data.tmpl":      true,
	cloudInitDir + "/meta-data.tmpl":      true,
	cloudInitDir + "/network-config.tmpl": true,
	filesDir + "/firstboot.sh":            true,
}

type Change struct {
	Part    string `json:"part"`
	Rebuild bool   `json:"rebuild"`
}

func Diff(built, want Recipe) []Change {
	if built.Version != want.Version {
		return []Change{{Part: "recipe", Rebuild: true}}
	}

	var changes []Change
	for part, sum := range want.Parts {
		if built.Parts[part] != sum {
			changes = append(changes, Change{Part: part, Rebuild: rebuildParts[part]})
		}
	}

	for part := range built.Parts {
		if _, ok := want.Parts[part]; !ok {
			changes = append(changes, Change{Part: part, Rebuild: rebuildParts[part]})
		}
	}

	slices.SortFunc(changes, func(a, b Change) int { return strings.Compare(a.Part, b.Part) })

	return changes
}

func Describe(changes []Change) string {
	if len(changes) == 0 {
		return recipeUpToDate
	}

	var updates, rebuilds []string
	for _, c := range changes {
		switch {
		case c.Rebuild:
			rebuilds = append(rebuilds, c.Part)
		case filePassPart(c.Part):
			updates = append(updates, c.Part)
		default:
			rebuilds = append(rebuilds, c.Part+" (no in-place update yet)")
		}
	}

	var out []string
	if len(updates) > 0 {
		out = append(out, "update in place with make vm-update: "+strings.Join(updates, ", "))
	}

	if len(rebuilds) > 0 {
		out = append(out, "rebuild: "+strings.Join(rebuilds, ", "))
	}

	return strings.Join(out, "; ")
}

func (c Change) InPlace() bool {
	return !c.Rebuild && filePassPart(c.Part)
}
