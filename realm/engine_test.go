// TODO - Human verify
package realm

import (
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"

	"foilen-realm/keypair"
	"foilen-realm/model"
	"foilen-realm/peers"
)

func newTestEngine(t *testing.T, dir string) *Engine {
	t.Helper()
	peerStore, err := peers.New(dir)
	if err != nil {
		t.Fatalf("peers.New() error = %v", err)
	}
	return New(dir, peerStore)
}

func TestGroupTopicRotatesDailyAndIsDeterministic(t *testing.T) {
	group := model.Group{Name: "family", KeyPair: model.KeyPair{PrivateKeyBase64: "secret"}}

	a := groupTopic(group, "2026-07-01")
	b := groupTopic(group, "2026-07-01")
	c := groupTopic(group, "2026-07-02")

	if a != b {
		t.Errorf("groupTopic() not deterministic: %q != %q", a, b)
	}
	if a == c {
		t.Errorf("groupTopic() did not rotate across days: %q == %q", a, c)
	}
}

func TestGroupTopicDiffersPerGroup(t *testing.T) {
	groupA := model.Group{Name: "family", KeyPair: model.KeyPair{PrivateKeyBase64: "secretA"}}
	groupB := model.Group{Name: "friends", KeyPair: model.KeyPair{PrivateKeyBase64: "secretB"}}

	if groupTopic(groupA, "2026-07-01") == groupTopic(groupB, "2026-07-01") {
		t.Error("groupTopic() collided across distinct groups")
	}
}

