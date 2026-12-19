package vm

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/digitalocean/go-libvirt"
	"github.com/digitalocean/go-libvirt/libvirttest"
	"github.com/stretchr/testify/require"
)

var errNoSocket = errors.New("no such socket")

type countingDialer struct {
	inner interface{ Dial() (net.Conn, error) }
	err   error
	dials int
}

func (d *countingDialer) Dial() (net.Conn, error) {
	d.dials++
	if d.err != nil {
		return nil, d.err
	}

	return d.inner.Dial()
}

func TestFormatUUID(t *testing.T) {
	// given
	uuid := libvirt.UUID{0x6f, 0x1c, 0x2d, 0x3e, 0, 0, 0x40, 0, 0x80, 0, 0, 0, 0, 0, 0, 0x01}

	// when
	got := formatUUID(uuid)

	// then
	require.Equal(t, "6f1c2d3e-0000-4000-8000-000000000001", got)
}

func TestLibvirtConn_DomainState(t *testing.T) {
	tests := []struct {
		name            string
		monitorErr      error
		manageErr       error
		reads           int
		wantMonitorDial int
		wantManageDial  int
		wantErrPrefix   string
	}{
		{
			name:            "happy path - reads state over the read-only socket",
			reads:           2,
			wantMonitorDial: 1,
			wantManageDial:  0,
		},
		{
			name:            "happy path - falls back to the managing socket",
			monitorErr:      errNoSocket,
			reads:           2,
			wantMonitorDial: 1,
			wantManageDial:  1,
		},
		{
			name:            "error - both sockets fail",
			monitorErr:      errNoSocket,
			manageErr:       errNoSocket,
			reads:           1,
			wantMonitorDial: 1,
			wantManageDial:  1,
			wantErrPrefix:   "connecting to libvirt: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			monitor := &countingDialer{inner: libvirttest.New(), err: tt.monitorErr}
			manage := &countingDialer{inner: libvirttest.New(), err: tt.manageErr}
			conn := newLibvirtConnWithDialers(manage, monitor)

			// when
			var state string
			var err error
			for range tt.reads {
				state, err = conn.DomainState(context.Background(), "test")
			}

			closeErr := conn.Close()

			// then
			require.Equal(t, tt.wantMonitorDial, monitor.dials)
			require.Equal(t, tt.wantManageDial, manage.dials)
			require.NoError(t, closeErr)

			if tt.wantErrPrefix != "" {
				require.ErrorIs(t, err, errNoSocket)
				require.True(t, strings.HasPrefix(err.Error(), tt.wantErrPrefix), err.Error())
				return
			}

			require.NoError(t, err)
			require.Equal(t, StateRunning, state)
		})
	}
}
