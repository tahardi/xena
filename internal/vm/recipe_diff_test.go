package vm_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/vm"
)

func recipe(parts map[string]string) vm.Recipe {
	return vm.Recipe{Version: 1, Parts: parts}
}

func TestDiff(t *testing.T) {
	tests := []struct {
		name  string
		built vm.Recipe
		want  vm.Recipe
		diff  []vm.Change
	}{
		{
			name:  "happy path - same recipe",
			built: recipe(map[string]string{"claude": "a", "image": "b"}),
			want:  recipe(map[string]string{"claude": "a", "image": "b"}),
		},
		{
			name:  "happy path - agent changed",
			built: recipe(map[string]string{"vm/agent/xena-agent": "a", "image": "b"}),
			want:  recipe(map[string]string{"vm/agent/xena-agent": "c", "image": "b"}),
			diff:  []vm.Change{{Part: "vm/agent/xena-agent", Rebuild: false}},
		},
		{
			name:  "happy path - sorted by part",
			built: recipe(map[string]string{"image": "a", "claude": "b"}),
			want:  recipe(map[string]string{"image": "c", "claude": "d"}),
			diff:  []vm.Change{{Part: "claude", Rebuild: false}, {Part: "image", Rebuild: true}},
		},
		{
			name:  "happy path - part only in the build",
			built: recipe(map[string]string{"image": "a", "vm/guard/old.sh": "b"}),
			want:  recipe(map[string]string{"image": "a"}),
			diff:  []vm.Change{{Part: "vm/guard/old.sh", Rebuild: false}},
		},
		{
			name:  "happy path - part only now",
			built: recipe(map[string]string{"image": "a"}),
			want:  recipe(map[string]string{"image": "a", "vm/guard/new.sh": "b"}),
			diff:  []vm.Change{{Part: "vm/guard/new.sh", Rebuild: false}},
		},
		{
			name:  "happy path - firstboot needs a rebuild",
			built: recipe(map[string]string{"vm/cloud-init/files/firstboot.sh": "a"}),
			want:  recipe(map[string]string{"vm/cloud-init/files/firstboot.sh": "b"}),
			diff:  []vm.Change{{Part: "vm/cloud-init/files/firstboot.sh", Rebuild: true}},
		},
		{
			name:  "happy path - version differs",
			built: vm.Recipe{Version: 0, Parts: map[string]string{"image": "a"}},
			want:  recipe(map[string]string{"image": "a"}),
			diff:  []vm.Change{{Part: "recipe", Rebuild: true}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			built, want := tt.built, tt.want

			// when
			got := vm.Diff(built, want)

			// then
			require.Equal(t, tt.diff, got)
		})
	}
}

func TestDescribe(t *testing.T) {
	tests := []struct {
		name    string
		changes []vm.Change
		want    string
	}{
		{name: "happy path - nil", want: "up to date"},
		{
			name:    "happy path - updates only",
			changes: []vm.Change{{Part: "keys"}, {Part: "vm/agent/xena-agent"}},
			want:    "update in place with make vm-update: keys, vm/agent/xena-agent",
		},
		{
			name:    "happy path - rebuilds only",
			changes: []vm.Change{{Part: "image", Rebuild: true}},
			want:    "rebuild: image",
		},
		{
			name:    "happy path - both",
			changes: []vm.Change{{Part: "keys"}, {Part: "image", Rebuild: true}},
			want:    "update in place with make vm-update: keys; rebuild: image",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			changes := tt.changes

			// when
			got := vm.Describe(changes)

			// then
			require.Equal(t, tt.want, got)
		})
	}
}

func TestChange_InPlace(t *testing.T) {
	tests := []struct {
		name   string
		change vm.Change
		want   bool
	}{
		{name: "happy path - claude", change: vm.Change{Part: "claude"}, want: true},
		{name: "happy path - keys", change: vm.Change{Part: "keys"}, want: true},
		{name: "happy path - agent", change: vm.Change{Part: "vm/agent/xena-agent"}, want: true},
		{name: "happy path - image needs a rebuild", change: vm.Change{Part: "image", Rebuild: true}},
		{
			name:   "happy path - firstboot needs a rebuild",
			change: vm.Change{Part: "vm/cloud-init/files/firstboot.sh", Rebuild: true},
		},
		{name: "happy path - no file pass", change: vm.Change{Part: "vm/other"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			change := tt.change

			// when
			got := change.InPlace()

			// then
			require.Equal(t, tt.want, got)
		})
	}
}
