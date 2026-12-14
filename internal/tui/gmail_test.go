package tui

import (
	"strings"
	"testing"

	"github.com/Nyakooo/termihomo/internal/core"
)

func TestGmailBatchDialog(t *testing.T) {
	m := richModel()
	m.width, m.height = minCols, minRows
	m.handleKey("e", "")
	if !strings.Contains(m.View().Content, "Gmail") {
		t.Fatal("missing Gmail action")
	}
	if cmd := m.handleKey("g", ""); cmd == nil {
		t.Fatal("no batch command")
	}
	gen := m.services.generation
	ok := core.ServiceStatus{Status: core.ServiceAvailable}
	m.Update(gmailProgress{gen, core.GmailResult{Node: "web-only", Web: ok}, 2})
	m.Update(gmailProgress{gen, core.GmailResult{Node: "mail-ready", IMAP: ok, StartTLS: ok}, 2})
	view := m.View().Content
	for _, label := range []string{"443", "993", "465", "587", "Showing all nodes", "Switch view", "web-only", "mail-ready"} {
		if !strings.Contains(view, label) {
			t.Fatalf("missing %s in %s", label, view)
		}
	}
	m.handleKey("v", "")
	view = m.View().Content
	if !strings.Contains(view, "Showing passing nodes only") || !strings.Contains(view, "Switch view") || strings.Contains(view, "web-only") || !strings.Contains(view, "mail-ready") {
		t.Fatal("incorrect results")
	}
	m.handleKey("esc", "")
	m.Update(gmailProgress{gen, core.GmailResult{Node: "late"}, 2})
	if m.services.gmail != nil || !m.services.dialog || m.services.cancel != nil {
		t.Fatal("batch not closed")
	}
}
