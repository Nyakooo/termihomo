package tui

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/Nyakooo/termihomo/internal/core"
	"github.com/Nyakooo/termihomo/internal/i18n"
)

type gmailPanel struct {
	results       []core.GmailResult
	total, cursor int
	only          bool
}

type gmailProgress struct {
	generation uint64
	result     core.GmailResult
	total      int
}

func (m *model) stopGmail() {
	s := &m.services
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.generation++
	s.gmail = nil
	s.err = nil
	clear(s.pending[:])
}

func (m *model) startGmail() tea.Cmd {
	if m.snapshot.status.State != "Running" {
		m.services.err = i18n.Message("Start Mihomo before checking Gmail")
		return nil
	}
	m.stopGmail()
	m.services.gmail = &gmailPanel{}
	base := m.testContext()
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	m.services.cancel = cancel
	manager, generation, send := m.manager, m.services.generation, m.send
	return func() tea.Msg {
		defer cancel()
		err := manager.CheckGmail(ctx, func(result core.GmailResult, total int) {
			if send != nil {
				send(gmailProgress{generation, result, total})
			}
		})
		return serviceBatchDone{generation, err}
	}
}

func (m *model) gmailKey(key string) tea.Cmd {
	g := m.services.gmail
	switch key {
	case "esc", "e":
		m.stopGmail()
	case "v":
		g.only = !g.only
		g.cursor = 0
	case "r":
		return m.startGmail()
	case "up", "k":
		g.cursor = max(0, g.cursor-1)
	case "down", "j":
		g.cursor = min(max(0, g.count()-1), g.cursor+1)
	case "home":
		g.cursor = 0
	case "end":
		g.cursor = max(0, g.count()-1)
	}
	return nil
}

func (g *gmailPanel) count() int {
	n := 0
	for _, r := range g.results {
		if !g.only || r.Usable() {
			n++
		}
	}
	return n
}

func (m *model) gmailLines(height, w int) []string {
	g := m.services.gmail
	passing := 0
	for _, r := range g.results {
		if r.Usable() {
			passing++
		}
	}
	summary := fmt.Sprintf("%d/%d · %s %d", len(g.results), g.total, m.lang.Text("Usable"), passing)
	if m.services.cancel != nil {
		summary += " · " + m.lang.Text("Testing…")
	}
	scope := "Showing all nodes"
	if g.only {
		scope = "Showing passing nodes only"
	}
	lines := []string{summary, m.lang.Text(scope), m.style.dim(m.lang.Text("Pass: 993 and (465 or 587)"))}
	if m.services.err != nil {
		lines = append(lines, m.style.err(clip(safe(m.lang.Error(m.services.err)), w)))
	}
	lines = append(lines, m.style.dim("443   993   465   587   "+m.lang.Text("Node")))
	mark := func(s core.ServiceStatus) string {
		if s.Status == core.ServiceAvailable {
			return m.style.fg(m.style.p.ok, " ✓    ")
		}
		if s.Status == core.ServiceTimeout {
			return m.style.warn(" …    ")
		}
		return m.style.err(" ×    ")
	}
	first := max(0, g.cursor-(height-len(lines))+1)
	i := 0
	for _, r := range g.results {
		if g.only && !r.Usable() {
			continue
		}
		if len(lines) >= height {
			break
		}
		if i >= first {
			name := clip(safe(r.Node), w-26)
			if r.Usable() {
				name = m.style.fg(m.style.p.ok, name)
			}
			prefix := "  "
			if i == g.cursor {
				prefix = "› "
			}
			lines = append(lines, mark(r.Web)+mark(r.IMAP)+mark(r.SMTP)+mark(r.StartTLS)+prefix+name)
		}
		i++
	}
	return lines
}
