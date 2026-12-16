// TODO - Human verify
package realm

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"net"
	"strings"
	"syscall"
	"time"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"

	"foilen-realm/model"
)

const udpBroadcastPort = 58421

const (
	udpBroadcastMinInterval = 2 * time.Minute
	udpBroadcastMaxInterval = 3 * time.Minute
)

type udpBroadcastMessage struct {
	PeerID      string   `json:"peerId"`
	GroupHashes []string `json:"groupHashes"`
	Addrs       []string `json:"addrs"`
}

type UdpBroadcastInterfacesProvider interface {
	UdpBroadcastInterfaceAddrs() []*net.IPNet
}

func (e *Engine) startUdpBroadcastLocked(ctx context.Context, h host.Host) {
	conn, err := listenUdpBroadcast()
	if err != nil {
		log.Printf("realm engine: failed to start UDP broadcast discovery: %v", err)
		return
	}
	e.udpBroadcastConn = conn
	e.udpBroadcastSeen = make(map[string]struct{})
	log.Printf("realm engine: UDP broadcast discovery started on port %d", udpBroadcastPort)

	go e.runUdpBroadcastReceiveLoop(ctx, conn, h)
	go e.runUdpBroadcastSendLoop(ctx, conn, h)
}

func (e *Engine) stopUdpBroadcastLocked() {
	if e.udpBroadcastConn != nil {
		if err := e.udpBroadcastConn.Close(); err != nil {
			log.Printf("realm engine: failed to close UDP broadcast socket: %v", err)
		}
		e.udpBroadcastConn = nil
	}
	e.udpBroadcastSeen = nil
}

func listenUdpBroadcast() (*net.UDPConn, error) {
	lc := net.ListenConfig{
		Control: func(_, _ string, c syscall.RawConn) error {
			var sockErr error
			if err := c.Control(func(fd uintptr) {
				sockErr = setSocketBroadcast(fd)
			}); err != nil {
				return err
			}
			return sockErr
		},
	}
	pc, err := lc.ListenPacket(context.Background(), "udp4", fmt.Sprintf(":%d", udpBroadcastPort))
	if err != nil {
		return nil, err
	}
	return pc.(*net.UDPConn), nil
}

func (e *Engine) runUdpBroadcastReceiveLoop(ctx context.Context, conn *net.UDPConn, h host.Host) {
	go func() {
		<-ctx.Done()
		conn.Close()
	}()

	buf := make([]byte, 65507)
	for {
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			continue
		}
		var msg udpBroadcastMessage
		if err := json.Unmarshal(buf[:n], &msg); err != nil {
			continue
		}
		log.Printf("realm engine: UDP broadcast received from %s: peer %s, group hashes %v (%s)", from, model.ShortID(msg.PeerID), msg.GroupHashes, e.describeUdpGroupHashes(msg.GroupHashes))
		e.handleUdpBroadcastMessage(msg, h)
	}
}

func (e *Engine) handleUdpBroadcastMessage(msg udpBroadcastMessage, h host.Host) {
	if msg.PeerID == h.ID().String() {
		return
	}
	pid, err := peer.Decode(msg.PeerID)
	if err != nil {
		return
	}

	e.mu.Lock()
	groups := e.cfg.Groups
	e.mu.Unlock()

	today := time.Now().UTC().Format("2006-01-02")
	matchedGroup := ""
	for _, g := range groups {
		want := groupTopic(g, today)
		for _, gh := range msg.GroupHashes {
			if gh == want {
				e.markUdpGroupHashSeen(want)
				if matchedGroup == "" {
					matchedGroup = g.Name
				}
			}
		}
	}
	if matchedGroup == "" {
		return
	}

	addrs := parseMultiaddrs(msg.Addrs)
	if len(addrs) == 0 {
		return
	}
	e.handleFoundPeer(peer.AddrInfo{ID: pid, Addrs: addrs}, matchedGroup, "broadcast")
}

func (e *Engine) describeUdpGroupHashes(hashes []string) string {
	e.mu.Lock()
	groups := e.cfg.Groups
	e.mu.Unlock()

	today := time.Now().UTC().Format("2006-01-02")
	byHash := make(map[string]string, len(groups))
	for _, g := range groups {
		byHash[groupTopic(g, today)] = g.Label()
	}

	labels := make([]string, len(hashes))
	for i, h := range hashes {
		if label, ok := byHash[h]; ok {
			labels[i] = label
		} else {
			labels[i] = "unknown"
		}
	}
	return strings.Join(labels, ", ")
}

