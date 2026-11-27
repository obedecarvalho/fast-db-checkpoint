package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestTableCursorRemainsVisible(t *testing.T) {
	m := newModel(nil, "test")
	m.width, m.height = 80, 12
	m.openTables = map[string]bool{"schema": true}
	for i := 0; i < 30; i++ {
		m.tables = append(m.tables, table{"schema", fmt.Sprintf("tabela_muito_longa_%02d", i)})
	}
	for i := range m.entries() {
		m.tableCursor = i
		if view := m.View(); !strings.Contains(view, "> ") {
			t.Fatalf("cursor %d não visível:\n%s", i, view)
		}
	}
}

func TestComparisonMetadata(t *testing.T) {
	m := newModel(nil, "test")
	m.hasTable = true
	m.selected = table{"alpha", "dados"}
	m.source = &checkpoint{ID: "cp_origem", Schema: "alpha", Table: "dados", Created: time.Date(2024, 1, 2, 12, 0, 0, 0, time.Local), Key: []string{"id"}}
	if view := m.View(); !strings.Contains(view, "Origem:") || !strings.Contains(view, "Criado: 2024-01-02 12:00:00") || !strings.Contains(view, "ID: cp_origem") {
		t.Fatal(view)
	}
	m.comp = &comparison{}
	m.destinationCheckpoint = &checkpoint{ID: "cp_destino", Schema: "alpha", Table: "dados", Created: time.Date(2024, 1, 3, 12, 0, 0, 0, time.Local), Key: []string{"id"}}
	if view := m.View(); !strings.Contains(view, "Destino:") || !strings.Contains(view, "Criado: 2024-01-03 12:00:00") || strings.Count(view, "Criado:") != 2 || !strings.Contains(view, "ID: cp_destino") {
		t.Fatal(view)
	}
	m.destinationCheckpoint = nil
	if view := m.View(); !strings.Contains(view, "Destino: Estado atual") || !strings.Contains(view, "Criado: —") {
		t.Fatal(view)
	}
}

func TestThreePanelsAndAccordion(t *testing.T) {
	m := newModel(nil, "test")
	m.tables = []table{{"alpha", "first"}, {"alpha", "second"}, {"beta", "third"}}
	view := m.View()
	for _, text := range []string{"Schemas / tabelas", "Checkpoints", "Resultados", "▶ alpha"} {
		if !strings.Contains(view, text) {
			t.Fatal(view)
		}
	}
	if strings.Contains(view, "Todos os checkpoints") || strings.Contains(view, "first") {
		t.Fatal(view)
	}
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(model)
	if view = m.View(); !strings.Contains(view, "▼ alpha") || !strings.Contains(view, "first") || strings.Contains(view, "third") {
		t.Fatal(view)
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = updated.(model)
	if m.focus != 1 {
		t.Fatal(m.focus)
	}
}

func TestCheckpointSelectionAndDelete(t *testing.T) {
	m := newModel(nil, "test")
	m.hasTable = true
	m.focus = 1
	m.selected = table{"alpha", "first"}
	m.checkpoints = []checkpoint{{ID: "cp_one"}, {ID: "cp_two"}}
	if view := m.View(); !strings.Contains(view, "Criar checkpoint") || !strings.Contains(view, "cp_one") {
		t.Fatal(view)
	}
	m.checkpointCursor = 1
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(model)
	if m.source == nil || m.source.ID != "cp_one" {
		t.Fatal("origem não selecionada")
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = updated.(model)
	if m.source != nil {
		t.Fatal("origem não cancelada")
	}
	m.checkpointCursor = 1
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	m = updated.(model)
	if !m.confirming {
		t.Fatal("confirmação ausente")
	}
}

func TestCountsAndCheckpointList(t *testing.T) {
	m := newModel(nil, "test")
	tb := table{"alpha", "uma_tabela_com_nome_bem_longo"}
	m.tables = []table{tb}
	m.counts = map[table]int64{tb: 12}
	m.openTables = map[string]bool{"alpha": true}
	if view := m.View(); !strings.Contains(view, "(12)") {
		t.Fatal(view)
	}
	m.hasTable, m.selected, m.focus = true, tb, 1
	m.checkpoints = []checkpoint{{ID: "cp_listado"}}
	if !strings.Contains(m.View(), "cp_listado") {
		t.Fatal(m.View())
	}
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	m = updated.(model)
	if m.confirming {
		t.Fatal("opção criar não pode ser excluída")
	}
}

func TestDestinationExcludesSource(t *testing.T) {
	m := newModel(nil, "test")
	m.hasTable, m.focus = true, 1
	m.checkpoints = []checkpoint{{ID: "cp_first"}, {ID: "cp_source"}, {ID: "cp_last"}}
	m.checkpointCursor = 2
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(model)
	dest := m.destinations()
	if len(dest) != 2 || dest[0].ID != "cp_first" || dest[1].ID != "cp_last" {
		t.Fatalf("destinos: %+v", dest)
	}
	view := m.View()
	if strings.Count(view, "cp_source") != 1 || !strings.Contains(view, "cp_first") || !strings.Contains(view, "cp_last") {
		t.Fatal(view)
	}
	for i := 0; i < 4; i++ {
		updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
		m = updated.(model)
	}
	if m.checkpointCursor != 2 {
		t.Fatalf("cursor: %d", m.checkpointCursor)
	}
}
