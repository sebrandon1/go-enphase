package lib

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"sort"
	"sync"
	"time"

	"github.com/hashicorp/mdns"
)

const (
	mdnsService = "_enphase-envoy._tcp"
	// DefaultDiscoverTimeout bounds the mDNS browse.
	DefaultDiscoverTimeout = 3 * time.Second
	scanWorkers            = 32
	scanHostTimeout        = 500 * time.Millisecond
	// maxScanHosts is the largest range ever scanned: a /24 minus network and broadcast.
	maxScanHosts = 254
)

// Test seams.
var (
	mdnsBrowse = browseMDNS
	localHosts = LocalSubnetHosts
)

// Discover finds Envoys on the local network. It tries mDNS first (IPv4
// only); when that finds nothing it scans the local /24. The result is sorted
// by serial and de-duplicated.
func Discover(ctx context.Context, timeout time.Duration) ([]EnvoyInfo, error) {
	if timeout <= 0 {
		timeout = DefaultDiscoverTimeout
	}
	if addrs := mdnsBrowse(ctx, timeout); len(addrs) > 0 {
		if found := ScanHosts(ctx, addrs, scanHostTimeout*2, scanWorkers); len(found) > 0 {
			return found, nil
		}
	}
	hosts, err := localHosts()
	if err != nil {
		return nil, fmt.Errorf("mDNS found nothing and the local subnet could not be determined: %w", err)
	}
	return ScanHosts(ctx, hosts, scanHostTimeout, scanWorkers), nil
}

// browseMDNS returns IPv4 addresses advertising the Envoy mDNS service.
func browseMDNS(_ context.Context, timeout time.Duration) []string {
	entries := make(chan *mdns.ServiceEntry, 16)
	var addrs []string
	done := make(chan struct{})
	go func() {
		defer close(done)
		for e := range entries {
			if e.AddrV4 != nil {
				addrs = append(addrs, e.AddrV4.String())
			}
		}
	}()
	params := &mdns.QueryParam{
		Service:     mdnsService,
		Domain:      "local",
		Timeout:     timeout,
		Entries:     entries,
		DisableIPv6: true,
		Logger:      log.New(io.Discard, "", 0),
	}
	// Query blocks for at most Timeout and never closes Entries, so it is only
	// safe to close the channel once Query has returned.
	_ = mdns.Query(params)
	close(entries)
	<-done
	return uniqueSorted(addrs)
}

func uniqueSorted(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// LocalSubnetHosts returns the candidate host addresses on the machine's
// first non-loopback IPv4 interface, never more than its /24.
func LocalSubnetHosts() ([]string, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	for _, a := range addrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok || ipnet.IP.IsLoopback() || ipnet.IP.To4() == nil {
			continue
		}
		return subnetHosts(ipnet.IP, ipnet.Mask), nil
	}
	return nil, fmt.Errorf("no IPv4 network interface found")
}

// subnetHosts lists usable host addresses in ip's network, clamped so it never
// exceeds the /24 containing ip even when the real mask is wider. Our own
// address is excluded.
func subnetHosts(ip net.IP, mask net.IPMask) []string {
	ip4 := ip.To4()
	if ip4 == nil {
		return nil
	}
	ones, bits := mask.Size()
	if bits != 32 || ones < 24 {
		ones = 24
	}
	if ones >= 31 {
		return nil
	}
	clamped := net.CIDRMask(ones, 32)
	network := ip4.Mask(clamped)
	var hosts []string
	size := 1 << (32 - ones)
	for i := 1; i < size-1 && len(hosts) < maxScanHosts; i++ {
		h := make(net.IP, 4)
		copy(h, network)
		h[3] += byte(i)
		if h.Equal(ip4) {
			continue
		}
		hosts = append(hosts, h.String())
	}
	return hosts
}

// ScanHosts reads /info from each host (port 443 unless the entry has a port)
// using a bounded worker pool, and returns the Envoys that answered, sorted by
// serial. Hosts that do not respond within perHost are skipped.
func ScanHosts(ctx context.Context, hosts []string, perHost time.Duration, workers int) []EnvoyInfo {
	if workers < 1 {
		workers = 1
	}
	jobs := make(chan string)
	var mu sync.Mutex
	var found []EnvoyInfo
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for h := range jobs {
				if info := probeInfo(ctx, h, perHost); info != nil {
					mu.Lock()
					found = append(found, *info)
					mu.Unlock()
				}
			}
		}()
	}
feed:
	for _, h := range hosts {
		select {
		case jobs <- h:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()
	sort.Slice(found, func(i, j int) bool { return found[i].Serial < found[j].Serial })
	return found
}

// probeInfo fetches /info from one host, returning nil when it is not an Envoy.
func probeInfo(ctx context.Context, host string, timeout time.Duration) *EnvoyInfo {
	if _, _, err := net.SplitHostPort(host); err != nil {
		host = net.JoinHostPort(host, "443")
	}
	c, err := NewEnvoyClient(host, "")
	if err != nil {
		return nil
	}
	c.HTTPClient.Timeout = timeout
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	info, err := c.envoyInfoNoRetry(rctx)
	if err != nil {
		return nil
	}
	return info
}
