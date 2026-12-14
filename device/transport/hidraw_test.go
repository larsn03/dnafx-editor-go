//go:build linux

package transport_test

import (
	"testing"

	"github.com/larsn03/dnafx-editor-go/device/protocol"
	"github.com/larsn03/dnafx-editor-go/device/transport"
)

// TestDiscoverNoCrash: on any Linux box the scan must not error out,
// whether or not a pedal is plugged in.
func TestDiscoverNoCrash(t *testing.T) {
	list, err := transport.Discover(protocol.VID, protocol.PID)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range list {
		if d.Vendor != protocol.VID || d.Product != protocol.PID {
			t.Errorf("bad ids on %v", d)
		}
		if d.Node == "" {
			t.Errorf("empty node for %v", d)
		}
	}
	t.Logf("found %d DNAfx interface(s)", len(list))
}