func TestStartWithoutPeerIDIsNoop(t *testing.T) {
	dir := t.TempDir()
	e := newTestEngine(t, dir)

	if err := e.Start(model.Config{}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if e.Running() {
		t.Error("Running() = true after Start() with no peer id")
	}
}

func TestStartStopLifecycle(t *testing.T) {
	dir := t.TempDir()
	kp, err := keypair.Generate()
	if err != nil {
		t.Fatalf("keypair.Generate() error = %v", err)
	}
	e := newTestEngine(t, dir)

	cfg := model.Config{PeerID: kp, DhtMode: model.DhtModeClient, EnableUdpBroadcast: true, EnableDht: true}
	if err := e.Start(cfg); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if !e.Running() {
		t.Fatal("Running() = false after Start()")
	}
	if e.HostID() != kp.ID {
		t.Errorf("HostID() = %q, want %q", e.HostID(), kp.ID)
	}

	if err := e.Start(cfg); err != nil {
		t.Fatalf("second Start() error = %v", err)
	}

	e.Stop()
	if e.Running() {
		t.Error("Running() = true after Stop()")
	}

	e.Stop()
}

func TestRestartWithNewGroup(t *testing.T) {
	dir := t.TempDir()
	kp, err := keypair.Generate()
	if err != nil {
		t.Fatalf("keypair.Generate() error = %v", err)
	}
	e := newTestEngine(t, dir)
	defer e.Stop()

	cfg := model.Config{PeerID: kp, DhtMode: model.DhtModeClient, EnableUdpBroadcast: false, EnableDht: false}
	if err := e.Restart(cfg); err != nil {
		t.Fatalf("Restart() error = %v", err)
	}
	firstID := e.HostID()

	groupKP, err := keypair.Generate()
	if err != nil {
		t.Fatalf("keypair.Generate() error = %v", err)
	}
	cfg.Groups = []model.Group{{Name: "family", KeyPair: groupKP}}
	if err := e.Restart(cfg); err != nil {
		t.Fatalf("Restart() with group error = %v", err)
	}
	if e.HostID() != firstID {
		t.Errorf("HostID() changed across Restart(): %q != %q", e.HostID(), firstID)
	}
}

func TestReconcilePrunesGroupNameFromKnownPeersOnGroupDeletion(t *testing.T) {
	dir := t.TempDir()
	e := newTestEngine(t, dir)

	e.peers.Upsert(model.PeerInfo{ID: "peerA", GroupNames: []string{"family", "work"}}, "")
	e.peers.Upsert(model.PeerInfo{ID: "peerB", GroupNames: []string{"work"}}, "")

	e.mu.Lock()
	e.cfg = model.Config{Groups: []model.Group{
		{Name: "family", KeyPair: model.KeyPair{PrivateKeyBase64: "a"}},
		{Name: "work", KeyPair: model.KeyPair{PrivateKeyBase64: "b"}},
	}}
	e.mu.Unlock()

	if err := e.Reconcile(model.Config{Groups: []model.Group{
		{Name: "family", KeyPair: model.KeyPair{PrivateKeyBase64: "a"}},
	}}); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	peerA, _ := e.peers.Get("peerA")
	if len(peerA.GroupNames) != 1 || peerA.GroupNames[0] != "family" {
		t.Errorf("peerA.GroupNames = %v, want [family]", peerA.GroupNames)
	}
	peerB, _ := e.peers.Get("peerB")
	if len(peerB.GroupNames) != 0 {
		t.Errorf("peerB.GroupNames = %v, want empty", peerB.GroupNames)
	}
}

func TestAddedGroupKeys(t *testing.T) {
	a := model.Group{Name: "family", KeyPair: model.KeyPair{PrivateKeyBase64: "a"}}
	b := model.Group{Name: "work", KeyPair: model.KeyPair{PrivateKeyBase64: "b"}}
	renamedA := model.Group{Name: "kin", KeyPair: model.KeyPair{PrivateKeyBase64: "a"}}

	added := addedGroupKeys([]model.Group{a}, []model.Group{renamedA, b})
	if len(added) != 1 || added[0].Name != "work" {
		t.Errorf("addedGroupKeys() = %v, want just [work] (a renamed group must not count as added)", added)
	}

	if got := addedGroupKeys([]model.Group{a, b}, []model.Group{a}); len(got) != 0 {
		t.Errorf("addedGroupKeys() = %v, want none for a group removal", got)
	}
}

func TestHandleFoundPeerDoesNotGrantGroupMembership(t *testing.T) {
	dir := t.TempDir()
	kp, err := keypair.Generate()
	if err != nil {
		t.Fatalf("keypair.Generate() error = %v", err)
	}
	e := newTestEngine(t, dir)
	defer e.Stop()

	if err := e.Start(model.Config{PeerID: kp}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	strangerKP, err := keypair.Generate()
	if err != nil {
		t.Fatalf("keypair.Generate() error = %v", err)
	}
	strangerID, err := peer.Decode(strangerKP.ID)
	if err != nil {
		t.Fatalf("peer.Decode() error = %v", err)
	}

	e.handleFoundPeer(peer.AddrInfo{ID: strangerID}, "family", "broadcast")

	info, ok := e.peers.Get(strangerID.String())
	if !ok {
		t.Fatal("expected discovered peer to be recorded")
	}
	if len(info.GroupNames) != 0 {
		t.Errorf("GroupNames = %v, want empty: discovery alone must not grant group membership", info.GroupNames)
	}
}

func TestAddPeerRecordsAddressesWithoutGrantingGroup(t *testing.T) {
	dir := t.TempDir()
	kp, err := keypair.Generate()
	if err != nil {
		t.Fatalf("keypair.Generate() error = %v", err)
	}
	e := newTestEngine(t, dir)
	defer e.Stop()

	if err := e.Start(model.Config{PeerID: kp}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	strangerKP, err := keypair.Generate()
	if err != nil {
		t.Fatalf("keypair.Generate() error = %v", err)
	}
	addrs := []string{"/ip4/192.168.1.10/tcp/4001"}
	if err := e.AddPeer(strangerKP.ID, addrs, "import"); err != nil {
		t.Fatalf("AddPeer() error = %v", err)
	}

	info, ok := e.peers.Get(strangerKP.ID)
	if !ok {
		t.Fatal("expected added peer to be recorded")
	}
	if len(info.Addresses) != 1 || info.Addresses[0] != addrs[0] {
		t.Errorf("Addresses = %v, want %v", info.Addresses, addrs)
	}
	if got := info.AddressesBySource["import"]; len(got) != 1 || got[0] != addrs[0] {
		t.Errorf("AddressesBySource[import] = %v, want %v", got, addrs)
	}
	if len(info.GroupNames) != 0 {
		t.Errorf("GroupNames = %v, want empty: adding a peer must not grant group membership", info.GroupNames)
	}

	if err := e.AddPeer(kp.ID, addrs, "import"); err != nil {
		t.Fatalf("AddPeer(self) error = %v", err)
	}
	if _, ok := e.peers.Get(kp.ID); ok {
		t.Error("self must not be recorded as a peer")
	}

	if err := e.AddPeer("not-a-peer-id", addrs, "import"); err == nil {
		t.Error("AddPeer() with invalid ID = nil error, want error")
	}
}

func TestReconcileAddingGroupKeepsHostRunning(t *testing.T) {
	dir := t.TempDir()
	kp, err := keypair.Generate()
	if err != nil {
		t.Fatalf("keypair.Generate() error = %v", err)
	}
	e := newTestEngine(t, dir)
	defer e.Stop()

	cfg := model.Config{PeerID: kp, DhtMode: model.DhtModeClient, EnableUdpBroadcast: true, EnableDht: false}
	if err := e.Start(cfg); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	firstID := e.HostID()

	groupKP, err := keypair.Generate()
	if err != nil {
		t.Fatalf("keypair.Generate() error = %v", err)
	}
	cfg.Groups = []model.Group{{Name: "family", KeyPair: groupKP}}
	if err := e.Reconcile(cfg); err != nil {
		t.Fatalf("Reconcile() with new group error = %v", err)
	}
	if !e.Running() {
		t.Fatal("Running() = false after Reconcile()")
	}
	if e.HostID() != firstID {
		t.Errorf("HostID() changed across Reconcile(): %q != %q", e.HostID(), firstID)
	}
	if e.udpBroadcastConn == nil {
		t.Error("expected UDP broadcast discovery to still be running after adding a group")
	}

	if err := e.Reconcile(cfg); err != nil {
		t.Fatalf("second Reconcile() error = %v", err)
	}
	if e.HostID() != firstID {
		t.Errorf("HostID() changed across no-op Reconcile(): %q != %q", e.HostID(), firstID)
	}

	cfg.Groups = nil
	if err := e.Reconcile(cfg); err != nil {
		t.Fatalf("Reconcile() removing group error = %v", err)
	}
	if e.HostID() != firstID {
		t.Errorf("HostID() changed across group-removal Reconcile(): %q != %q", e.HostID(), firstID)
	}
	if e.udpBroadcastConn == nil {
		t.Error("expected UDP broadcast discovery to still be running after removing a group")
	}

	cfg.EnableUdpBroadcast = false
	if err := e.Reconcile(cfg); err != nil {
		t.Fatalf("Reconcile() disabling UDP broadcast error = %v", err)
	}
	if e.udpBroadcastConn != nil {
		t.Error("expected UDP broadcast socket to be closed after disabling it")
	}
}

func TestShouldDialFoundPeer(t *testing.T) {
	groups := []model.Group{{Name: "family"}}
	unknown := model.PeerInfo{ID: "x"}
	confirmedShared := model.PeerInfo{ID: "x", GroupNames: []string{"family"}}
	confirmedOther := model.PeerInfo{ID: "x", GroupNames: []string{"work"}}

	cases := []struct {
		name      string
		connected bool
		hasAddrs  bool
		existing  model.PeerInfo
		want      bool
	}{
		{"disconnected with addrs and no confirmed shared group dials", false, true, unknown, true},
		{"disconnected with addrs and only unshared confirmed group dials", false, true, confirmedOther, true},
		{"already connected does not dial", true, true, unknown, false},
		{"no addrs does not dial", false, false, unknown, false},
		{"confirmed shared group does not dial", false, true, confirmedShared, false},
	}
	for _, c := range cases {
		if got := shouldDialFoundPeer(c.connected, c.hasAddrs, c.existing, groups); got != c.want {
			t.Errorf("%s: shouldDialFoundPeer() = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestHandleFoundPeerSkipsDialWhenSharedGroupAlreadyConfirmed(t *testing.T) {
	dirA := t.TempDir()
	kpA, err := keypair.Generate()
	if err != nil {
		t.Fatalf("keypair.Generate() error = %v", err)
	}
	eA := newTestEngine(t, dirA)
	defer eA.Stop()
	groupKP, err := keypair.Generate()
	if err != nil {
		t.Fatalf("keypair.Generate() error = %v", err)
	}
	if err := eA.Start(model.Config{
		PeerID: kpA,
		Groups: []model.Group{{Name: "family", KeyPair: groupKP}},
	}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	dirB := t.TempDir()
	kpB, err := keypair.Generate()
	if err != nil {
		t.Fatalf("keypair.Generate() error = %v", err)
	}
	eB := newTestEngine(t, dirB)
	defer eB.Stop()
	if err := eB.Start(model.Config{PeerID: kpB}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	bID, err := peer.Decode(kpB.ID)
	if err != nil {
		t.Fatalf("peer.Decode() error = %v", err)
	}
	addrInfo := peer.AddrInfo{ID: bID, Addrs: parseMultiaddrs(eB.Addrs())}
	if len(addrInfo.Addrs) == 0 {
		t.Fatal("remote engine has no listen addresses")
	}
	hA := eA.getHost()

	// Announced group not yet confirmed: discovery dial connects.
	eA.handleFoundPeer(addrInfo, "family", "broadcast")
	waitForConnectedness(t, hA, bID, true)

	// Once the group is confirmed and the connection drops, rediscovery must not dial again.
	eA.peers.AddGroupName(kpB.ID, "family")
	if err := hA.Network().ClosePeer(bID); err != nil {
		t.Fatalf("ClosePeer() error = %v", err)
	}
	waitForConnectedness(t, hA, bID, false)

	eA.handleFoundPeer(addrInfo, "family", "broadcast")
	time.Sleep(500 * time.Millisecond)
	if hA.Network().Connectedness(bID) == network.Connected {
		t.Error("dialed a peer whose shared group is already confirmed")
	}
}

func waitForConnectedness(t *testing.T, h host.Host, id peer.ID, want bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if (h.Network().Connectedness(id) == network.Connected) == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("connectedness(%s) did not become %v within 5s", id, want)
}
