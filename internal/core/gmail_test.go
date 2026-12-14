package core

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestGmailEligibility(t *testing.T) {
	ok := ServiceStatus{Status: ServiceAvailable}
	for _, r := range []GmailResult{{Web: ok}, {IMAP: ok}, {SMTP: ok, StartTLS: ok}} {
		if r.Usable() {
			t.Fatal("missing mail protocol accepted")
		}
	}
	for _, r := range []GmailResult{{IMAP: ok, SMTP: ok}, {IMAP: ok, StartTLS: ok}} {
		if !r.Usable() {
			t.Fatal("valid SMTP route not accepted")
		}
	}
}

func TestGmailHandshake(t *testing.T) {
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	defer fixture.Close()
	pool := x509.NewCertPool()
	pool.AddCert(fixture.Certificate())
	for _, tc := range []struct {
		target string
		bad    bool
	}{
		{"IMAP 993", false}, {"SMTP 465", false}, {"STARTTLS 587", false}, {"IMAP 993", true}, {"STARTTLS 587", true}, {"SMTP 465", true},
	} {
		t.Run(fmt.Sprint(tc.target, tc.bad), func(t *testing.T) {
			a, b := net.Pipe()
			defer a.Close()
			deadline := time.Now().Add(3 * time.Second)
			a.SetDeadline(deadline)
			b.SetDeadline(deadline)
			go func() {
				defer b.Close()
				hello := func(c net.Conn, upgrade bool) bool {
					fmt.Fprint(c, "220 test ready\r\n")
					line, _ := bufio.NewReader(c).ReadString('\n')
					if !strings.HasPrefix(line, "EHLO ") {
						return false
					}
					if !upgrade || tc.bad {
						fmt.Fprint(c, "250 test\r\n")
						return false
					}
					fmt.Fprint(c, "250-test\r\n250 STARTTLS\r\n")
					line, _ = bufio.NewReader(c).ReadString('\n')
					if line != "STARTTLS\r\n" {
						return false
					}
					fmt.Fprint(c, "220 proceed\r\n")
					return true
				}
				if tc.target == "STARTTLS 587" && !hello(b, true) {
					return
				}
				c := tls.Server(b, fixture.TLS)
				if c.Handshake() != nil {
					return
				}
				switch tc.target {
				case "IMAP 993":
					if tc.bad {
						fmt.Fprint(c, "* BYE rejected\r\n")
					} else {
						fmt.Fprint(c, "* OK ready\r\n")
					}
				case "SMTP 465":
					hello(c, false)
				default:
					line, _ := bufio.NewReader(c).ReadString('\n')
					if strings.HasPrefix(line, "EHLO ") {
						fmt.Fprint(c, "250 ready\r\n")
					}
				}
			}()
			name := "example.com"
			if tc.target == "SMTP 465" && tc.bad {
				name = "wrong.invalid"
			}
			err := checkMailProtocol(t.Context(), a, tc.target, &tls.Config{ServerName: name, RootCAs: pool})
			if (err != nil) != tc.bad {
				t.Fatalf("result: %v", err)
			}
		})
	}
}

func TestGmailNodesRealMihomo(t *testing.T) {
	m := realRoutingManager(t)
	var nodes string
	for _, name := range []string{"NodeA", "NodeB", "NodeC", "NodeD", "NodeE", "NodeF"} {
		var mu sync.Mutex
		got := map[string]bool{}
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			got[r.Host] = true
			mu.Unlock()
			c, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			defer c.Close()
			fmt.Fprint(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
			time.Sleep(500 * time.Millisecond)
		}))
		defer proxy.Close()
		host, port, _ := net.SplitHostPort(strings.TrimPrefix(proxy.URL, "http://"))
		nodes += fmt.Sprintf("  - {name: %s, type: http, server: %s, port: %s}\n", name, host, port)
		t.Cleanup(func() {
			mu.Lock()
			defer mu.Unlock()
			for _, addr := range []string{"www.google.com:443", "imap.gmail.com:993", "smtp.gmail.com:465", "smtp.gmail.com:587"} {
				if !got[addr] {
					t.Errorf("%s did not receive %s: %v", name, addr, got)
				}
			}
		})
	}
	source := "proxies:\n" + nodes + "proxy-groups:\n  - {name: Main, type: select, proxies: [NodeA, NodeB]}\nrules:\n  - MATCH,REJECT\n"
	saveRoutingProfile(t, m, profile{ProfileInfo: ProfileInfo{Source: "file"}, YAML: []byte(source)})
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := m.startOn(ctx, "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer m.Stop()
	start := time.Now()
	n := 0
	err := m.CheckGmail(ctx, func(r GmailResult, total int) {
		n++
		if total != 6 || r.Usable() {
			t.Errorf("%+v total %d", r, total)
		}
	})
	t.Log("batch", time.Since(start))
	if err != nil || n != 6 {
		t.Fatalf("reports %d: %v", n, err)
	}
	proxies, err := m.Proxies(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range proxies {
		if p.Name == "Main" && p.Now != "NodeA" {
			t.Fatal("changed user selector")
		}
	}
}