func (e *Engine) markUdpGroupHashSeen(hash string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.udpBroadcastSeen != nil {
		e.udpBroadcastSeen[hash] = struct{}{}
	}
}

func (e *Engine) runUdpBroadcastSendLoop(ctx context.Context, conn *net.UDPConn, h host.Host) {
	for {
		wait := udpBroadcastMinInterval + time.Duration(rand.Int63n(int64(udpBroadcastMaxInterval-udpBroadcastMinInterval)))
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return
		}

		e.mu.Lock()
		groups := e.cfg.Groups
		e.mu.Unlock()

		today := time.Now().UTC().Format("2006-01-02")
		hashes := make([]string, len(groups))
		for i, g := range groups {
			hashes[i] = groupTopic(g, today)
		}

		if e.allUdpGroupHashesSeenAndReset(hashes) {
			log.Printf("realm engine: UDP broadcast: all group hashes already seen since last beat, skipping this one")
			continue
		}

		dests := e.udpBroadcastDestinations()
		if len(dests) == 0 {
			log.Printf("realm engine: UDP broadcast: no eligible interface up (e.g. not on WiFi), skipping this beat")
			continue
		}

		msg := udpBroadcastMessage{
			PeerID:      h.ID().String(),
			GroupHashes: hashes,
			Addrs:       addrsToStrings(h.Addrs()),
		}
		data, err := json.Marshal(msg)
		if err != nil {
			log.Printf("realm engine: failed to encode UDP broadcast message: %v", err)
			continue
		}
		sent := false
		for _, dest := range dests {
			if _, err := conn.WriteToUDP(data, &net.UDPAddr{IP: dest, Port: udpBroadcastPort}); err != nil {
				log.Printf("realm engine: failed to send UDP broadcast to %s: %v", dest, err)
				continue
			}
			sent = true
		}
		if sent {
			log.Printf("realm engine: UDP broadcast sent to %v: peer %s, group hashes %v (%s)", dests, model.ShortID(msg.PeerID), hashes, e.describeUdpGroupHashes(hashes))
		}
	}
}

func (e *Engine) udpBroadcastDestinations() []net.IP {
	e.mu.Lock()
	provider := e.udpBroadcastInterfacesProvider
	e.mu.Unlock()

	var addrs []*net.IPNet
	if provider != nil {
		addrs = provider.UdpBroadcastInterfaceAddrs()
	} else {
		addrs = enumerateUdpBroadcastInterfaceAddrs()
	}
	return directedBroadcastAddrs(addrs)
}

func enumerateUdpBroadcastInterfaceAddrs() []*net.IPNet {
	ifaces, err := net.Interfaces()
	if err != nil {
		log.Printf("realm engine: failed to enumerate network interfaces for UDP broadcast: %v", err)
		return nil
	}
	var addrs []*net.IPNet
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 ||
			iface.Flags&net.FlagLoopback != 0 ||
			iface.Flags&net.FlagPointToPoint != 0 ||
			iface.Flags&net.FlagBroadcast == 0 {
			continue
		}
		ifaceAddrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range ifaceAddrs {
			if ipNet, ok := a.(*net.IPNet); ok && ipNet.IP.To4() != nil {
				addrs = append(addrs, ipNet)
			}
		}
	}
	return addrs
}

func directedBroadcastAddrs(addrs []*net.IPNet) []net.IP {
	var dests []net.IP
	seen := make(map[string]struct{})
	for _, addr := range addrs {
		if addr == nil {
			continue
		}
		ip := addr.IP.To4()
		if ip == nil {
			continue
		}
		mask := addr.Mask
		if len(mask) == net.IPv6len {
			mask = mask[len(mask)-net.IPv4len:]
		}
		if len(mask) != net.IPv4len {
			continue
		}
		ones, bits := mask.Size()
		if bits != 8*net.IPv4len || ones > 30 {
			continue
		}
		bcast := make(net.IP, net.IPv4len)
		for i := range bcast {
			bcast[i] = ip[i] | ^mask[i]
		}
		if bcast.Equal(net.IPv4bcast) {
			continue
		}
		key := bcast.String()
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		dests = append(dests, bcast)
	}
	return dests
}

func (e *Engine) allUdpGroupHashesSeenAndReset(hashes []string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, hash := range hashes {
		if _, ok := e.udpBroadcastSeen[hash]; !ok {
			return false
		}
	}
	e.udpBroadcastSeen = make(map[string]struct{})
	return true
}
