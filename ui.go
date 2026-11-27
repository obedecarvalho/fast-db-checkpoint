package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

type jobResult struct {
	action string
	value  any
	err    error
}
type startMsg struct{}
type model struct {
	db          *store
	connection  string
	screen      string
	cursor      int
	tables      []table
	checkpoints []checkpoint
	selected    table
	old         checkpoint
	target      int
	comp        *comparison
	page        int
	filters     [3]bool
	results     [3][]resultRow
	busy        bool
	cancel      context.CancelFunc
	message     string
	pending     string
	scroll      int
	height      int
	openTables  map[string]bool
	openAll     map[string]bool
}

type listEntry struct {
	kind, schema string
	index        int
}

func (m model) entries() []listEntry {
	var entries []listEntry
	if m.screen == "tables" {
		entries = append(entries, listEntry{kind: "all"})
		last := ""
		for i, t := range m.tables {
			if i == 0 || t.Schema != last {
				entries = append(entries, listEntry{kind: "schema", schema: t.Schema})
				last = t.Schema
			}
			if m.openTables[t.Schema] {
				entries = append(entries, listEntry{kind: "table", index: i})
			}
		}
	} else if m.screen == "checkpoints" {
		last := ""
		for i, c := range m.checkpoints {
			if m.pending == "all" {
				if i == 0 || c.Schema != last {
					entries = append(entries, listEntry{kind: "schema", schema: c.Schema})
					last = c.Schema
				}
				if !m.openAll[c.Schema] {
					continue
				}
			}
			entries = append(entries, listEntry{kind: "checkpoint", index: i})
		}
	}
	return entries
}

func (m *model) toggleSchema(schema string) {
	if m.screen == "tables" {
		if m.openTables == nil {
			m.openTables = make(map[string]bool)
		}
		m.openTables[schema] = !m.openTables[schema]
	} else {
		if m.openAll == nil {
			m.openAll = make(map[string]bool)
		}
		m.openAll[schema] = !m.openAll[schema]
	}
}

