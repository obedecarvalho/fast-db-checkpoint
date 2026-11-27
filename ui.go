package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type jobResult struct {
	action string
	value  any
	err    error
}
type startMsg struct{}
type tableList struct {
	tables []table
	counts map[table]int64
}
type checkpointList struct {
	checkpoints []checkpoint
	counts      map[table]int64
}
type listEntry struct {
	kind, schema string
	index        int
}
type model struct {
	db                    *store
	connection            string
	tables                []table
	counts                map[table]int64
	openTables            map[string]bool
	checkpointTablesOnly  bool
	tableSearch           string
	searchingTables       bool
	tableCursor           int
	selected              table
	hasTable              bool
	checkpoints           []checkpoint
	checkpointCursor      int
	source                *checkpoint
	destinationCheckpoint *checkpoint
	confirming            bool
	comp                  *comparison
	resultsZoom           bool
	results               [3][]resultRow
	filters               [3]bool
	page, scroll          int
	focus, width, height  int
	busy                  bool
	cancel                context.CancelFunc
	message               string
}

func newModel(db *store, connection string) model {
	return model{db: db, connection: connection, filters: [3]bool{true, true, true}, width: 120, height: 30}
}
func (m model) Init() tea.Cmd { return func() tea.Msg { return startMsg{} } }
func (m *model) run(action string, f func(context.Context) (any, error)) tea.Cmd {
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.busy = true
	return func() tea.Msg { v, err := f(ctx); return jobResult{action, v, err} }
}
func (m *model) loadTables() tea.Cmd {
	return m.run("tables", func(ctx context.Context) (any, error) {
		tables, err := m.db.tables(ctx)
		if err != nil {
			return nil, err
		}
		counts, err := m.db.checkpointCounts(ctx)
		if err != nil {
			return nil, err
		}
		return tableList{tables, counts}, nil
	})
}
func (m *model) loadCheckpoints() tea.Cmd {
	t := m.selected
	return m.run("checkpoints", func(ctx context.Context) (any, error) {
		checkpoints, err := m.db.checkpoints(ctx, &t)
		if err != nil {
			return nil, err
		}
		counts, err := m.db.checkpointCounts(ctx)
		if err != nil {
			return nil, err
		}
		return checkpointList{checkpoints, counts}, nil
	})
}
func (m *model) loadPage() tea.Cmd {
	return m.run("page", func(ctx context.Context) (any, error) {
		var out [3][]resultRow
		for i := range out {
			if m.filters[i] {
				rows, err := m.comp.page(ctx, i, m.page*20)
				if err != nil {
					return nil, err
				}
				out[i] = rows
			}
		}
		return out, nil
	})
}
func (m *model) closeComparison() {
	if m.comp != nil {
		m.comp.tx.Rollback(context.Background())
		m.comp = nil
	}
	m.results = [3][]resultRow{}
	m.page = 0
	m.scroll = 0
	m.resultsZoom = false
	m.destinationCheckpoint = nil
}
func (m model) entries() []listEntry {
	var entries []listEntry
	last := ""
	hasSchema := false
	for i, t := range m.tables {
		if m.checkpointTablesOnly && m.counts[t] == 0 {
			continue
		}
		if !fuzzyMatch(t.Schema+"."+t.Name, m.tableSearch) {
			continue
		}
		if !hasSchema || t.Schema != last {
			entries = append(entries, listEntry{kind: "schema", schema: t.Schema})
			last = t.Schema
			hasSchema = true
		}
		if m.openTables[t.Schema] || m.tableSearch != "" {
			entries = append(entries, listEntry{kind: "table", index: i})
		}
	}
	return entries
}
func fuzzyMatch(value, query string) bool {
	queryRunes := []rune(strings.ToLower(query))
	index := 0
	for _, r := range strings.ToLower(value) {
		if index < len(queryRunes) && r == queryRunes[index] {
			index++
		}
	}
	return index == len(queryRunes)
}
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = v.Width
		m.height = v.Height
		return m, nil
	case startMsg:
		return m, m.loadTables()
	case jobResult:
		m.busy = false
		if m.cancel != nil {
			m.cancel()
			m.cancel = nil
		}
		if v.err != nil {
			m.message = v.err.Error()
			if v.action == "page" {
				m.closeComparison()
			}
			return m, nil
		}
		m.message = ""
		switch v.action {
		case "tables":
			list := v.value.(tableList)
			m.tables, m.counts = list.tables, list.counts
		case "checkpoints":
			list := v.value.(checkpointList)
			m.checkpoints, m.counts = list.checkpoints, list.counts
			m.checkpointCursor = 0
			if n := len(m.entries()); m.tableCursor >= n {
				m.tableCursor = max(0, n-1)
			}
		case "create", "delete":
			m.source = nil
			return m, m.loadCheckpoints()
		case "compare":
			m.comp = v.value.(*comparison)
			m.page = 0
			m.scroll = 0
			m.focus = 2
			return m, m.loadPage()
		case "page":
			m.results = v.value.([3][]resultRow)
		}
	case tea.KeyMsg:
		key := v.String()
		if m.busy {
			if key == "esc" || key == "ctrl+c" {
				m.cancel()
				m.message = "Cancelando..."
			}
			return m, nil
		}
		if m.searchingTables {
			switch v.Type {
			case tea.KeyEsc:
				m.searchingTables = false
				m.tableSearch = ""
			case tea.KeyEnter:
				m.searchingTables = false
			case tea.KeyBackspace, tea.KeyCtrlH:
				runes := []rune(m.tableSearch)
				if len(runes) > 0 {
					m.tableSearch = string(runes[:len(runes)-1])
				}
			case tea.KeyRunes:
				m.tableSearch += string(v.Runes)
			case tea.KeySpace:
				m.tableSearch += " "
			}
			m.tableCursor = 0
			return m, nil
		}
		if key == "ctrl+c" || key == "q" {
			m.closeComparison()
			return m, tea.Quit
		}
		if m.confirming {
			if key == "s" {
				c := m.checkpoints[m.checkpointCursor-1]
				m.confirming = false
				m.closeComparison()
				return m, m.run("delete", func(ctx context.Context) (any, error) { return nil, m.db.delete(ctx, c) })
			}
			if key == "n" || key == "esc" {
				m.confirming = false
			}
			return m, nil
		}
		if key == "tab" {
			if m.resultsZoom {
				return m, nil
			}
			m.focus = (m.focus + 1) % 3
			return m, nil
		}
		if key == "shift+tab" {
			if m.resultsZoom {
				return m, nil
			}
			m.focus = (m.focus + 2) % 3
			return m, nil
		}
		if key == "esc" {
			if m.focus == 0 && m.tableSearch != "" {
				m.tableSearch = ""
				m.tableCursor = 0
			} else if m.focus == 1 && m.source != nil {
				m.closeComparison()
				m.source = nil
				m.checkpointCursor = 0
			} else if m.focus == 2 && m.comp != nil {
				m.closeComparison()
				m.focus = 1
			}
			return m, nil
		}
		switch m.focus {
		case 0:
			entries := m.entries()
			switch key {
			case "c":
				m.checkpointTablesOnly = !m.checkpointTablesOnly
				m.tableCursor = 0
			case "/":
				m.searchingTables = true
				m.tableSearch = ""
				m.tableCursor = 0
			case "up", "k":
				if m.tableCursor > 0 {
					m.tableCursor--
				}
			case "down", "j":
				if m.tableCursor < len(entries)-1 {
					m.tableCursor++
				}
			case "enter":
				if m.tableCursor >= len(entries) {
					break
				}
				entry := entries[m.tableCursor]
				if entry.kind == "schema" {
					if m.tableSearch != "" {
						break
					}
					if m.openTables == nil {
						m.openTables = map[string]bool{}
					}
					m.openTables[entry.schema] = !m.openTables[entry.schema]
				} else {
					m.closeComparison()
					m.selected = m.tables[entry.index]
					m.hasTable = true
					m.checkpoints = nil
					m.source = nil
					m.focus = 1
					return m, m.loadCheckpoints()
				}
			}
		case 1:
			if !m.hasTable {
				break
			}
			if m.comp != nil {
				break
			}
			length := len(m.checkpoints) + 1
			switch key {
			case "up", "k":
				if m.checkpointCursor > 0 {
					m.checkpointCursor--
					if m.source != nil && m.checkpointCursor > 0 && m.checkpoints[m.checkpointCursor-1].ID == m.source.ID {
						m.checkpointCursor--
					}
				}
			case "down", "j":
				if m.checkpointCursor < length-1 {
					next := m.checkpointCursor + 1
					if m.source != nil && m.checkpoints[next-1].ID == m.source.ID {
						next++
					}
					if next < length {
						m.checkpointCursor = next
					}
				}
			case "d":
				if m.source == nil && m.checkpointCursor > 0 && m.checkpointCursor <= len(m.checkpoints) {
					m.confirming = true
				}
			case "enter":
				if m.source == nil {
					if m.checkpointCursor == 0 {
						m.closeComparison()
						t := m.selected
						return m, m.run("create", func(ctx context.Context) (any, error) { return nil, m.db.create(ctx, t) })
					}
					if m.checkpointCursor <= len(m.checkpoints) {
						c := m.checkpoints[m.checkpointCursor-1]
						m.source = &c
						m.checkpointCursor = 0
					}
					break
				}
				var dest *checkpoint
				if m.checkpointCursor > 0 {
					c := m.checkpoints[m.checkpointCursor-1]
					if c.ID == m.source.ID {
						break
					}
					dest = &c
				}
				a := *m.source
				m.closeComparison()
				if dest != nil {
					m.destinationCheckpoint = dest
				}
				return m, m.run("compare", func(ctx context.Context) (any, error) { return m.db.compare(ctx, a, dest) })
			}
		case 2:
			if m.comp == nil {
				break
			}
			switch key {
			case "z":
				m.resultsZoom = !m.resultsZoom
			case "up", "k":
				if m.scroll > 0 {
					m.scroll--
				}
			case "down", "j":
				m.scroll++
			case "1", "2", "3":
				i := int(key[0] - '1')
				m.filters[i] = !m.filters[i]
				m.page = 0
				m.scroll = 0
				return m, m.loadPage()
			case "left", "h":
				if m.page > 0 {
					m.page--
					m.scroll = 0
					return m, m.loadPage()
				}
			case "right", "l":
				var max int64
				for i, on := range m.filters {
					if on && m.comp.counts[i] > max {
						max = m.comp.counts[i]
					}
				}
				if int64((m.page+1)*20) < max {
					m.page++
					m.scroll = 0
					return m, m.loadPage()
				}
			}
		}
	}
	return m, nil
}

