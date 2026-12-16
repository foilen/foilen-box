// TODO - Human verify
package webserver

import (
	"encoding/json"
	"log"
	"net"

	realm "foilen-realm"
)

// NetworkBridge is the gomobile-facing declaration (structurally identical to
// the one in cmd/mobile); see design-foilen-box.md.
type NetworkBridge interface {
	// WifiLinkAddrs returns a JSON array of {"ip": "192.168.1.5", "prefix": 24}
	// for each IPv4 address of the currently connected WiFi network(s), or "[]"
	// when WiFi is not connected (e.g. on cellular only).
	WifiLinkAddrs() string
}

type wifiLinkAddr struct {
	IP     string `json:"ip"`
	Prefix int    `json:"prefix"`
}

type networkBridgeProvider struct {
	bridge NetworkBridge
}

func (p networkBridgeProvider) UdpBroadcastInterfaceAddrs() []*net.IPNet {
	if p.bridge == nil {
		return nil
	}
	var addrs []wifiLinkAddr
	if err := json.Unmarshal([]byte(p.bridge.WifiLinkAddrs()), &addrs); err != nil {
		log.Printf("webserver: failed to parse network bridge WiFi link addresses: %v", err)
		return nil
	}
	out := make([]*net.IPNet, 0, len(addrs))
	for _, a := range addrs {
		ip := net.ParseIP(a.IP)
		if ip == nil || ip.To4() == nil || a.Prefix < 0 || a.Prefix > 32 {
			continue
		}
		out = append(out, &net.IPNet{IP: ip.To4(), Mask: net.CIDRMask(a.Prefix, 32)})
	}
	return out
}

func (s *Server) SetNetworkBridge(bridge NetworkBridge) {
	s.api.realmEngine.SetUdpBroadcastInterfacesProvider(networkBridgeProvider{bridge: bridge})
}

var _ realm.UdpBroadcastInterfacesProvider = networkBridgeProvider{}
