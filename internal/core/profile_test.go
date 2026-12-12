package core

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Nyakooo/termihomo/internal/platform"
)

func TestProfileLibraryCacheFollowsExternalChanges(t *testing.T) {
	m := (Manager{Paths: platform.Paths{Config: t.TempDir()}}).WithRuntimeCache()
	if err := os.Mkdir(m.libraryDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 32)
	path := filepath.Join(m.libraryDir(), id)
	write := func(name string) {
		t.Helper()
		body, err := json.Marshal(profile{ProfileInfo: ProfileInfo{ID: id, Name: name, Source: "subscription"},
			URL: "https://example.org/sub?token=secret", Nodes: 1})
		if err != nil {
			t.Fatal(err)
		}
		if err := atomicWrite(path, body); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"first", "other"} {
		write(name)
		_, cards, err := m.ProfileLibrary()
		if err != nil || len(cards) != 1 || cards[0].Name != name || strings.Contains(cards[0].URL, "secret") {
			t.Fatalf("library = %v, %v", cards, err)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, cards, err := m.ProfileLibrary(); err != nil || len(cards) != 0 {
		t.Fatalf("deleted profile still cached: %v, %v", cards, err)
	}
}

func TestMaskedURLHidesCredentials(t *testing.T) {
	cases := map[string]string{
		"https://user:pass@example.com/sub?token=abc&flag": "https://***@example.com/…?token=…&flag=…",
		"https://example.com/sub":                          "https://example.com/…",
		"https://example.com/":                             "https://example.com/",
		"not a url":                                        "",
		"":                                                 "",
	}
	for raw, want := range cases {
		if got := maskedURL(raw); got != want {
			t.Errorf("maskedURL(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestNormalizeSubscriptionDecodesBase64(t *testing.T) {
	yaml := "proxies:\n  - name: HK-01\n    type: ss\n"
	encoded := base64.StdEncoding.EncodeToString([]byte(yaml))
	if got := string(normalizeSubscription([]byte(encoded))); got != yaml {
		t.Fatalf("base64 subscription not decoded: %q", got)
	}
	if got := string(normalizeSubscription([]byte(yaml))); got != yaml {
		t.Fatalf("plain YAML must stay untouched: %q", got)
	}
}

func TestCountProfileNodes(t *testing.T) {
	body := []byte("mixed-port: 7890\nproxies:\n  - name: a\n    type: ss\n  - name: b\n    type: vmess\nproxy-groups:\n  - name: Proxy\n    type: select\n")
	if got := countProfileNodes(body); got != 2 {
		t.Fatalf("countProfileNodes = %d, want 2", got)
	}
}

func TestParseSubscriptionQuota(t *testing.T) {
	quota := parseSubscriptionQuota(" upload=1024; DOWNLOAD=2048; total=10240; expire=2051222400; x=invalid ")
	if quota == nil || *quota != (SubscriptionQuota{Upload: 1024, Download: 2048, Total: 10240, Expire: 2051222400}) {
		t.Fatalf("unexpected quota: %+v", quota)
	}
	if quota := parseSubscriptionQuota("total=invalid; upload=-1"); quota != nil {
		t.Fatalf("invalid metadata yielded %+v", quota)
	}
}

func TestSubscriptionNamePrefersProviderMetadata(t *testing.T) {
	h := http.Header{}
	h.Set("Content-Disposition", "attachment; filename*=UTF-8''%E9%85%8D%E7%BD%AE.yaml")
	if got := subscriptionName(h, "example.org", "example.org"); got != "配置.yaml" {
		t.Fatalf("filename = %q", got)
	}
	h.Set("Profile-Title", "base64:55So5oi36K6i6ZiF")
	if got := subscriptionName(h, "", "example.org"); got != "用户订阅" {
		t.Fatalf("title = %q", got)
	}
	if got := subscriptionName(nil, "Existing.yaml", "example.org"); got != "Existing.yaml" {
		t.Fatalf("previous name = %q", got)
	}
}

func TestSubscriptionRetriesWithCompatibleClientWhenProviderReturnsLinks(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("vless://node-a\nhysteria2://node-b\n"))
	const yaml = "proxies: []\nrules: [MATCH,DIRECT]\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.UserAgent(), "FlClash/") {
			w.Header().Set("Profile-Title", "Provider profile")
			w.Header().Set("Subscription-Userinfo", "upload=1; download=2; total=50")
			_, _ = w.Write([]byte(yaml))
			return
		}
		_, _ = w.Write([]byte(encoded[:16] + "\r\n" + encoded[16:]))
	}))
	defer server.Close()
	item, err := downloadSubscription(t.Context(), server.URL, "", "")
	if err != nil || string(item.YAML) != yaml || item.Name != "Provider profile" || item.Quota == nil || item.Quota.Total != 50 {
		t.Fatalf("expected compatible profile and its metadata, error=%v", err)
	}
}

