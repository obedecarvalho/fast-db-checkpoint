package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

func TestResultTablesAndDetails(t *testing.T) {
	m := newModel(nil, "test")
	m.comp = &comparison{key: []string{"id"}, cols: []column{{Name: "id"}, {Name: "nome"}}}
	old, newer := `{"id":1,"nome":null}`, `{"id":1,"nome":"José"}`
	m.results[0] = []resultRow{{New: &newer}}
	m.results[2] = []resultRow{{Old: &old, New: &newer, Changed: []bool{false, true}}}
	lines := strings.Join(m.resultLines(), "\n")
	for _, value := range []string{"┌────┬", "│ id │ nome", `│ 1  │ "José"`, "├────┼", "└────┴", "coluna", "anterior", `nome   │ null`, `"José"`} {
		if !strings.Contains(lines, value) {
			t.Fatalf("tabela sem %q:\n%s", value, lines)
		}
	}
	m.focus = 2
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("v")})
	m = updated.(model)
	if !m.resultsDetails || !strings.Contains(strings.Join(m.resultDetailLines(200), "\n"), old) {
		t.Fatal("detalhes não exibem o registro anterior")
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("v")})
	m = updated.(model)
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("]")})
	if updated.(model).horizontal == 0 {
		t.Fatal("rolagem horizontal não avançou")
	}
}

func TestResultFiltersUseNewShortcuts(t *testing.T) {
	lipgloss.SetColorProfile(termenv.ANSI256)
	m := newModel(nil, "test")
	m.comp = &comparison{counts: [3]int64{1, 2, 3}}
	m.focus, m.resultsZoom = 2, true
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("d")})
	m = updated.(model)
	if cmd == nil || m.filters[1] || !m.filters[0] || !m.filters[2] {
		t.Fatal("atalho d deve desativar somente o filtro de exclusões")
	}
	view := m.View()
	plain := ansi.Strip(view)
	if !strings.Contains(plain, "[I]nsert: 1 [D]elete: 2 [U]pdate: 3") || !strings.Contains(view, "\x1b[9m") || strings.Contains(plain, "leitura aberta") {
		t.Fatalf("filtros inesperados:\n%q", view)
	}
}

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

func TestTableDisplayAndContextualHelp(t *testing.T) {
	lipgloss.SetColorProfile(termenv.ANSI256)
	t.Cleanup(func() { lipgloss.SetColorProfile(termenv.Ascii) })
	m := newModel(nil, "test")
	selected := table{"alpha", "selecionada"}
	other := table{"alpha", "outra"}
	m.tables = []table{selected, other}
	m.openTables = map[string]bool{"alpha": true}
	m.counts = map[table]int64{other: 2}
	m.hasTable, m.selected = true, selected
	view := m.View()
	if strings.Contains(view, "(0)") || !strings.Contains(view, "outra (2)") || strings.Contains(view, "selecionada *") {
		t.Fatal(view)
	}
	if !strings.Contains(view, "\x1b[48;5;240m") {
		t.Fatalf("tabela selecionada sem fundo destacado: %q", view)
	}
	if strings.Contains(view, "d: excluir") {
		t.Fatal("dica de exclusão exibida no painel de tabelas")
	}
	m.focus = 1
	m.checkpoints = []checkpoint{{ID: "cp_teste"}}
	m.checkpointCursor = 1
	if !strings.Contains(m.View(), "d: excluir") {
		t.Fatal("dica de exclusão ausente no painel de checkpoints")
	}
}

func TestContextualHelpByApplicationState(t *testing.T) {
	m := newModel(nil, "test")
	m.width = 160
	check := func(want, absent string) {
		t.Helper()
		lines := strings.Split(m.View(), "\n")
		help := lines[len(lines)-2]
		if !strings.Contains(help, want) || (absent != "" && strings.Contains(help, absent)) {
			t.Fatalf("legenda %q: esperado %q, proibido %q", help, want, absent)
		}
	}
	m.focus = 2
	check("Tab/Shift+Tab: painel", "filtros")
	m.focus, m.hasTable = 1, true
	check("Enter: selecionar", "d: excluir")
	m.checkpoints = []checkpoint{{ID: "cp"}}
	m.checkpointCursor = 1
	check("d: excluir", "Esc: voltar")
	m.source = &m.checkpoints[0]
	check("Esc: voltar", "d: excluir")
	m.comp = &comparison{}
	check("Esc: voltar", "Enter: selecionar")
	m.focus = 2
	check("z: zoom", "z: restaurar")
	m.resultsZoom = true
	check("z: restaurar", "Tab: painel")
	m.focus, m.resultsZoom, m.searchingTables = 0, false, true
	check("Enter: confirmar", "q: sair")
	m.searchingTables, m.confirming = false, true
	check("s: excluir", "Enter: selecionar")
	m.confirming, m.busy = false, true
	check("Esc/Ctrl+C: cancelar", "q: sair")
}

func TestFilterTablesWithCheckpoints(t *testing.T) {
	m := newModel(nil, "test")
	first := table{"alpha", "sem_checkpoint"}
	second := table{"beta", "com_checkpoint"}
	m.tables = []table{first, second}
	m.counts = map[table]int64{second: 1}
	m.openTables = map[string]bool{"alpha": true, "beta": true}
	m.tableCursor = 3
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	m = updated.(model)
	view := m.View()
	if strings.Contains(view, "alpha") || strings.Contains(view, "sem_checkpoint") || !strings.Contains(view, "com_checkpoint (1)") || m.tableCursor != 0 {
		t.Fatal(view)
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	m = updated.(model)
	if !strings.Contains(m.View(), "sem_checkpoint") {
		t.Fatal("filtro não desativado")
	}
}

func TestFuzzyTableSearch(t *testing.T) {
	m := newModel(nil, "test")
	m.tables = []table{{"vendas", "clientes"}, {"outro", "pedidos"}}
	for _, key := range []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune{'/'}},
		{Type: tea.KeyRunes, Runes: []rune("VND.CLT")},
	} {
		updated, _ := m.Update(key)
		m = updated.(model)
	}
	if view := m.View(); !strings.Contains(view, "clientes") || strings.Contains(view, "pedidos") || !strings.Contains(view, "Busca: /VND.CLT") {
		t.Fatal(view)
	}
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(model)
	if m.searchingTables || m.tableSearch == "" {
		t.Fatal("busca não confirmada")
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = updated.(model)
	if m.tableSearch != "" {
		t.Fatal("busca não foi limpa")
	}
}

