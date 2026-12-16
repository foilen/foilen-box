// TODO - Human verify
package realm

import (
	"net"
	"testing"
)

func TestDirectedBroadcastAddrs(t *testing.T) {
	cases := []struct {
		name  string
		addrs []*net.IPNet
		want  []string
	}{
		{
			name:  "nil",
			addrs: nil,
			want:  nil,
		},
		{
			name: "ipv4 /24",
			addrs: []*net.IPNet{
				{IP: net.ParseIP("192.168.1.5"), Mask: net.CIDRMask(24, 32)},
			},
			want: []string{"192.168.1.255"},
		},
		{
			name: "ipv4 /16 and v4-in-v6 mask",
			addrs: []*net.IPNet{
				{IP: net.ParseIP("10.20.30.40"), Mask: net.CIDRMask(16, 32)},
				{IP: net.ParseIP("172.16.5.6"), Mask: net.CIDRMask(112, 128)},
			},
			want: []string{"10.20.255.255", "172.16.255.255"},
		},
		{
			name: "dedupes same broadcast",
			addrs: []*net.IPNet{
				{IP: net.ParseIP("192.168.1.5"), Mask: net.CIDRMask(24, 32)},
				{IP: net.ParseIP("192.168.1.200"), Mask: net.CIDRMask(24, 32)},
			},
			want: []string{"192.168.1.255"},
		},
		{
			name: "skips /31 and /32",
			addrs: []*net.IPNet{
				{IP: net.ParseIP("10.0.0.0"), Mask: net.CIDRMask(31, 32)},
				{IP: net.ParseIP("10.0.0.1"), Mask: net.CIDRMask(32, 32)},
			},
			want: nil,
		},
		{
			name: "skips ipv6 and nil",
			addrs: []*net.IPNet{
				nil,
				{IP: net.ParseIP("fd00::1"), Mask: net.CIDRMask(64, 128)},
			},
			want: nil,
		},
		{
			name: "never returns limited broadcast",
			addrs: []*net.IPNet{
				{IP: net.ParseIP("1.2.3.4"), Mask: net.CIDRMask(0, 32)},
			},
			want: nil,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := directedBroadcastAddrs(c.addrs)
			gotStrs := make([]string, len(got))
			for i, ip := range got {
				gotStrs[i] = ip.String()
				if ip.Equal(net.IPv4bcast) {
					t.Errorf("directedBroadcastAddrs returned limited broadcast 255.255.255.255")
				}
			}
			if len(gotStrs) != len(c.want) {
				t.Fatalf("directedBroadcastAddrs() = %v, want %v", gotStrs, c.want)
			}
			for i := range c.want {
				if gotStrs[i] != c.want[i] {
					t.Fatalf("directedBroadcastAddrs() = %v, want %v", gotStrs, c.want)
				}
			}
		})
	}
}

type staticInterfacesProvider struct {
	addrs []*net.IPNet
}

func (p staticInterfacesProvider) UdpBroadcastInterfaceAddrs() []*net.IPNet {
	return p.addrs
}

func TestUdpBroadcastDestinationsUsesProvider(t *testing.T) {
	e := New(t.TempDir(), nil)

	e.SetUdpBroadcastInterfacesProvider(staticInterfacesProvider{
		addrs: []*net.IPNet{{IP: net.ParseIP("192.168.10.20"), Mask: net.CIDRMask(24, 32)}},
	})
	dests := e.udpBroadcastDestinations()
	if len(dests) != 1 || dests[0].String() != "192.168.10.255" {
		t.Fatalf("udpBroadcastDestinations() with provider = %v, want [192.168.10.255]", dests)
	}

	e.SetUdpBroadcastInterfacesProvider(staticInterfacesProvider{})
	if dests := e.udpBroadcastDestinations(); len(dests) != 0 {
		t.Fatalf("udpBroadcastDestinations() with empty provider = %v, want none", dests)
	}

	e.SetUdpBroadcastInterfacesProvider(nil)
	for _, d := range e.udpBroadcastDestinations() {
		if d.Equal(net.IPv4bcast) {
			t.Fatalf("udpBroadcastDestinations() with enumeration returned 255.255.255.255")
		}
	}
}