func TestSubscriptionDownloadDoesNotBlockStop(t *testing.T) {
	dir := t.TempDir()
	m := Manager{Paths: platform.Paths{
		Config: filepath.Join(dir, "config"),
		Data:   filepath.Join(dir, "data"),
		Logs:   filepath.Join(dir, "state", "logs"),
	}}
	if err := m.Paths.Ensure(); err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		close(started)
		<-req.Context().Done()
	}))
	defer server.Close()
	record, err := json.Marshal(profile{URL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := atomicWrite(m.profilePath(), record); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, _, err := m.UpdateProfiles(ctx, nil)
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("refresh stopped before download: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := m.Stop(); err != nil {
		t.Fatalf("stop while subscription is downloading: %v", err)
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("cancelled subscription download succeeded")
	}
}

func TestSubscriptionFallsBackWhenEnvironmentProxyIsUnavailable(t *testing.T) {
	const yaml = "proxies: []\nrules: [MATCH,DIRECT]\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(yaml)) }))
	defer server.Close()
	old := http.DefaultTransport
	transport := old.(*http.Transport).Clone()
	transport.Proxy = func(*http.Request) (*url.URL, error) { return url.Parse("http://127.0.0.1:0") }
	http.DefaultTransport = transport
	defer func() { http.DefaultTransport = old; transport.CloseIdleConnections() }()
	item, err := downloadSubscription(t.Context(), server.URL, "", "")
	if err != nil {
		t.Fatalf("download through unavailable proxy should retry directly: %v", err)
	}
	if string(item.YAML) != yaml {
		t.Fatal("unexpected subscription contents")
	}
}

func TestSubscriptionRetriesCompatibleClientAfterConnectionRejected(t *testing.T) {
	const yaml = "proxies: []\nrules: [MATCH,DIRECT]\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.UserAgent(), "FlClash/") {
			_, _ = w.Write([]byte(yaml))
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = conn.Close()
	}))
	defer server.Close()
	item, err := downloadSubscription(t.Context(), server.URL, "", "")
	if err != nil {
		t.Fatalf("compatible client should recover rejected connection: %v", err)
	}
	if string(item.YAML) != yaml {
		t.Fatal("unexpected subscription contents")
	}
}

func TestSubscriptionNetworkErrorsHideSubscriptionCredentials(t *testing.T) {
	secret := "https://user:password@example.org/private-token?token=secret"
	for _, tc := range []struct {
		cause error
		want  string
	}{
		{&net.DNSError{Err: "lookup failed", Name: secret}, "DNS lookup failed"},
		{&tls.CertificateVerificationError{Err: errors.New(secret)}, "TLS certificate verification failed"},
		{&net.OpError{Op: "dial", Err: errors.New(secret)}, "network or proxy connection failed"},
		{errors.New(secret), "connection interrupted or TLS handshake failed"},
	} {
		err := &url.Error{Op: "Get", URL: secret, Err: tc.cause}
		got := subscriptionNetworkError(err).Error()
		if !strings.Contains(got, tc.want) || strings.Contains(got, "secret") || strings.Contains(got, "password") || strings.Contains(got, "private-token") {
			t.Fatalf("unexpected diagnostic: %s", got)
		}
	}
}

func TestProfileNodeShapes(t *testing.T) {
	for body, want := range map[string]int{
		"proxies: [{name: a}, {name: b}]":                                2,
		"proxies:\n  - name: a\n    alpn:\n      - h2\n      - http/1.1": 1,
	} {
		if got := countProfileNodes([]byte(body)); got != want {
			t.Errorf("nodes = %d, want %d", got, want)
		}
	}
}

