package ui

import (
	"context"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/mrcne/wrikery/internal/store"
)

// The failure text names the host that was checked, so the row must not move to another one while the check runs.
func TestDataCenterRowKeepsThePickWhileACheckRuns(t *testing.T) {
	f := newFirstRun(stepSignIn, "", defaultKeyMap(), false, false, "")
	f.hosts = []string{"www.wrike.com", "app-eu.wrike.com"}
	f.onRow, f.verifying = true, true
	for _, k := range []tea.KeyPressMsg{{Code: tea.KeySpace, Text: " "}, {Code: tea.KeyRight}, {Code: tea.KeyLeft}} {
		f, _ = f.Update(k)
	}
	if f.pick != 0 {
		t.Errorf("pick = %d, the row moved while the token was being checked", f.pick)
	}
}

// Every store change of spaces or folders during the first sync starts a picker load of its own,
// and a load that read the store before the spaces landed can answer after one that read it afterwards.
func TestFirstRunKeepsTheNewerPickerWhenAnOlderLoadAnswersLate(t *testing.T) {
	opts := rootTestOptions(t)
	opts.FirstRun = true
	m := New(opts)
	m.firstRun.step = stepScopes
	changed := StoreChangedMsg{Entities: []string{"spaces", "folders"}}
	titles := func(m Model) []string {
		var out []string
		for _, it := range m.firstRun.items {
			out = append(out, it.scope.Title)
		}
		return out
	}

	next, cmd := m.Update(changed)
	m = next.(Model)
	early := collect(cmd)

	if err := opts.Store.Spaces().ReplaceAll(context.Background(), []store.Space{{ID: "IEAASPACE1", Title: "Platform"}}); err != nil {
		t.Fatal(err)
	}
	next, cmd = m.Update(changed)
	m = pump(next.(Model), collect(cmd)...)
	if got := titles(m); len(got) != 2 || got[1] != "Platform" {
		t.Fatalf("rows after the second load = %v, want My tasks and Platform", got)
	}

	m = pump(m, early...)
	if got := titles(m); len(got) != 2 || got[1] != "Platform" {
		t.Errorf("rows after the first load answered late = %v, the older list came back", got)
	}
}