func TestComparisonMetadata(t *testing.T) {
	m := newModel(nil, "test")
	m.hasTable = true
	m.selected = table{"alpha", "dados"}
	m.source = &checkpoint{ID: "cp_origem", Schema: "alpha", Table: "dados", Created: time.Date(2024, 1, 2, 12, 0, 0, 0, time.Local), Key: []string{"id"}}
	if view := m.View(); !strings.Contains(view, "Origem: cp_origem") || !strings.Contains(view, "Criado: 2024-01-02 12:00:00") || strings.Contains(view, "ID:") {
		t.Fatal(view)
	}
	m.comp = &comparison{}
	m.destinationCheckpoint = &checkpoint{ID: "cp_destino", Schema: "alpha", Table: "dados", Created: time.Date(2024, 1, 3, 12, 0, 0, 0, time.Local), Key: []string{"id"}}
	if view := m.View(); !strings.Contains(view, "Destino: cp_destino") || !strings.Contains(view, "Criado: 2024-01-03 12:00:00") || strings.Count(view, "Criado:") != 2 {
		t.Fatal(view)
	}
	m.destinationCheckpoint = nil
	if view := m.View(); !strings.Contains(view, "Destino: Estado atual") || !strings.Contains(view, "Criado: —") {
		t.Fatal(view)
	}
}

func TestComparisonResultsZoom(t *testing.T) {
	m := newModel(nil, "test")
	m.width, m.height, m.focus = 80, 20, 2
	m.comp = &comparison{}
	value := `{"texto":"conteúdo longo para aproveitar a largura do painel de resultados"}`
	m.results[0] = []resultRow{{New: &value}}
	key := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'z'}}
	updated, cmd := m.Update(key)
	m = updated.(model)
	if !m.resultsZoom || cmd != nil {
		t.Fatal("zoom não ativado ou carregamento desnecessário")
	}
	view := m.View()
	if strings.Contains(view, "Schemas / tabelas") || strings.Contains(view, "Checkpoints") || !strings.Contains(view, "Resultados") || !strings.Contains(view, value) {
		t.Fatal(view)
	}
	for _, tab := range []tea.KeyMsg{{Type: tea.KeyTab}, {Type: tea.KeyShiftTab}} {
		updated, _ = m.Update(tab)
		m = updated.(model)
		if m.focus != 2 {
			t.Fatal("foco mudou para painel oculto")
		}
	}
	updated, _ = m.Update(key)
	m = updated.(model)
	if m.resultsZoom || !strings.Contains(m.View(), "Schemas / tabelas") || !strings.Contains(m.View(), "Checkpoints") {
		t.Fatal("painéis não restaurados")
	}
	updated, _ = m.Update(key)
	m = updated.(model)
	// A comparison without a transaction is sufficient to verify cleanup state.
	m.comp = nil
	m.closeComparison()
	if m.resultsZoom {
		t.Fatal("zoom persistiu após fechar a comparação")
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

func TestDestinationShowsDisabledSource(t *testing.T) {
	m := newModel(nil, "test")
	m.hasTable, m.focus = true, 1
	m.checkpoints = []checkpoint{{ID: "cp_first"}, {ID: "cp_source"}, {ID: "cp_last"}}
	m.checkpointCursor = 2
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(model)
	view := m.View()
	if strings.Count(view, "cp_source") != 2 || strings.Contains(view, "origem indisponível") || !strings.Contains(view, "cp_first") || !strings.Contains(view, "cp_last") {
		t.Fatal(view)
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = updated.(model)
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = updated.(model)
	if m.checkpointCursor != 3 {
		t.Fatal("navegação não pulou a origem")
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyUp})
	m = updated.(model)
	if m.checkpointCursor != 1 {
		t.Fatal("navegação reversa não pulou a origem")
	}
	m.checkpointCursor = 2 // Proteção adicional contra seleção direta da origem.
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(model)
	if cmd != nil || m.busy || m.source == nil || m.comp != nil {
		t.Fatal("origem foi aceita como destino")
	}
	for i := 0; i < 4; i++ {
		updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
		m = updated.(model)
	}
	if m.checkpointCursor != 3 {
		t.Fatalf("cursor: %d", m.checkpointCursor)
	}
}

func TestDestinationNavigationSkipsSourceAtEnds(t *testing.T) {
	for _, source := range []int{0, 1} {
		m := newModel(nil, "test")
		m.hasTable, m.focus = true, 1
		m.checkpoints = []checkpoint{{ID: "first"}, {ID: "last"}}
		m.source = &m.checkpoints[source]
		for i := 0; i < 4; i++ {
			updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyDown})
			m = updated.(model)
		}
		if m.checkpointCursor != 2-source {
			t.Fatalf("origem %d: cursor %d", source, m.checkpointCursor)
		}
		for i := 0; i < 4; i++ {
			updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyUp})
			m = updated.(model)
		}
		if m.checkpointCursor != 0 {
			t.Fatalf("origem %d: cursor %d", source, m.checkpointCursor)
		}
	}
}