func TestActivationKeepsSubscriptionDue(t *testing.T) {
	m := routingTestManager(t)
	p := profile{ProfileInfo: ProfileInfo{ID: strings.Repeat("a", 32), Source: "subscription", Updated: time.Now().Add(-48 * time.Hour), Schedule: ProfileSchedule{Minutes: 60}}, YAML: []byte(routingSource)}
	if err := m.saveLibraryProfile(p); err != nil {
		t.Fatal(err)
	}
	if err := m.ActivateProfile(t.Context(), p.ID); err != nil {
		t.Fatal(err)
	}
	q, err := m.readProfile()
	if err != nil || !q.Updated.Equal(p.Updated) || !q.UpdateDue(time.Now()) {
		t.Fatalf("activation changed update time: %v %v", q.Updated, err)
	}
}

func TestBrokenLibraryEntry(t *testing.T) {
	m := routingTestManager(t)
	good := profile{ProfileInfo: ProfileInfo{ID: strings.Repeat("b", 32), Source: "file"}, YAML: []byte(routingSource)}
	if err := m.saveLibraryProfile(good); err != nil {
		t.Fatal(err)
	}
	bad := strings.Repeat("a", 32)
	if err := atomicWrite(filepath.Join(m.libraryDir(), bad), []byte("{")); err != nil {
		t.Fatal(err)
	}
	_, cards, err := m.ProfileLibrary()
	if err != nil || len(cards) != 2 || !cards[0].Invalid || cards[0].ID != bad {
		t.Fatalf("cards=%d err=%v", len(cards), err)
	}
	if err := m.ActivateProfile(t.Context(), good.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteBrokenProfile(good.ID); err == nil {
		t.Fatal("removed active profile")
	}
	if err := m.DeleteBrokenProfile(bad); err != nil {
		t.Fatal(err)
	}
	current, cards, err := m.ProfileLibrary()
	if err != nil || len(cards) != 1 || current.ID != good.ID {
		t.Fatalf("unexpected library after removal: %v %v", cards, err)
	}
}

func TestBatchRefreshSkipsDamagedEntry(t *testing.T) {
	m := routingTestManager(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(routingSource)) }))
	defer server.Close()
	good := profile{ProfileInfo: ProfileInfo{ID: strings.Repeat("b", 32), Source: "subscription", Name: "saved"}, URL: server.URL}
	if err := m.saveLibraryProfile(good); err != nil {
		t.Fatal(err)
	}
	bad := strings.Repeat("a", 32)
	if err := atomicWrite(filepath.Join(m.libraryDir(), bad), []byte("{")); err != nil {
		t.Fatal(err)
	}
	updated, failures, err := m.UpdateProfiles(t.Context(), nil)
	if err != nil || updated != 1 || len(failures) != 1 || !errors.Is(failures[bad], invalidProfile) {
		t.Fatalf("updated %d failures %v err %v", updated, failures, err)
	}
	good.ID = bad
	if err := m.saveLibraryProfile(good); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteBrokenProfile(bad); err == nil {
		t.Fatal("stale confirmation deleted repaired profile")
	}
	if _, err := m.libraryProfile(bad); err != nil {
		t.Fatal(err)
	}
}

func TestRecoverDamagedActiveProfile(t *testing.T) {
	m := routingTestManager(t)
	if err := atomicWrite(m.profilePath(), []byte("{")); err != nil {
		t.Fatal(err)
	}
	good := profile{ProfileInfo: ProfileInfo{ID: strings.Repeat("a", 32), Source: "file"}, YAML: []byte(routingSource)}
	if err := m.saveLibraryProfile(good); err != nil {
		t.Fatal(err)
	}
	_, cards, err := m.ProfileLibrary()
	if err == nil || len(cards) != 1 || cards[0].ID != good.ID {
		t.Errorf("expected warning and usable library: %v %v", cards, err)
	}
	if err := m.ActivateProfile(t.Context(), good.ID); err != nil {
		t.Fatal(err)
	}
	current, err := m.readProfile()
	if err != nil || current.ID != good.ID {
		t.Fatal("replacement not active")
	}
	paths, _ := filepath.Glob(m.profilePath() + ".damaged-*")
	if len(paths) != 1 {
		t.Fatal("missing recovery copy")
	}
	body, err := os.ReadFile(paths[0])
	if err != nil || string(body) != "{" {
		t.Fatal("damaged file not preserved")
	}
}

func TestImportOverDamagedActiveProfile(t *testing.T) {
	m := routingTestManager(t)
	if err := atomicWrite(m.profilePath(), []byte("{")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "new.yaml")
	if err := os.WriteFile(path, []byte(routingSource), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.ImportProfile(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	current, err := m.readProfile()
	if err != nil || current.Name != "new.yaml" || string(current.YAML) != routingSource {
		t.Fatalf("import failed: %v", err)
	}
}