func newModel(db *store, connection string) model {
	return model{db: db, connection: connection, screen: "tables", filters: [3]bool{true, true, true}}
}
func (m model) Init() tea.Cmd { return func() tea.Msg { return startMsg{} } }
func (m *model) run(action string, f func(context.Context) (any, error)) tea.Cmd {
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.busy = true
	return func() tea.Msg { v, err := f(ctx); return jobResult{action, v, err} }
}
func (m *model) loadTables() tea.Cmd {
	return m.run("tables", func(ctx context.Context) (any, error) { return m.db.tables(ctx) })
}
func (m *model) loadCheckpoints(all bool) tea.Cmd {
	return m.run("checkpoints", func(ctx context.Context) (any, error) {
		if all {
			return m.db.checkpoints(ctx, nil)
		}
		return m.db.checkpoints(ctx, &m.selected)
	})
}
func (m *model) loadPage() tea.Cmd {
	return m.run("page", func(ctx context.Context) (any, error) {
		var r [3][]resultRow
		for i := 0; i < 3; i++ {
			if m.filters[i] {
				rows, err := m.comp.page(ctx, i, m.page*20)
				if err != nil {
					return nil, err
				}
				r[i] = rows
			}
		}
		return r, nil
	})
}
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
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
			if m.comp != nil && (v.action == "page") {
				m.comp.tx.Rollback(context.Background())
				m.comp = nil
				m.screen = "checkpoints"
			}
			return m, nil
		}
		m.message = ""
		switch v.action {
		case "tables":
			m.tables = v.value.([]table)
			m.screen = "tables"
			m.cursor = 0
		case "checkpoints":
			m.checkpoints = v.value.([]checkpoint)
			m.screen = "checkpoints"
			m.cursor = 0
		case "create", "delete":
			m.message = "Operação concluída."
			return m, m.loadCheckpoints(m.pending == "all")
		case "compare":
			m.comp = v.value.(*comparison)
			m.screen = "results"
			m.page = 0
			return m, m.loadPage()
		case "page":
			m.results = v.value.([3][]resultRow)
		}
	case tea.KeyMsg:
		if m.busy {
			if v.String() == "esc" || v.String() == "ctrl+c" {
				m.cancel()
				m.message = "Cancelando..."
			}
			return m, nil
		}
		if v.String() == "ctrl+c" || v.String() == "q" {
			if m.comp != nil {
				m.comp.tx.Rollback(context.Background())
			}
			return m, tea.Quit
		}
		if m.screen == "confirm" {
			if v.String() == "s" {
				c := m.old
				m.screen = "checkpoints"
				return m, m.run("delete", func(ctx context.Context) (any, error) { return nil, m.db.delete(ctx, c) })
			}
			if v.String() == "n" || v.String() == "esc" {
				m.screen = "checkpoints"
			}
			return m, nil
		}
		if v.String() == "esc" {
			switch m.screen {
			case "results":
				m.comp.tx.Rollback(context.Background())
				m.comp = nil
				m.screen = "checkpoints"
			case "target":
				m.screen = "checkpoints"
			case "checkpoints":
				return m, m.loadTables()
			case "tables":
				return m, tea.Quit
			}
			m.cursor = 0
			return m, nil
		}
		if m.screen == "results" {
			switch v.String() {
			case "up", "k":
				if m.scroll > 0 {
					m.scroll--
				}
			case "down", "j":
				m.scroll++
			case "1", "2", "3":
				i := int(v.String()[0] - '1')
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
				max := int64(0)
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
			return m, nil
		}
		length := 0
		entries := m.entries()
		switch m.screen {
		case "tables":
			length = len(entries)
		case "checkpoints":
			length = len(entries)
		case "target":
			length = len(m.checkpoints) + 1
		}
		switch v.String() {
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < length-1 {
				m.cursor++
			}
		case "enter":
			switch m.screen {
			case "tables":
				if m.cursor >= len(entries) {
					break
				}
				entry := entries[m.cursor]
				if entry.kind == "schema" {
					m.toggleSchema(entry.schema)
					break
				}
				if entry.kind == "all" {
					m.pending = "all"
					return m, m.loadCheckpoints(true)
				}
				if entry.kind == "table" {
					m.selected = m.tables[entry.index]
					m.pending = "table"
					return m, m.loadCheckpoints(false)
				}
			case "checkpoints":
				if m.cursor < len(entries) {
					entry := entries[m.cursor]
					if entry.kind == "schema" {
						m.toggleSchema(entry.schema)
						break
					}
					m.old = m.checkpoints[entry.index]
					m.screen = "target"
					m.cursor = 0
				}
			case "target":
				var b *checkpoint
				if m.cursor > 0 {
					candidate := m.checkpoints[m.cursor-1]
					if candidate.ID == m.old.ID {
						m.message = "Selecione outro checkpoint."
						return m, nil
					}
					b = &candidate
				}
				a := m.old
				return m, m.run("compare", func(ctx context.Context) (any, error) { return m.db.compare(ctx, a, b) })
			}
		case "c":
			if m.screen == "checkpoints" && m.pending == "table" {
				t := m.selected
				return m, m.run("create", func(ctx context.Context) (any, error) { return nil, m.db.create(ctx, t) })
			}
		case "d":
			if m.screen == "checkpoints" && m.cursor < len(entries) && entries[m.cursor].kind == "checkpoint" {
				m.old = m.checkpoints[entries[m.cursor].index]
				m.screen = "confirm"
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
func (m model) View() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Fast BD Checkpoint — %s\n\n", m.connection)
	if m.busy {
		fmt.Fprintf(&b, "Operação em andamento... Esc cancela. %s\n", m.message)
		return b.String()
	}
	if m.message != "" {
		fmt.Fprintf(&b, "%s\n\n", m.message)
	}
	switch m.screen {
	case "tables":
		fmt.Fprintln(&b, "Tabelas (Enter abre schema ou seleciona, q sai)")
		for i, entry := range m.entries() {
			switch entry.kind {
			case "all":
				fmt.Fprintln(&b, cursor(i, m.cursor)+"Todos os checkpoints (inclui origens removidas)")
			case "schema":
				fmt.Fprintf(&b, "%s%s %s\n", cursor(i, m.cursor), accordion(m.openTables[entry.schema]), entry.schema)
			case "table":
				fmt.Fprintln(&b, cursor(i, m.cursor)+"  "+m.tables[entry.index].Name)
			}
		}
	case "checkpoints":
		fmt.Fprintln(&b, "Checkpoints (Enter compara, c cria, d exclui, Esc volta)")
		if m.pending == "table" {
			fmt.Fprintf(&b, "Tabela: %s.%s\n", m.selected.Schema, m.selected.Name)
		}
		if len(m.checkpoints) == 0 {
			fmt.Fprintln(&b, "Nenhum checkpoint.")
		}
		for i, entry := range m.entries() {
			if entry.kind == "schema" {
				fmt.Fprintf(&b, "%s%s %s\n", cursor(i, m.cursor), accordion(m.openAll[entry.schema]), entry.schema)
				continue
			}
			c := m.checkpoints[entry.index]
			name := c.Schema + "." + c.Table
			if m.pending == "all" {
				name = "  " + c.Table
			}
			fmt.Fprintf(&b, "%s%s  %s  %s\n", cursor(i, m.cursor), name, c.Created.Local().Format("2006-01-02 15:04:05"), c.ID)
		}
	case "target":
		fmt.Fprintf(&b, "Comparar %s com (Enter seleciona, Esc volta):\n", m.old.ID)
		fmt.Fprintln(&b, cursor(0, m.cursor)+"Estado atual")
		for i, c := range m.checkpoints {
			fmt.Fprintf(&b, "%s%s.%s  %s  %s\n", cursor(i+1, m.cursor), c.Schema, c.Table, c.Created.Local().Format("2006-01-02 15:04:05"), c.ID)
		}
	case "confirm":
		fmt.Fprintf(&b, "Excluir checkpoint %s de %s.%s? (s/n)\n", m.old.ID, m.old.Schema, m.old.Table)
	case "results":
		fmt.Fprintln(&b, "Comparação: origem → destino. Sessão de leitura aberta até sair.")
		fmt.Fprintln(&b, "1/2/3 categorias; ←/→ página; ↑/↓ rolam; Esc volta")
		labels := []string{"Criações", "Exclusões", "Atualizações"}
		for i, label := range labels {
			mark := " "
			if m.filters[i] {
				mark = "x"
			}
			fmt.Fprintf(&b, "[%s] %d %s: %d   ", mark, i+1, label, m.comp.counts[i])
		}
		fmt.Fprintf(&b, "\nPágina %d (20 por categoria)\n", m.page+1)
		for i, label := range labels {
			if !m.filters[i] {
				continue
			}
			fmt.Fprintf(&b, "\n%s:\n", label)
			for _, r := range m.results[i] {
				fmt.Fprintln(&b, formatRow(r, i, m.comp.key, m.comp.cols))
			}
		}
	}
	view := b.String()
	if (m.screen == "tables" || m.screen == "checkpoints" || m.screen == "target") && m.height > 5 {
		lines := strings.Split(view, "\n")
		header := 3
		if m.message != "" {
			header += 2
		}
		if m.screen == "checkpoints" && m.pending == "table" {
			header++
		}
		if len(lines) > header && len(lines) > m.height {
			body := lines[header:]
			available := m.height - header - 1
			selectedLine := 0
			for i, line := range body {
				if strings.HasPrefix(line, "> ") {
					selectedLine = i
					break
				}
			}
			start := selectedLine - available + 1
			if start < 0 {
				start = 0
			}
			if start > len(body)-1 {
				start = len(body) - 1
			}
			end := start + available
			if end > len(body) {
				end = len(body)
			}
			return strings.Join(append(lines[:header], body[start:end]...), "\n")
		}
	}
	if m.screen == "results" && m.height > 0 {
		lines := strings.Split(view, "\n")
		if len(lines) > 4 {
			header := lines[:4]
			body := lines[4:]
			start := m.scroll
			if start > len(body)-1 {
				start = len(body) - 1
			}
			available := m.height - len(header) - 1
			if available < 1 {
				available = 1
			}
			end := start + available
			if end > len(body) {
				end = len(body)
			}
			return strings.Join(append(header, body[start:end]...), "\n")
		}
	}
	return view
}
func accordion(open bool) string {
	if open {
		return "▼"
	}
	return "▶"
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
