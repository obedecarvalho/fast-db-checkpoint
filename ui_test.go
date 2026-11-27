package main

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestSchemaAccordion(t *testing.T) {
	m := model{screen: "tables", tables: []table{{"alpha", "first"}, {"alpha", "second"}, {"beta", "third"}}, cursor: 1}
	if view := m.View(); !strings.Contains(view, "▶ alpha") || strings.Contains(view, "first") {
		t.Fatal(view)
	}
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(model)
	if view := m.View(); !strings.Contains(view, "▼ alpha") || !strings.Contains(view, "first") || strings.Contains(view, "third") {
		t.Fatal(view)
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(model)
	if strings.Contains(m.View(), "first") {
		t.Fatal(m.View())
	}

	m.screen, m.pending, m.cursor = "checkpoints", "all", 0
	m.checkpoints = []checkpoint{{Schema: "alpha", Table: "first", ID: "cp_1"}, {Schema: "alpha", Table: "second", ID: "cp_2"}, {Schema: "beta", Table: "third", ID: "cp_3"}}
	if view := m.View(); !strings.Contains(view, "▶ alpha") || strings.Contains(view, "cp_1") {
		t.Fatal(view)
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(model)
	if view := m.View(); !strings.Contains(view, "▼ alpha") || !strings.Contains(view, "cp_1") || strings.Contains(view, "cp_3") {
		t.Fatal(view)
	}
	m.cursor = 1
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	m = updated.(model)
	if m.screen != "confirm" || m.old.ID != "cp_1" {
		t.Fatalf("seleção incorreta: %+v", m.old)
	}
}
