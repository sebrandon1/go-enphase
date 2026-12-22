package lib

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/sebrandon1/go-enphase/lib/mockenvoy"
)

func TestSubnetHostsStaysWithinLocal24(t *testing.T) {
	tests := []struct {
		name     string
		ip       string
		mask     net.IPMask
		wantN    int
		wantPref string
		excluded string
	}{
		{"/24", "192.168.1.20", net.CIDRMask(24, 32), 253, "192.168.1.", "192.168.1.20"},
		{"/16 clamps to /24", "10.1.2.3", net.CIDRMask(16, 32), 253, "10.1.2.", "10.1.2.3"},
		{"/8 clamps to /24", "10.9.9.9", net.CIDRMask(8, 32), 253, "10.9.9.", "10.9.9.9"},
		{"/26 stays narrow", "192.168.1.70", net.CIDRMask(26, 32), 61, "192.168.1.", "192.168.1.70"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hosts := subnetHosts(net.ParseIP(tt.ip), tt.mask)
			if len(hosts) != tt.wantN {
				t.Errorf("got %d hosts, want %d", len(hosts), tt.wantN)
			}
			for _, h := range hosts {
				if !strings.HasPrefix(h, tt.wantPref) {
					t.Fatalf("host %s leaves the local subnet (%s)", h, tt.wantPref)
				}
				if h == tt.excluded || strings.HasSuffix(h, ".0") || strings.HasSuffix(h, ".255") {
					t.Errorf("host %s should be excluded", h)
				}
			}
		})
	}
}

func TestSubnetHostsDegenerateInputs(t *testing.T) {
	if subnetHosts(net.ParseIP("::1"), net.CIDRMask(64, 128)) != nil {
		t.Error("IPv6 must yield no hosts")
	}
	if got := subnetHosts(net.ParseIP("10.0.0.1"), net.CIDRMask(31, 32)); got != nil {
		t.Errorf("/31 should yield nothing, got %v", got)
	}
}

func TestScanHostsFindsEnvoysAndSkipsDeadHosts(t *testing.T) {
	a := mockenvoy.NewServer()
	b := mockenvoy.NewServer(mockenvoy.WithFirmware(mockenvoy.NonMetered))
	defer a.Close()
	defer b.Close()

	hosts := []string{a.Host(), "127.0.0.1:1", b.Host(), "127.0.0.1:2"}
	found := ScanHosts(context.Background(), hosts, 500*time.Millisecond, 4)
	if len(found) != 2 {
		t.Fatalf("found %d, want 2: %+v", len(found), found)
	}
	for _, f := range found {
		if f.Serial != "SN000000" || f.Address == "" {
			t.Errorf("unexpected %+v", f)
		}
	}
}

func TestScanHostsHonorsCancelAndWorkerFloor(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// A canceled context stops feeding work; with workers < 1 it must still terminate.
	if got := ScanHosts(ctx, []string{"127.0.0.1:1", "127.0.0.1:2"}, time.Second, 0); len(got) != 0 {
		t.Errorf("found %v", got)
	}
}

func TestDiscoverUsesMDNSWhenItFindsEnvoys(t *testing.T) {
	srv := mockenvoy.NewServer()
	defer srv.Close()
	stubDiscovery(t, []string{srv.Host()}, func() ([]string, error) {
		t.Error("scan must not run when mDNS succeeds")
		return nil, nil
	})
	found, err := Discover(context.Background(), time.Second)
	if err != nil || len(found) != 1 {
		t.Fatalf("found=%v err=%v", found, err)
	}
}

func TestDiscoverFallsBackToScanWithoutMDNS(t *testing.T) {
	srv := mockenvoy.NewServer()
	defer srv.Close()
	stubDiscovery(t, nil, func() ([]string, error) { return []string{srv.Host(), "127.0.0.1:1"}, nil })
	found, err := Discover(context.Background(), 0)
	if err != nil || len(found) != 1 {
		t.Fatalf("found=%v err=%v", found, err)
	}
}

func TestDiscoverFallsBackWhenMDNSAddressesAreNotEnvoys(t *testing.T) {
	srv := mockenvoy.NewServer()
	defer srv.Close()
	stubDiscovery(t, []string{"127.0.0.1:1"}, func() ([]string, error) { return []string{srv.Host()}, nil })
	if found, err := Discover(context.Background(), time.Second); err != nil || len(found) != 1 {
		t.Fatalf("found=%v err=%v", found, err)
	}
}

func TestDiscoverReportsMissingSubnet(t *testing.T) {
	stubDiscovery(t, nil, func() ([]string, error) { return nil, errors.New("no iface") })
	if _, err := Discover(context.Background(), time.Second); err == nil {
		t.Error("expected error when neither mDNS nor a subnet is available")
	}
}

func stubDiscovery(t *testing.T, mdnsAddrs []string, hosts func() ([]string, error)) {
	t.Helper()
	origM, origH := mdnsBrowse, localHosts
	mdnsBrowse = func(context.Context, time.Duration) []string { return mdnsAddrs }
	localHosts = hosts
	t.Cleanup(func() { mdnsBrowse, localHosts = origM, origH })
}

func TestUniqueSorted(t *testing.T) {
	got := uniqueSorted([]string{"b", "a", "b", "c", "a"})
	if strings.Join(got, ",") != "a,b,c" {
		t.Errorf("got %v", got)
	}
	if uniqueSorted(nil) != nil {
		t.Error("nil in, nil out")
	}
}

func TestLocalSubnetHostsDoesNotPanic(t *testing.T) {
	hosts, err := LocalSubnetHosts()
	if err != nil {
		t.Skipf("no usable interface here: %v", err)
	}
	if len(hosts) > maxScanHosts {
		t.Errorf("%d hosts exceeds a /24", len(hosts))
	}
}