func cursor(i, selected int) string {
	if i == selected {
		return "> "
	}
	return "  "
}
func accordion(open bool) string {
	if open {
		return "▼"
	}
	return "▶"
}
func checkpointMetadata(label string, c *checkpoint) []string {
	createdStyle := lipgloss.NewStyle().Faint(true)
	if c == nil {
		return []string{label + ": Estado atual", createdStyle.Render("Criado: —")}
	}
	return []string{label + ": " + c.ID, createdStyle.Render("Criado: " + c.Created.Local().Format("2006-01-02 15:04:05"))}
}
func clipLines(lines []string, selected, height int) []string {
	if height < 1 {
		return nil
	}
	if len(lines) <= height {
		return lines
	}
	start := selected - height + 1
	if start < 0 {
		start = 0
	}
	if start > len(lines)-height {
		start = len(lines) - height
	}
	return lines[start : start+height]
}
func (m model) View() string {
	if m.width < 30 || m.height < 8 {
		return "Terminal pequeno demais (mínimo: 30 colunas × 8 linhas)."
	}
	widths := []int{m.width / 4, m.width / 3, 0}
	widths[2] = m.width - widths[0] - widths[1]
	if m.resultsZoom && m.comp != nil {
		widths[2] = m.width
	}
	height := m.height - 5
	if height < 3 {
		height = 3
	}
	var left, mid, right []string
	for i, e := range m.entries() {
		if e.kind == "schema" {
			left = append(left, cursor(i, m.tableCursor)+accordion(m.openTables[e.schema] || m.tableSearch != "")+" "+e.schema)
		} else {
			t := m.tables[e.index]
			prefix := cursor(i, m.tableCursor) + "  "
			suffix := ""
			if count := m.counts[t]; count > 0 {
				suffix = fmt.Sprintf(" (%d)", count)
			}
			available := max(0, widths[0]-2-ansi.StringWidth(prefix)-ansi.StringWidth(suffix))
			line := prefix + ansi.Truncate(t.Name, available, "…") + suffix
			if m.hasTable && m.selected == t {
				line = lipgloss.NewStyle().Background(lipgloss.Color("240")).Width(widths[0] - 2).Render(line)
			}
			left = append(left, line)
		}
	}
	left = clipLines(left, m.tableCursor, height-3)
	if !m.hasTable {
		mid = append(mid, "Selecione uma tabela.")
	} else {
		mid = append(mid, m.selected.Schema+"."+m.selected.Name)
		if m.source == nil {
			mid = append(mid, cursor(0, m.checkpointCursor)+"Criar checkpoint")
			if len(m.checkpoints) == 0 {
				mid = append(mid, "Nenhum checkpoint.")
			}
			for i, c := range m.checkpoints {
				mid = append(mid, cursor(i+1, m.checkpointCursor)+c.Created.Local().Format("2006-01-02 15:04:05")+" "+c.ID)
			}
		} else {
			mid = append(mid, checkpointMetadata("Origem", m.source)...)
			if m.comp != nil {
				mid = append(mid, checkpointMetadata("Destino", m.destinationCheckpoint)...)
			} else {
				mid = append(mid, "Escolha o destino (Enter)", cursor(0, m.checkpointCursor)+"Estado atual")
				for i, c := range m.checkpoints {
					line := cursor(i+1, m.checkpointCursor) + c.Created.Local().Format("2006-01-02 15:04:05") + " " + c.ID
					if c.ID == m.source.ID {
						line = lipgloss.NewStyle().Faint(true).Render(line)
					}
					mid = append(mid, line)
				}
			}
		}
	}
	midSelected := m.checkpointCursor + 1
	if m.source != nil {
		midSelected += 3
		if m.comp != nil {
			midSelected = 0
		}
	}
	mid = clipLines(mid, midSelected, height-3)
	if m.comp == nil {
		right = append(right, "Selecione origem e destino.")
	} else {
		labels := []string{"Criações", "Exclusões", "Atualizações"}
		for i, l := range labels {
			mark := " "
			if m.filters[i] {
				mark = "x"
			}
			right = append(right, fmt.Sprintf("[%s] %d %s: %d", mark, i+1, l, m.comp.counts[i]))
		}
		right = append(right, fmt.Sprintf("Página %d · leitura aberta", m.page+1))
		var detail []string
		for i, l := range labels {
			if m.filters[i] {
				detail = append(detail, l+":")
				for _, r := range m.results[i] {
					detail = append(detail, strings.Split(ansi.Hardwrap(formatRow(r, i, m.comp.key, m.comp.cols), max(1, widths[2]-2), true), "\n")...)
				}
			}
		}
		available := height - 3 - len(right)
		if available > 0 {
			start := m.scroll
			if start > len(detail) {
				start = len(detail)
			}
			end := start + available
			if end > len(detail) {
				end = len(detail)
			}
			right = append(right, detail[start:end]...)
		}
	}
	panel := func(title string, lines []string, width int, active bool) string {
		style := lipgloss.NewStyle().Border(lipgloss.NormalBorder()).Width(width - 2).Height(height - 2).MaxWidth(width).MaxHeight(height)
		if active {
			style = style.BorderForeground(lipgloss.Color("12"))
		}
		// Every logical item must occupy exactly one terminal line; wrapping would
		// make the cursor and the clipped viewport disagree.
		fit := func(s string) string {
			s = strings.NewReplacer("\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(s)
			return ansi.Truncate(s, width-2, "…")
		}
		for i := range lines {
			lines[i] = fit(lines[i])
		}
		return style.Render(fit(title) + "\n" + strings.Join(lines, "\n"))
	}
	var body string
	if m.resultsZoom && m.comp != nil {
		body = panel("Resultados", right, widths[2], true)
	} else {
		body = lipgloss.JoinHorizontal(lipgloss.Top, panel("Schemas / tabelas", left, widths[0], m.focus == 0), panel("Checkpoints", mid, widths[1], m.focus == 1), panel("Resultados", right, widths[2], m.focus == 2))
	}
	help := "Tab/Shift+Tab: painel · q: sair"
	switch {
	case m.busy:
		help = "Esc/Ctrl+C: cancelar operação"
	case m.searchingTables:
		help = "Digite para buscar · Enter: confirmar · Esc: limpar · Backspace: apagar"
	case m.confirming:
		help = "s: excluir · n/Esc: cancelar · q: sair"
	case m.focus == 0:
		filter := "com checkpoint"
		if m.checkpointTablesOnly {
			filter = "todas as tabelas"
		}
		help = "↑/↓: navegar · Enter: selecionar · /: buscar · c: " + filter
		if m.tableSearch != "" {
			help += " · Esc: limpar busca"
		}
		help += " · Tab: painel · q: sair"
	case m.focus == 1 && m.hasTable && m.comp == nil:
		help = "↑/↓: navegar · Enter: selecionar"
		if m.source != nil && m.checkpointCursor > 0 && m.checkpointCursor <= len(m.checkpoints) && m.checkpoints[m.checkpointCursor-1].ID == m.source.ID {
			help = "↑/↓: navegar · origem indisponível como destino"
		}
		if m.source == nil {
			if m.checkpointCursor > 0 && m.checkpointCursor <= len(m.checkpoints) {
				help += " · d: excluir"
			}
		} else {
			help += " · Esc: voltar"
		}
		help += " · Tab: painel · q: sair"
	case m.focus == 1 && m.comp != nil:
		help = "Esc: voltar · Tab: painel · q: sair"
	case m.focus == 2 && m.comp != nil:
		help = "z: zoom · 1/2/3: filtros · ←/→: página · ↑/↓: rolar · Esc: fechar · Tab: painel · q: sair"
		if m.resultsZoom {
			help = "z: restaurar · 1/2/3: filtros · ←/→: página · ↑/↓: rolar · Esc: fechar · q: sair"
		}
	}
	status := m.message
	if m.tableSearch != "" || m.searchingTables {
		status = "Busca: /" + m.tableSearch
		if m.searchingTables {
			status += " · Enter: confirmar · Esc: limpar"
		}
	}
	if m.busy {
		status = "Operação em andamento; Esc cancela. " + status
	}
	if m.confirming {
		status = "Excluir checkpoint selecionado? (s/n)"
	}
	return ansi.Truncate("Fast BD Checkpoint — "+m.connection, m.width, "") + "\n" + body + "\n" + ansi.Truncate(help, m.width, "") + "\n" + ansi.Truncate(status, m.width, "")
}
func formatRow(r resultRow, kind int, key []string, cols []column) string {
	if kind == 0 && r.New != nil {
		return "+ " + *r.New
	}
	if kind == 1 && r.Old != nil {
		return "- " + *r.Old
	}
	if r.Old == nil || r.New == nil {
		return "(linha indisponível)"
	}
	var old, new map[string]json.RawMessage
	if json.Unmarshal([]byte(*r.Old), &old) != nil || json.Unmarshal([]byte(*r.New), &new) != nil {
		return *r.Old + " → " + *r.New
	}
	var lines []string
	for _, k := range key {
		lines = append(lines, fmt.Sprintf("%s=%s", k, old[k]))
	}
	names := make([]string, 0, len(old))
	for k := range old {
		names = append(names, k)
	}
	sort.Strings(names)
	changed := map[string]bool{}
	for i, col := range cols {
		if i < len(r.Changed) {
			changed[col.Name] = r.Changed[i]
		}
	}
	for _, k := range names {
		if changed[k] {
			lines = append(lines, fmt.Sprintf("%s: %s → %s", k, old[k], new[k]))
		}
	}
	return strings.Join(lines, "  ")
}
