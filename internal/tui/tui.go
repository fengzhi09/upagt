// Package tui implements the interactive selection interface.
package tui

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	"github.com/fengzhi09/upagt/internal/agent"
)

type keyMap struct {
	Up      key.Binding
	Down    key.Binding
	Toggle  key.Binding
	All     key.Binding
	Refresh key.Binding
	Confirm key.Binding
	Quit    key.Binding
}

var keys = keyMap{
	Up:      key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "上移")),
	Down:    key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "下移")),
	Toggle:  key.NewBinding(key.WithKeys("space"), key.WithHelp("空格", "勾选")),
	All:     key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "全选可升级")),
	Refresh: key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "重新查询")),
	Confirm: key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "开始升级")),
	Quit:    key.NewBinding(key.WithKeys("q", "ctrl+c"), key.WithHelp("q", "退出")),
}

type row struct {
	name     string
	desc     string
	cur      string
	latest   string
	state    agent.State
	selected bool
}

type probeMsg struct {
	name   string
	cur    string
	latest string
	state  agent.State
	err    error
}

type upgradeMsg struct {
	name string
	out  string
	err  error
}

// Model is the interface state.
type Model struct {
	agents  []agent.Agent
	opts    agent.Opts
	rows    []row
	cursor  int
	pending int
	running bool
	queue   []string
	log     []string
	spin    spinner.Model
}

// New builds a model for the given agents.
func New(agents []agent.Agent, opts agent.Opts) Model {
	rows := make([]row, 0, len(agents))
	for _, a := range agents {
		rows = append(rows, row{name: a.Name, desc: a.Desc, state: agent.StateUnknown})
	}
	return Model{
		agents:  agents,
		opts:    opts,
		rows:    rows,
		pending: len(agents),
		spin:    spinner.New(spinner.WithSpinner(spinner.Dot)),
	}
}

// Init starts the spinner and probes every agent concurrently.
func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.spin.Tick}
	for _, a := range m.agents {
		cmds = append(cmds, m.probe(a))
	}
	return tea.Batch(cmds...)
}

func (m Model) probe(a agent.Agent) tea.Cmd {
	return func() tea.Msg {
		cur, latest, st, err := agent.Evaluate(context.Background(), a, m.opts)
		return probeMsg{name: a.Name, cur: cur, latest: latest, state: st, err: err}
	}
}

func (m Model) upgrade(name string) tea.Cmd {
	return func() tea.Msg {
		a, ok := agent.Lookup(name)
		if !ok {
			return upgradeMsg{name: name, err: fmt.Errorf("未知 agent: %s", name)}
		}
		var buf bytes.Buffer
		o := m.opts
		o.Out = &buf
		err := a.UpgradeChecked(context.Background(), o)
		return upgradeMsg{name: name, out: buf.String(), err: err}
	}
}

func (m Model) refresh() tea.Cmd {
	cmds := make([]tea.Cmd, 0, len(m.agents))
	for _, a := range m.agents {
		cmds = append(cmds, m.probe(a))
	}
	return tea.Batch(cmds...)
}

// Update handles keys, probe results and upgrade results.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		if key.Matches(msg, keys.Quit) {
			return m, tea.Quit
		}
		if m.running {
			return m, nil
		}
		switch {
		case key.Matches(msg, keys.Up):
			if m.cursor > 0 {
				m.cursor--
			}
		case key.Matches(msg, keys.Down):
			if m.cursor < len(m.rows)-1 {
				m.cursor++
			}
		case key.Matches(msg, keys.Toggle):
			if len(m.rows) > 0 {
				m.rows[m.cursor].selected = !m.rows[m.cursor].selected
			}
		case key.Matches(msg, keys.All):
			m.toggleAll()
		case key.Matches(msg, keys.Refresh):
			m.pending = len(m.agents)
			return m, tea.Batch(m.spin.Tick, m.refresh())
		case key.Matches(msg, keys.Confirm):
			return m.start()
		}
	case probeMsg:
		for i := range m.rows {
			if m.rows[i].name == msg.name {
				m.rows[i].cur = msg.cur
				m.rows[i].latest = msg.latest
				m.rows[i].state = msg.state
			}
		}
		if m.pending > 0 {
			m.pending--
		}
	case upgradeMsg:
		act := m.actionFor(msg.name)
		line := fmt.Sprintf("✓ %s [%s] 完成", msg.name, act)
		if m.opts.DryRun {
			line = fmt.Sprintf("· %s [%s] 演练结束,未执行", msg.name, act)
		}
		if msg.err != nil {
			line = fmt.Sprintf("✗ %s [%s] 失败: %v", msg.name, act, msg.err)
		}
		m.log = append(m.log, line)
		if out := strings.TrimSpace(msg.out); out != "" {
			for _, l := range tail(strings.Split(out, "\n"), 6) {
				m.log = append(m.log, "    "+l)
			}
		}
		if len(m.queue) > 0 {
			next := m.queue[0]
			m.queue = m.queue[1:]
			return m, m.upgrade(next)
		}
		m.running = false
		m.pending = len(m.agents)
		for i := range m.rows {
			m.rows[i].selected = false
		}
		return m, tea.Batch(m.spin.Tick, m.refresh())
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *Model) toggleAll() {
	allSelected := true
	for _, r := range m.rows {
		if r.state == agent.StateUpgradable && !r.selected {
			allSelected = false
		}
	}
	for i := range m.rows {
		if m.rows[i].state == agent.StateUpgradable {
			m.rows[i].selected = !allSelected
		}
	}
}

func (m Model) start() (tea.Model, tea.Cmd) {
	var queue []string
	for _, r := range m.rows {
		if r.selected {
			queue = append(queue, r.name)
		}
	}
	if len(queue) == 0 {
		return m, nil
	}
	m.running = true
	m.log = nil
	m.queue = queue[1:]
	return m, m.upgrade(queue[0])
}

func (m Model) actionFor(name string) agent.Action {
	for _, r := range m.rows {
		if r.name == name {
			return agent.ActionFor(r.state)
		}
	}
	return agent.ActionUnknown
}

func tail(lines []string, n int) []string {
	if len(lines) <= n {
		return lines
	}
	return lines[len(lines)-n:]
}

// View renders the table, the progress log and the key help.
func (m Model) View() tea.View {
	var b strings.Builder
	b.WriteString("upagt — 选择要升级的 agent\n\n")
	fmt.Fprintf(&b, "    %-9s %-18s %-18s %s\n", "NAME", "当前版本", "最新版本", "状态")
	for i, r := range m.rows {
		mark := " "
		if r.selected {
			mark = "x"
		}
		cursor := "  "
		if i == m.cursor {
			cursor = "> "
		}
		cur, latest := r.cur, r.latest
		if cur == "" {
			cur = "-"
		}
		if latest == "" {
			latest = "-"
			if m.pending > 0 {
				latest = m.spin.View()
			}
		}
		fmt.Fprintf(&b, "%s[%s] %-9s %-18s %-18s %s\n", cursor, mark, r.name, cur, latest, r.state)
	}
	b.WriteString("\n")
	if m.running {
		b.WriteString("正在升级...\n")
	} else if len(m.log) > 0 {
		b.WriteString("结果:\n")
	}
	for _, line := range tail(m.log, 8) {
		b.WriteString(line + "\n")
	}
	b.WriteString("\n")
	b.WriteString("↑/↓ 移动   空格 勾选   a 全选可升级   r 重新查询   enter 开始升级   q 退出\n")
	return tea.NewView(b.String())
}
