package core

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Nyakooo/termihomo/internal/i18n"
)

type GmailResult struct {
	Node                      string
	Web, IMAP, SMTP, StartTLS ServiceStatus
}

func (r GmailResult) Usable() bool {
	return r.IMAP.Status == ServiceAvailable && (r.SMTP.Status == ServiceAvailable || r.StartTLS.Status == ServiceAvailable)
}

func (m Manager) CheckGmail(ctx context.Context, report func(GmailResult, int)) error {
	ctx, cancel := context.WithTimeout(ctx, 28*time.Second)
	defer cancel()
	lock, err := m.lockProbe(ctx)
	if err != nil {
		return err
	}
	defer lock.Close()
	state, err := m.runningInstance()
	if err != nil {
		return err
	}
	addresses := state.probeAddresses()
	if len(addresses) < probeCount {
		return ErrServiceProbeNeedsRestart
	}
	proxies, err := state.proxies(ctx)
	if err != nil {
		return err
	}
	var nodes []string
	for _, p := range proxies {
		if p.IsGroup() {
			continue
		}
		switch p.Type {
		case "Direct", "Reject", "Compatible", "Pass", "PassRule", "RejectDrop":
			continue
		}
		nodes = append(nodes, p.Name)
	}
	if len(nodes) == 0 {
		return i18n.Message("No proxy nodes to test")
	}
	// Each worker owns its selector until all four protocol checks finish.
	jobs := make(chan string, len(nodes))
	for _, node := range nodes {
		jobs <- node
	}
	close(jobs)
	rounds := (len(nodes) + probeCount - 1) / probeCount
	budget := min(4*time.Second, max(time.Second, 24*time.Second/time.Duration(rounds)))
	var workers sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	for index, address := range addresses {
		workers.Go(func() {
			for node := range jobs {
				if ctx.Err() != nil {
					return
				}
				var checks [4]ServiceStatus
				item, done := context.WithTimeout(ctx, budget)
				err := state.probeServices(item, index, address, node, []string{"Google 443", "IMAP 993", "SMTP 465", "STARTTLS 587"}, func(i int, s ServiceStatus) { checks[i] = s })
				done()
				mu.Lock()
				if ctx.Err() == nil {
					if err != nil && item.Err() != context.DeadlineExceeded {
						firstErr = err
						cancel()
					} else {
						for i := range checks {
							if checks[i].Status == "" {
								checks[i].Status = ServiceTimeout
							}
						}
						report(GmailResult{node, checks[0], checks[1], checks[2], checks[3]}, len(nodes))
					}
				}
				mu.Unlock()
			}
		})
	}
	workers.Wait()
	if firstErr != nil {
		return firstErr
	}
	if ctx.Err() == context.DeadlineExceeded {
		return i18n.Message("Time limit reached. Results are partial.")
	}
	return ctx.Err()
}

type tunnelConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c tunnelConn) Read(p []byte) (int, error) { return c.reader.Read(p) }

func mailProbe(ctx context.Context, proxy *url.URL, target string) error {
	addr := map[string]string{"IMAP 993": "imap.gmail.com:993", "SMTP 465": "smtp.gmail.com:465", "STARTTLS 587": "smtp.gmail.com:587"}[target]
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	raw, err := (&net.Dialer{}).DialContext(ctx, "tcp", proxy.Host)
	if err != nil {
		return err
	}
	defer raw.Close()
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		raw.SetDeadline(deadline)
	}
	password, _ := proxy.User.Password()
	auth := base64.StdEncoding.EncodeToString([]byte(proxy.User.Username() + ":" + password))
	if _, err = fmt.Fprintf(raw, "CONNECT %s HTTP/1.1\r\nHost: %s\r\nProxy-Authorization: Basic %s\r\n\r\n", addr, addr, auth); err != nil {
		return err
	}
	reader := bufio.NewReader(raw)
	resp, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("CONNECT: %d", resp.StatusCode)
	}
	// A plaintext SMTP greeting can arrive in the same read as the CONNECT response.
	return checkMailProtocol(ctx, tunnelConn{raw, reader}, target, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
}

func checkMailProtocol(ctx context.Context, conn net.Conn, target string, config *tls.Config) error {
	if target != "STARTTLS 587" {
		secure := tls.Client(conn, config)
		if err := secure.HandshakeContext(ctx); err != nil {
			return err
		}
		conn = secure
	}
	if target == "IMAP 993" {
		line, err := bufio.NewReader(conn).ReadSlice('\n')
		if err != nil {
			return err
		}
		if !strings.HasPrefix(strings.ToUpper(string(line)), "* OK ") {
			return fmt.Errorf("invalid IMAP greeting")
		}
		return nil
	}
	client, err := smtp.NewClient(conn, config.ServerName)
	if err != nil {
		return err
	}
	defer client.Close()
	if err := client.Hello("localhost"); err != nil {
		return err
	}
	if target == "STARTTLS 587" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return fmt.Errorf("STARTTLS unavailable")
		}
		return client.StartTLS(config)
	}
	return nil
}
