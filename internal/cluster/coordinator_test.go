package cluster

import (
	"context"
	"crypto/tls"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/hoshimoe/hoshi-api/internal/config"
	"github.com/hoshimoe/hoshi-api/internal/module"
	"github.com/hoshimoe/hoshi-api/internal/pki"
	"github.com/hoshimoe/hoshi-api/internal/stats"
)

func TestHubEdgeMTLSSyncIdempotencyAndAuth(t *testing.T) {
	tmp := t.TempDir()
	certsDir := filepath.Join(tmp, "certs")

	// 1. Issue legitimate CA, Hub, and Edge certificates via built-in PKI.
	caCert, _, err := pki.InitCA(certsDir, "test-ca", 30)
	if err != nil {
		t.Fatalf("InitCA: %v", err)
	}
	hubCert, hubKey, err := pki.Issue(certsDir, certsDir, pki.RoleHub, "hub-main", []string{"ip:127.0.0.1", "dns:localhost"}, 30)
	if err != nil {
		t.Fatalf("Issue hub: %v", err)
	}
	edgeCert, edgeKey, err := pki.Issue(certsDir, certsDir, pki.RoleEdge, "edge-tokyo-1", nil, 30)
	if err != nil {
		t.Fatalf("Issue edge: %v", err)
	}

	// Also generate an untrusted rogue CA + client cert to verify mTLS rejection.
	rogueDir := filepath.Join(tmp, "rogue")
	_, _, _ = pki.InitCA(rogueDir, "rogue-ca", 30)
	rogueCert, rogueKey, err := pki.Issue(rogueDir, rogueDir, pki.RoleEdge, "rogue-node", nil, 30)
	if err != nil {
		t.Fatalf("Issue rogue: %v", err)
	}

	// 2. Start Hub coordinator on ephemeral mTLS port.
	hubCfg := config.ClusterConfig{
		Mode:                "hub",
		NodeID:              "hub-main",
		FlushIntervalSec:    60,
		SnapshotTTLSec:      1,
		SQLitePath:          filepath.Join(tmp, "hub.db"),
		RecentMaxRecords:    100,
		RecentRetentionDays: 30,
		Hub: config.HubConfig{
			Listen:   "127.0.0.1:0",
			CAFile:   caCert,
			CertFile: hubCert,
			KeyFile:  hubKey,
		},
	}
	hub, err := New(hubCfg, tmp, "v1.0.0-test", []string{"image", "translate"}, nil)
	if err != nil {
		t.Fatalf("New hub: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub.Start(ctx)
	defer hub.Stop(context.Background())

	hubURL := "https://" + hub.HubAddr()

	// 3. Verify rogue client certificate is rejected by Hub mTLS.
	rogueTLS, err := pki.ClientTLSConfig(caCert, rogueCert, rogueKey, "127.0.0.1")
	if err != nil {
		t.Fatalf("rogue TLS config: %v", err)
	}
	rogueClient := &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{TLSClientConfig: rogueTLS},
	}
	if resp, err := rogueClient.Get(hubURL + "/internal/v1/sync/ping"); err == nil {
		resp.Body.Close()
		t.Fatalf("SECURITY FAILURE: rogue client cert succeeded with HTTP %d", resp.StatusCode)
	}

	// Also verify plain TLS without client cert is rejected.
	noCertClient := &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: rogueTLS.RootCAs, ServerName: "127.0.0.1"}},
	}
	if resp, err := noCertClient.Get(hubURL + "/internal/v1/sync/ping"); err == nil {
		resp.Body.Close()
		t.Fatalf("SECURITY FAILURE: unauthenticated client succeeded with HTTP %d", resp.StatusCode)
	}

	// 4. Start legitimate Edge coordinator pointing to Hub.
	edgeCfg := config.ClusterConfig{
		Mode:             "edge",
		NodeID:           "edge-tokyo-1",
		FlushIntervalSec: 60,
		SnapshotTTLSec:   1,
		Edge: config.EdgeConfig{
			HubURL:     hubURL,
			ServerName: "127.0.0.1",
			CAFile:     caCert,
			CertFile:   edgeCert,
			KeyFile:    edgeKey,
			SpoolFile:  filepath.Join(tmp, "edge.spool.jsonl"),
		},
	}
	edge, err := New(edgeCfg, tmp, "v1.0.0-test", []string{"image", "translate"}, nil)
	if err != nil {
		t.Fatalf("New edge: %v", err)
	}
	edge.Start(ctx)
	defer edge.Stop(context.Background())

	// 5. Record events on both Hub and Edge, flush, and verify convergence.
	hub.Record(module.StatsEvent{Module: "image", Category: "desktop", Label: "hub-img.png", SizeBytes: 100})
	edge.Record(module.StatsEvent{Module: "image", Category: "desktop", Label: "edge-img.png", SizeBytes: 200})
	edge.Record(module.StatsEvent{Module: "translate", Category: "zh-TW", Label: "en -> zh-TW"})

	if err := hub.Flush(ctx); err != nil {
		t.Fatalf("hub flush: %v", err)
	}
	if err := edge.Flush(ctx); err != nil {
		t.Fatalf("edge flush: %v", err)
	}

	// Read global snapshot from Edge (pulled over mTLS from Hub).
	edgeSnap, err := edge.StatsSnapshot(ctx, "")
	if err != nil {
		t.Fatalf("edge StatsSnapshot: %v", err)
	}
	if edgeSnap.TotalCalls != 3 || edgeSnap.TodayCalls != 3 {
		t.Fatalf("unexpected totals: total=%d today=%d", edgeSnap.TotalCalls, edgeSnap.TodayCalls)
	}
	if edgeSnap.Global["image"] != 2 || edgeSnap.Global["translate"] != 1 {
		t.Fatalf("unexpected per-module counts: %+v", edgeSnap.Global)
	}

	// Verify cluster summary shows both hub and edge online.
	sum := hub.Summary(ctx)
	if sum.NodesOnline < 2 {
		t.Fatalf("expected >=2 online nodes on hub, got %+v", sum)
	}

	// 5b. Verify Edge deep recent pagination & search over mTLS against Hub.
	recP1, err := edge.RecentPage(ctx, stats.RecentQuery{Module: "image", Limit: 1})
	if err != nil {
		t.Fatalf("edge RecentPage 1: %v", err)
	}
	if recP1.Total != 2 || len(recP1.Items) != 1 || !recP1.HasMore || recP1.NextBeforeID <= 0 {
		t.Fatalf("unexpected edge RecentPage 1: %+v", recP1)
	}
	recP2, err := edge.RecentPage(ctx, stats.RecentQuery{Module: "image", BeforeID: recP1.NextBeforeID, Limit: 1})
	if err != nil {
		t.Fatalf("edge RecentPage 2: %v", err)
	}
	if recP2.Total != 2 || len(recP2.Items) != 1 || recP2.HasMore {
		t.Fatalf("unexpected edge RecentPage 2: %+v", recP2)
	}
	recSearch, err := edge.RecentPage(ctx, stats.RecentQuery{Search: "edge-img", Limit: 10})
	if err != nil {
		t.Fatalf("edge RecentPage search: %v", err)
	}
	if recSearch.Total != 1 || len(recSearch.Items) != 1 || recSearch.Items[0].Label != "edge-img.png" {
		t.Fatalf("unexpected edge RecentPage search: %+v", recSearch)
	}

	// 6. Verify batch idempotency: applying the exact same batch twice must NOT double count.
	dupBatch := stats.Batch{
		BatchID: "b_fixed_idempotent_001",
		NodeID:  "edge-tokyo-1",
		Deltas:  []stats.Delta{{Day: time.Now().UTC().Format("2006-01-02"), Module: "tidbit", Category: "科學", Count: 5}},
	}
	if err := edge.pushBatchToHub(ctx, dupBatch); err != nil {
		t.Fatalf("first idempotent push: %v", err)
	}
	if err := edge.pushBatchToHub(ctx, dupBatch); err != nil {
		t.Fatalf("second idempotent push: %v", err)
	}

	hubSnap, err := hub.StatsSnapshot(ctx, "")
	if err != nil {
		t.Fatalf("hub StatsSnapshot: %v", err)
	}
	if hubSnap.Global["tidbit"] != 5 {
		t.Fatalf("idempotency broken: tidbit count=%d, want 5", hubSnap.Global["tidbit"])
	}

	// 7. Verify independent daily stats survive api_recent history cleanup!
	if err := hub.store.Cleanup(ctx, 1, 0); err != nil {
		t.Fatalf("store Cleanup: %v", err)
	}
	hub.invalidateCache()
	afterCleanup, err := hub.StatsSnapshot(ctx, "")
	if err != nil {
		t.Fatalf("StatsSnapshot after cleanup: %v", err)
	}
	if afterCleanup.TodayCalls != 8 {
		t.Fatalf("today_calls corrupted by recent cleanup: got %d, want 8", afterCleanup.TodayCalls)
	}
}
