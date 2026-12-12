package tui

import (
	"context"
	"errors"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/Nyakooo/termihomo/internal/core"
	"github.com/Nyakooo/termihomo/internal/i18n"
)

type profileProgress struct {
	generation uint64
	stage      string
}

func (m *model) profileAction(label string, run func(context.Context) error) tea.Cmd {
	return m.profileTask(label, func(ctx context.Context) operation {
		return operation{label: label, err: run(ctx)}
	})
}

func (m *model) profileTask(label string, run func(context.Context) operation) tea.Cmd {
	return m.runProfileTask(label, func(ctx context.Context) operation {
		single, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		return run(single)
	})
}

func (m *model) runProfileTask(label string, run func(context.Context) operation) tea.Cmd {
	base := m.ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	m.cancelProfile = cancel
	m.profileCancelling = false
	m.profileStarted = time.Now()
	m.profileUpdating, m.profileFrame = true, 0
	m.profileSpinID++
	generation := m.profileSpinID
	send := m.send
	ctx = core.WithProfileProgress(ctx, func(stage string) {
		if send != nil {
			send(profileProgress{generation: generation, stage: stage})
		}
	})
	m.busy = true
	m.feedback = label + "…"
	return tea.Batch(func() tea.Msg {
		defer cancel()
		result := run(ctx)
		if errors.Is(result.err, context.DeadlineExceeded) {
			result.err = i18n.Message("Profile operation timed out; check the subscription or provider connection and retry")
		}
		return result
	}, profileSpinTick(generation))
}

type profileRetry struct {
	delay time.Duration
	after time.Time
}

func (m *model) dueProfiles(now time.Time) map[string]bool {
	var due map[string]bool
	for _, p := range m.snapshot.profiles {
		if p.UpdateDue(now) && !now.Before(m.profileRetries[p.ID].after) {
			if due == nil {
				due = make(map[string]bool)
			}
			due[p.ID] = true
		}
	}
	return due
}

func (m *model) recordProfileResult(id string, err error, now time.Time) {
	if err == nil {
		delete(m.profileFailures, id)
		delete(m.profileRetries, id)
		return
	}
	if m.profileFailures == nil {
		m.profileFailures = make(map[string]error)
	}
	if m.profileRetries == nil {
		m.profileRetries = make(map[string]profileRetry)
	}
	m.profileFailures[id] = err
	delay := min(30*time.Minute, max(time.Minute, 2*m.profileRetries[id].delay))
	m.profileRetries[id] = profileRetry{delay, now.Add(delay)}
}
