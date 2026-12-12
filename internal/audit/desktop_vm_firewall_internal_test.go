package audit

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/logs"
)

func TestVMFirewall_Run(t *testing.T) {
	const loaded = "table inet xena {\n\tchain forward_vm {\n\t}\n}\n"
	const refused = "Operation not permitted (you must be root)\n" +
		"netlink: Error: cache initialization failed: Operation not permitted\n"
	const missing = "Error: No such file or directory\nlist table inet xena\n"
	active := fakeResult{out: "active\n"}

	tests := []struct {
		name string
		nft  fakeResult
		unit fakeResult
		want []string
		msgs []string
	}{
		{
			name: "happy path - table loaded and unit active",
			nft:  fakeResult{out: loaded},
			unit: active,
			want: []string{},
		},
		{
			name: "happy path - table flushed",
			nft:  fakeResult{out: missing, err: errBroken},
			unit: active,
			want: []string{logs.SeverityHigh},
			msgs: []string{"vm firewall table is not loaded"},
		},
		{
			name: "happy path - audit cannot read the live ruleset",
			nft:  fakeResult{out: refused, err: errBroken},
			unit: active,
			want: []string{},
		},
		{
			name: "happy path - permission denied text",
			nft:  fakeResult{out: "Permission denied", err: errBroken},
			unit: active,
			want: []string{},
		},
		{
			name: "happy path - unit stopped",
			nft:  fakeResult{out: loaded},
			unit: fakeResult{out: "inactive\n", err: errBroken},
			want: []string{logs.SeverityHigh},
			msgs: []string{`xena-nftables service is "inactive", not active`},
		},
		{
			name: "happy path - unit missing",
			nft:  fakeResult{out: loaded},
			unit: fakeResult{err: errBroken},
			want: []string{logs.SeverityHigh},
			msgs: []string{`xena-nftables service is "unknown", not active`},
		},
		{
			name: "happy path - nothing loaded",
			nft:  fakeResult{out: missing, err: errBroken},
			unit: fakeResult{out: "inactive\n", err: errBroken},
			want: []string{logs.SeverityHigh, logs.SeverityHigh},
			msgs: []string{
				"vm firewall table is not loaded",
				`xena-nftables service is "inactive", not active`,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			cmd := fakeCommander{
				"/usr/sbin/nft list table inet xena":        tt.nft,
				"systemctl is-active xena-nftables.service": tt.unit,
			}

			// when
			got, err := NewVMFirewall(cmd).Run(t.Context())

			// then
			require.NoError(t, err)
			require.Equal(t, tt.want, severities(got))
			for _, finding := range got {
				require.Contains(t, finding.Fix, "systemctl restart xena-nftables.service")
				require.Contains(t, finding.Fix, "systemctl start xena-tokend-fence@$(id -u).service")
			}

			for i, msg := range tt.msgs {
				require.Equal(t, msg, got[i].Message)
			}
		})
	}
}
