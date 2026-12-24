// Package tui implements the interactive selection interface.
package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	"github.com/fengzhi09/upagt/internal/agent"
	"github.com/fengzhi09/upagt/internal/config"
	"github.com/fengzhi09/upagt/internal/setting"
)

const (
	defaultWidth  = 80
	defaultHeight = 24
	maxCurOut     = 5
	maxLogLines   = 8

	// Fixed viewport lines: title, blank, header, blank, bottom blank, key help.
	viewFixedLines = 6
	// Lines the progress area needs at least: main progress, sub progress,
	// result label, one result.
	viewMinUpgradeLines = 4
	// Lines the result area needs at least: label and one result.
	viewMinResultLines = 2
	// Version column width; desktop builds carry longer version strings.
	versionColWidth = 22
	// Fixed table widths: row prefix 6, name 16, status 8, three gap columns.
	rowPrefixWidth = 6
	nameColWidth   = 16
	statusColWidth = 8
	colGapWidth    = 3
	// Lower bound for the version column; a very narrow terminal stops
	// shrinking it.
	minVersionColWidth = 8
	// forceNotice is shown right below the banner when --force is on.
	forceNotice = "已启用 --force，跳过会话闸门"
)

// Banner is the first line upagt prints in every mode: the version and
// what upagt does.
func Banner(version string) string {
	return fmt.Sprintf("upagt %s · 查看并升级本机的 AI Agent CLI 与官方桌面版", version)
}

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
	// latestUnknown marks an agent whose newest version has no query
	// interface. The installed version is known, only the newest is not.
	latestUnknown bool
}

type probeMsg struct {
	name   string
	cur    string
	latest string
	state  agent.State
	err    error
}

type runState struct {
	ch  chan string
	err error
}

type outMsg struct {
	name string
	line string
	st   *runState
}

type upgradeMsg struct {
	name string
	err  error
}

type upgradeExecCmd struct {
	ctx    context.Context
	agent  agent.Agent
	opts   agent.Opts
	run    func(context.Context, agent.Agent, agent.Opts) error
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
}

var _ tea.ExecCommand = (*upgradeExecCmd)(nil)

func (c *upgradeExecCmd) SetStdin(r io.Reader)  { c.stdin = r }
func (c *upgradeExecCmd) SetStdout(w io.Writer) { c.stdout = w }
func (c *upgradeExecCmd) SetStderr(w io.Writer) { c.stderr = w }

func (c *upgradeExecCmd) Run() error {
	o := c.opts
	o.In = c.stdin
	o.Out = c.stdout
	if c.run != nil {
		return c.run(c.ctx, c.agent, o)
	}
	return c.agent.UpgradeVerified(c.ctx, o)
}

type lineWriter struct {
	mu     sync.Mutex
	ctx    context.Context
	ch     chan<- string
	buf    []byte
	lastCR bool
}

func newLineWriter(ctx context.Context, ch chan<- string) *lineWriter {
	return &lineWriter{ctx: ctx, ch: ch}
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	var lines []string
	for _, b := range p {
		if b == '\n' {
			if w.lastCR {
				w.lastCR = false
				continue
			}
			lines = append(lines, string(w.buf))
			w.buf = w.buf[:0]
			continue
		}
		if b == '\r' {
			w.lastCR = true
			lines = append(lines, string(w.buf))
			w.buf = w.buf[:0]
			continue
		}
		w.lastCR = false
		w.buf = append(w.buf, b)
	}
	w.mu.Unlock()

	for _, raw := range lines {
		w.emit(raw)
	}
	return len(p), nil
}

func (w *lineWriter) Flush() {
	w.mu.Lock()
	if len(w.buf) == 0 {
		w.mu.Unlock()
		return
	}
	raw := string(w.buf)
	w.buf = w.buf[:0]
	w.lastCR = false
	w.mu.Unlock()

	w.emit(raw)
}

func (w *lineWriter) emit(raw string) {
	line := strings.TrimSpace(sanitizeLine(raw))
	if line == "" {
		return
	}
	if w.ctx == nil {
		w.ch <- line
		return
	}
	select {
	case w.ch <- line:
	case <-w.ctx.Done():
	}
}

// Model is the interface state.
type Model struct {
	agents []agent.Agent
	opts   agent.Opts
	// banner is the title line of the interface.
	banner  string
	rows    []row
	cursor  int
	pending int
	width   int
	height  int

	running   bool
	queue     []string
	total     int
	done      int
	ok        int
	fail      int
	curName   string
	curAction agent.Action
	curOut    []string
	lastErr   error
	log       []string

	spin   spinner.Model
	cancel context.CancelFunc

	input     string
	inputOpen bool

	lookup            func(string) (agent.Agent, bool)
	runUpgrade        func(context.Context, agent.Agent, agent.Opts) error
	sudoNeedsPassword func() bool
	execFn            func(tea.ExecCommand, tea.ExecCallback) tea.Cmd
	runCommand        func([]string, io.Writer, io.Writer) setting.Result
	reloadAgents      func() ([]agent.Agent, error)
}

// New builds a model for the given agents. The banner is the title line
// of the interface.
func New(agents []agent.Agent, opts agent.Opts, banner string) Model {
	if banner == "" {
		banner = "upagt"
	}
	rows := make([]row, 0, len(agents))
	for _, a := range agents {
		rows = append(rows, row{name: a.Name, desc: a.Desc, state: agent.StateUnknown})
	}
	return Model{
		agents:            agents,
		opts:              opts,
		banner:            banner,
		rows:              rows,
		pending:           len(agents),
		width:             defaultWidth,
		height:            defaultHeight,
		spin:              spinner.New(spinner.WithSpinner(spinner.Dot)),
		lookup:            agent.Lookup,
		runUpgrade:        defaultUpgrade,
		sudoNeedsPassword: agent.SudoNeedsPassword,
		execFn:            tea.Exec,
		runCommand:        setting.Execute,
		reloadAgents:      reloadEnabledAgents,
	}
}

func defaultUpgrade(ctx context.Context, a agent.Agent, o agent.Opts) error {
	return a.UpgradeVerified(ctx, o)
}

func (m Model) lookupFn() func(string) (agent.Agent, bool) {
	if m.lookup != nil {
		return m.lookup
	}
	return agent.Lookup
}

// findAgent resolves an upgrade target from the table's current agents, so
// pure-config entries are found; names outside the table fall back to the
// built-in registry.
func (m Model) findAgent(name string) (agent.Agent, bool) {
	for _, a := range m.agents {
		if a.Name == name {
			return a, true
		}
	}
	return m.lookupFn()(name)
}

// rowSupported reports whether the manifest lets the agent run on the
// current platform. An agent the manifest does not know counts as
// supported, so an empty manifest never disables a row.
func (m Model) rowSupported(name string) bool {
	for _, a := range m.agents {
		if a.Name == name {
			return a.Supported(m.opts)
		}
	}
	a, ok := m.lookupFn()(name)
	if !ok {
		return true
	}
	return a.Supported(m.opts)
}

func (m Model) runUpgradeFn() func(context.Context, agent.Agent, agent.Opts) error {
	if m.runUpgrade != nil {
		return m.runUpgrade
	}
	return defaultUpgrade
}

func (m Model) sudoNeedsPasswordFn() func() bool {
	if m.sudoNeedsPassword != nil {
		return m.sudoNeedsPassword
	}
	return agent.SudoNeedsPassword
}

func (m Model) execCmdFn() func(tea.ExecCommand, tea.ExecCallback) tea.Cmd {
	if m.execFn != nil {
		return m.execFn
	}
	return tea.Exec
}

func reloadEnabledAgents() ([]agent.Agent, error) {
	reg, err := agent.LoadRegistry(config.Root())
	if err != nil {
		return nil, err
	}
	return reg.EnabledAgents(), nil
}

func (m Model) runCommandFn() func([]string, io.Writer, io.Writer) setting.Result {
	if m.runCommand != nil {
		return m.runCommand
	}
	return setting.Execute
}

func (m Model) reloadAgentsFn() func() ([]agent.Agent, error) {
	if m.reloadAgents != nil {
		return m.reloadAgents
	}
	return reloadEnabledAgents
}

func (m *Model) openCommandInput() {
	m.input = "/"
	m.inputOpen = true
}

func (m *Model) appendLogText(text string) {
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimRight(sanitizeLine(raw), " \t\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		m.log = append(m.log, line)
	}
}

func (m Model) executeSlashCommand(raw string) (tea.Model, tea.Cmd) {
	line := strings.TrimSpace(raw)
	line = strings.TrimPrefix(line, "/")
	line = strings.TrimSpace(line)
	if line == "" {
		return m, nil
	}
	fields := splitCommandLine(line)
	if len(fields) == 0 {
		return m, nil
	}
	if fields[0] != "setting" {
		m.appendLogText("未知命令: /" + fields[0])
		return m, nil
	}
	args := fields[1:]
	if len(args) == 0 {
		args = []string{"list"}
	}
	var buf bytes.Buffer
	res := m.runCommandFn()(args, &buf, &buf)
	m.appendLogText(buf.String())
	if res.ExitCode == 0 && strings.TrimSpace(buf.String()) == "" {
		m.appendLogText("✓ setting " + strings.Join(args, " ") + " 完成")
	}
	if res.ParseError {
		m.appendLogText(setting.UsageText())
	}
	if res.Changed && res.ExitCode == 0 {
		agents, err := m.reloadAgentsFn()()
		if err != nil {
			m.appendLogText("重新加载配置失败: " + err.Error())
			return m, nil
		}
		added := m.applyAgents(agents)
		if len(added) > 0 {
			cmds := make([]tea.Cmd, 0, len(added))
			for _, a := range added {
				cmds = append(cmds, m.probe(a))
			}
			return m, tea.Batch(cmds...)
		}
	}
	return m, nil
}

// applyAgents replaces the table with the reloaded enabled agents, keeping
// the probed state of rows that still exist.
func (m *Model) applyAgents(agents []agent.Agent) []agent.Agent {
	oldRows := make(map[string]row, len(m.rows))
	for _, r := range m.rows {
		oldRows[r.name] = r
	}
	rows := make([]row, 0, len(agents))
	added := make([]agent.Agent, 0)
	for _, a := range agents {
		if old, ok := oldRows[a.Name]; ok {
			old.desc = a.Desc
			rows = append(rows, old)
			continue
		}
		rows = append(rows, row{name: a.Name, desc: a.Desc, state: agent.StateUnknown})
		added = append(added, a)
	}
	m.agents = agents
	m.rows = rows
	m.pending = len(added)
	if m.cursor >= len(m.rows) {
		m.cursor = len(m.rows) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
	return added
}

// splitCommandLine splits the command input like a shell, honoring single
// and double quotes.
func splitCommandLine(s string) []string {
	var args []string
	var b strings.Builder
	var quote rune
	escaped := false
	flush := func() {
		if b.Len() > 0 {
			args = append(args, b.String())
			b.Reset()
		}
	}
	for _, r := range s {
		if escaped {
			b.WriteRune(r)
			escaped = false
			continue
		}
		if r == '\\' && quote != '\'' {
			escaped = true
			continue
		}
		if quote != 0 {
			if r == quote {
				quote = 0
				continue
			}
			b.WriteRune(r)
			continue
		}
		switch r {
		case '\'', '"':
			quote = r
		case ' ', '\t':
			flush()
		default:
			b.WriteRune(r)
		}
	}
	if escaped {
		b.WriteRune('\\')
	}
	flush()
	return args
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

func (m Model) needsInteractive(ctx context.Context, a agent.Agent, o agent.Opts) bool {
	if o.DryRun {
		return false
	}
	if a.Interactive != nil && a.Interactive(ctx, o) {
		return true
	}
	return m.sudoNeedsPasswordFn()()
}

func (m Model) launchUpgrade(name string) (Model, tea.Cmd) {
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	a, ok := m.findAgent(name)
	if !ok {
		return m, func() tea.Msg {
			return upgradeMsg{name: name, err: fmt.Errorf("未知 agent: %s", name)}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	if m.needsInteractive(ctx, a, m.opts) {
		execCmd := &upgradeExecCmd{
			ctx:   ctx,
			agent: a,
			opts:  m.opts,
			run:   m.runUpgradeFn(),
		}
		return m, m.execCmdFn()(execCmd, func(err error) tea.Msg {
			return upgradeMsg{name: name, err: err}
		})
	}
	return m, m.startStream(ctx, a, m.opts)
}

func (m Model) startStream(ctx context.Context, a agent.Agent, opts agent.Opts) tea.Cmd {
	run := m.runUpgradeFn()
	return func() tea.Msg {
		st := &runState{ch: make(chan string, 64)}
		go func() {
			lw := newLineWriter(ctx, st.ch)
			o := opts
			o.In = nil
			o.Out = lw
			err := run(ctx, a, o)
			lw.Flush()
			st.err = err
			close(st.ch)
		}()
		return readNext(a.Name, st)
	}
}

func readNext(name string, st *runState) tea.Msg {
	line, ok := <-st.ch
	if !ok {
		return upgradeMsg{name: name, err: st.err}
	}
	return outMsg{name: name, line: line, st: st}
}

func waitOutput(name string, st *runState) tea.Cmd {
	return func() tea.Msg {
		return readNext(name, st)
	}
}

func (m Model) refresh() tea.Cmd {
	cmds := make([]tea.Cmd, 0, len(m.agents))
	for _, a := range m.agents {
		cmds = append(cmds, m.probe(a))
	}
	return tea.Batch(cmds...)
}

// Update handles keys, window resizes, probe results, streaming output and upgrade results.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
	case tea.KeyPressMsg:
		if m.inputOpen {
			switch msg.Code {
			case tea.KeyEscape:
				m.inputOpen = false
				m.input = ""
				return m, nil
			case tea.KeyEnter:
				value := m.input
				m.inputOpen = false
				m.input = ""
				return m.executeSlashCommand(value)
			case tea.KeyBackspace, 8:
				if len(m.input) > 0 {
					_, size := utf8.DecodeLastRuneInString(m.input)
					m.input = m.input[:len(m.input)-size]
				}
				return m, nil
			}
			if msg.Text != "" {
				m.input += msg.Text
			} else if msg.Code >= 0x20 && msg.Code != 0x7f && msg.Code < 0x100 {
				m.input += string(msg.Code)
			}
			return m, nil
		}
		if key.Matches(msg, keys.Quit) {
			if m.cancel != nil {
				m.cancel()
				m.cancel = nil
			}
			return m, tea.Quit
		}
		if m.running {
			return m, nil
		}
		if msg.Text == "/" {
			m.openCommandInput()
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
			// A row the manifest rules out cannot be ticked, not even before
			// the probe returns.
			if len(m.rows) > 0 && m.rows[m.cursor].state != agent.StateUnsupported &&
				m.rowSupported(m.rows[m.cursor].name) {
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
				m.rows[i].latestUnknown = errors.Is(msg.err, agent.ErrLatestUnknown)
			}
		}
		if m.pending > 0 {
			m.pending--
		}
	case outMsg:
		if !m.running || (m.curName != "" && msg.name != m.curName) {
			return m, nil
		}
		if m.curName == "" {
			m.curName = msg.name
			m.curAction = m.actionFor(msg.name)
		}
		line := strings.TrimSpace(sanitizeLine(msg.line))
		if line != "" {
			m.curOut = append(m.curOut, line)
			if len(m.curOut) > maxCurOut {
				m.curOut = m.curOut[len(m.curOut)-maxCurOut:]
			}
		}
		if msg.st != nil {
			return m, waitOutput(msg.name, msg.st)
		}
		return m, nil
	case upgradeMsg:
		act := m.actionFor(msg.name)
		if msg.name == m.curName && m.curAction != agent.ActionUnknown {
			act = m.curAction
		}
		line := fmt.Sprintf("✓ %s [%s] 完成", msg.name, act)
		if m.opts.DryRun {
			line = fmt.Sprintf("· %s [%s] 演练结束,未执行", msg.name, act)
		}
		if msg.err != nil {
			line = fmt.Sprintf("✗ %s [%s] 失败: %s", msg.name, resultTag(msg.err, act), strings.TrimSpace(sanitizeLine(msg.err.Error())))
		}
		m.log = append(m.log, line)
		m.done++
		if msg.err != nil {
			m.fail++
		} else {
			m.ok++
		}
		m.lastErr = msg.err

		if len(m.queue) > 0 {
			next := m.queue[0]
			m.queue = m.queue[1:]
			m.curName = next
			m.curAction = m.actionFor(next)
			m.curOut = nil
			m.lastErr = nil
			return m.launchUpgrade(next)
		}
		m.running = false
		if m.cancel != nil {
			m.cancel()
			m.cancel = nil
		}
		if m.curName == "" {
			m.curName = msg.name
			m.curAction = act
		}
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

// upgradeCandidate reports whether the "a" key should tick this row: an
// agent with a known newer version, or an installed agent whose newest
// version has no query interface.
func (r row) upgradeCandidate() bool {
	if r.state == agent.StateUpgradable {
		return true
	}
	return r.state == agent.StateUnknown && r.latestUnknown && r.cur != ""
}

func (m *Model) toggleAll() {
	candidates, ticked := 0, 0
	for _, r := range m.rows {
		if !r.upgradeCandidate() {
			continue
		}
		candidates++
		if r.selected {
			ticked++
		}
	}
	allSelected := candidates > 0 && ticked == candidates
	for i := range m.rows {
		if !m.rows[i].upgradeCandidate() {
			continue
		}
		m.rows[i].selected = !allSelected
	}
}

func (m Model) start() (tea.Model, tea.Cmd) {
	var queue []string
	var skipped []string
	for i, r := range m.rows {
		if !r.selected {
			continue
		}
		if r.state == agent.StateUnsupported || !m.rowSupported(r.name) {
			// The row stays in the table but must not look ticked.
			m.rows[i].selected = false
			skipped = append(skipped, r.name)
			continue
		}
		queue = append(queue, r.name)
	}
	if len(queue) == 0 {
		if len(skipped) > 0 {
			m.log = skipNotes(skipped)
		}
		return m, nil
	}
	m.running = true
	m.total = len(queue)
	m.done = 0
	m.ok = 0
	m.fail = 0
	m.log = skipNotes(skipped)
	m.curOut = nil
	m.lastErr = nil
	m.queue = queue[1:]
	m.curName = queue[0]
	m.curAction = m.actionFor(queue[0])
	return m.launchUpgrade(queue[0])
}

// skipNotes renders the agents that were ticked but have no install channel
// on this platform.
func skipNotes(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	out := make([]string, 0, len(names))
	for _, n := range names {
		out = append(out, fmt.Sprintf("· %s 跳过:当前平台不支持", n))
	}
	return out
}

func (m Model) actionFor(name string) agent.Action {
	for _, r := range m.rows {
		if r.name == name {
			return agent.ActionFor(r.state)
		}
	}
	return agent.ActionUnknown
}

// resultTag is the tag of a failed row. An agent the session gate left
// running is tagged with what the gate did instead of with the action that
// never ran; it still counts as a failure, because ticking it is naming it.
func resultTag(err error, act agent.Action) string {
	switch {
	case errors.Is(err, agent.ErrSkipped):
		return "跳过"
	case errors.Is(err, agent.ErrAborted):
		return "中止"
	}
	return act.String()
}

func (m Model) resultMark(err error) string {
	if err != nil {
		return "✗"
	}
	if m.opts.DryRun {
		return "·"
	}
	return "✓"
}

func selectLogLines(logs []string, limit int) (shown []string, omitted int, showNotice bool) {
	if limit <= 0 || len(logs) == 0 {
		return nil, len(logs), false
	}
	if len(logs) <= limit {
		return logs, 0, false
	}
	keep := limit - 1
	showNotice = true
	if limit == 1 {
		keep = 1
		showNotice = false
	}
	picked := make([]bool, len(logs))
	count := 0
	for i, line := range logs {
		if count >= keep {
			break
		}
		if strings.HasPrefix(line, "✗ ") {
			picked[i] = true
			count++
		}
	}
	for i := len(logs) - 1; i >= 0 && count < keep; i-- {
		if !picked[i] {
			picked[i] = true
			count++
		}
	}
	shown = make([]string, 0, count)
	for i, line := range logs {
		if picked[i] {
			shown = append(shown, line)
		}
	}
	return shown, len(logs) - len(shown), showNotice
}

func runeWidth(r rune) int {
	if r >= 0x20 && r < 0x7f {
		return 1
	}
	switch {
	case r == 0x200B || r == 0x200C || r == 0x200D || r == 0x2060 || r == 0xFEFF,
		r >= 0x0300 && r <= 0x036F,
		r >= 0xFE00 && r <= 0xFE0F,
		unicode.Is(unicode.Mn, r),
		unicode.Is(unicode.Me, r):
		return 0
	case r >= 0x1100 && r <= 0x115F,
		r >= 0x231A && r <= 0x231B,
		r >= 0x2329 && r <= 0x232A,
		r >= 0x23E9 && r <= 0x23EC,
		r == 0x23F0 || r == 0x23F3,
		r >= 0x25FD && r <= 0x25FE,
		r >= 0x2614 && r <= 0x2615,
		r >= 0x2648 && r <= 0x2653,
		r == 0x267F || r == 0x2693 || r == 0x26A1,
		r >= 0x26AA && r <= 0x26AB,
		r >= 0x26BD && r <= 0x26BE,
		r >= 0x26C4 && r <= 0x26C5,
		r == 0x26CE || r == 0x26D4 || r == 0x26EA,
		r >= 0x26F2 && r <= 0x26F3,
		r == 0x26F5 || r == 0x26FA || r == 0x26FD,
		r == 0x2705,
		r >= 0x270A && r <= 0x270B,
		r == 0x2728 || r == 0x274C || r == 0x274E,
		r >= 0x2753 && r <= 0x2755,
		r == 0x2757,
		r >= 0x2795 && r <= 0x2797,
		r == 0x27B0 || r == 0x27BF,
		r >= 0x2B1B && r <= 0x2B1C,
		r == 0x2B50 || r == 0x2B55,
		r >= 0x2E80 && r <= 0xA4CF,
		r >= 0xAC00 && r <= 0xD7A3,
		r >= 0xF900 && r <= 0xFAFF,
		r >= 0xFE10 && r <= 0xFE19,
		r >= 0xFE30 && r <= 0xFE6F,
		r >= 0xFF00 && r <= 0xFF60,
		r >= 0xFFE0 && r <= 0xFFE6,
		r >= 0x1F000 && r <= 0x1FAFF,
		r >= 0x20000 && r <= 0x3FFFD:
		return 2
	default:
		return 1
	}
}

func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		w += runeWidth(r)
	}
	return w
}

func truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if displayWidth(s) <= width {
		return s
	}
	limit := width - 1
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := runeWidth(r)
		if w+rw > limit {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	b.WriteRune('…')
	return b.String()
}

func padCell(s string, width int) string {
	s = truncate(s, width)
	if pad := width - displayWidth(s); pad > 0 {
		return s + strings.Repeat(" ", pad)
	}
	return s
}

func sanitizeLine(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			i = skipEscape(s, i)
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r == '\t' || r == '\r' || r == '\n' {
			b.WriteByte(' ')
			continue
		}
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func skipEscape(s string, i int) int {
	n := len(s)
	if i+1 >= n {
		return n
	}
	switch s[i+1] {
	case '[':
		j := i + 2
		for j < n {
			if s[j] >= 0x40 && s[j] <= 0x7e {
				return j + 1
			}
			j++
		}
		return n
	case ']':
		j := i + 2
		for j < n {
			if s[j] == 0x07 {
				return j + 1
			}
			if s[j] == 0x1b && j+1 < n && s[j+1] == '\\' {
				return j + 2
			}
			j++
		}
		return n
	default:
		return i + 2
	}
}

// upgradeLines is the number of lines the progress area takes: main
// progress, sub progress, output lines and the summary line.
func (m Model) upgradeLines() int {
	n := 0
	if m.total > 0 {
		n++
	}
	if (m.running || m.total > 0) && m.curName != "" {
		n++
	}
	if m.running {
		n += len(m.curOut)
	} else if m.total > 0 {
		n++
	}
	return n
}

// resultReserveLines is the number of lines the result area reserves. The
// space is reserved as soon as the upgrade starts, so the first result has
// somewhere to go.
func (m Model) resultReserveLines() int {
	if m.running || m.total > 0 {
		return viewMinResultLines
	}
	return 0
}

// listWindow is the visible range of the list at the current terminal
// height, plus the number of rows hidden above and below it. A list that
// does not fit returns a slice around the cursor, which is always inside
// the window.
func (m Model) forceNoticeOn() bool {
	return m.opts.Force && !m.opts.DryRun
}

func (m Model) listWindow() (start, end, above, below int) {
	n := len(m.rows)
	if n == 0 {
		return 0, 0, 0, 0
	}
	if m.height <= 0 {
		return 0, n, 0, 0
	}
	// The progress area and the result area take rows too, so the list only
	// gets what is left, otherwise the key help line falls off the screen.
	fixed := viewFixedLines
	if m.forceNoticeOn() {
		fixed++
	}
	avail := m.height - fixed - m.upgradeLines() - m.resultReserveLines()
	if n <= avail {
		return 0, n, 0, 0
	}
	budget := m.height - fixed - viewMinUpgradeLines
	if avail < budget {
		budget = avail
	}
	if budget < 3 {
		budget = 3
	}
	show := budget - 2
	if show > n {
		show = n
	}
	start = m.cursor - (show-1)/2
	if start < 0 {
		start = 0
	}
	if start+show > n {
		start = n - show
	}
	end = start + show
	return start, end, start, n - end
}

// versionCols is the width of each version column at the current terminal
// width. The version columns shrink first, so the status column stays
// visible.
func (m Model) versionCols() int {
	width := m.width
	if width <= 0 {
		width = defaultWidth
	}
	cols := (width - rowPrefixWidth - nameColWidth - statusColWidth - colGapWidth) / 2
	if cols > versionColWidth {
		cols = versionColWidth
	}
	if cols < minVersionColWidth {
		cols = minVersionColWidth
	}
	return cols
}

// View renders the full-screen table, progress lines, results and key help.
func (m Model) View() tea.View {
	var lines []string
	add := func(s string) {
		lines = append(lines, truncate(sanitizeLine(s), m.width))
	}

	versionCols := m.versionCols()
	add(m.banner)
	if m.forceNoticeOn() {
		add(forceNotice)
	}
	add("")
	add(fmt.Sprintf("      %s %s %s %s",
		padCell("NAME", nameColWidth),
		padCell("当前版本", versionCols),
		padCell("最新版本", versionCols),
		"状态",
	))

	spin := strings.TrimSpace(m.spin.View())
	start, end, above, below := m.listWindow()
	if above > 0 {
		add(fmt.Sprintf("↑ 上面还有 %d 个", above))
	}
	for i := start; i < end; i++ {
		r := m.rows[i]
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
				latest = spin
			}
		}
		status := r.state.String()
		if r.latestUnknown {
			status = "最新未知"
		}
		add(fmt.Sprintf("%s[%s] %s %s %s %s",
			cursor, mark,
			padCell(r.name, nameColWidth),
			padCell(cur, versionCols),
			padCell(latest, versionCols),
			status,
		))
	}
	if below > 0 {
		add(fmt.Sprintf("↓ 下面还有 %d 个", below))
	}

	add("")
	if m.total > 0 {
		k := m.done + 1
		if k > m.total {
			k = m.total
		}
		add(fmt.Sprintf("主进度:第 %d/%d 个 · 成功 %d · 失败 %d", k, m.total, m.ok, m.fail))
	}
	if (m.running || m.total > 0) && m.curName != "" {
		prefix := spin
		if !m.running {
			prefix = m.resultMark(m.lastErr)
		}
		action := m.curAction.String()
		if !m.running {
			action = resultTag(m.lastErr, m.curAction)
		}
		sub := fmt.Sprintf("子进度:%s %s [%s]", prefix, m.curName, action)
		if len(m.curOut) > 0 {
			sub += " " + m.curOut[len(m.curOut)-1]
		}
		add(sub)
	}
	if m.running {
		for _, l := range m.curOut {
			add("  " + l)
		}
	} else if m.total > 0 {
		label := "完成"
		if m.opts.DryRun {
			label = "演练结束"
		}
		add(fmt.Sprintf("%s:成功 %d 个,失败 %d 个", label, m.ok, m.fail))
	}

	if len(m.log) > 0 {
		avail := maxLogLines
		if m.height > 0 {
			avail = m.height - len(lines) - 2
		}
		switch {
		case avail >= 2:
			add("结果:")
			shown, omitted, showNotice := selectLogLines(m.log, avail-1)
			for _, line := range shown {
				add(line)
			}
			if showNotice {
				add(fmt.Sprintf("… 另有 %d 条结果未显示", omitted))
			}
		case avail == 1:
			shown, _, _ := selectLogLines(m.log, 1)
			for _, line := range shown {
				add(line)
			}
		}
	}

	add("")
	if m.inputOpen {
		add("命令> " + m.input)
	} else {
		add("↑/↓ 移动   空格 勾选   a 全选可升级   r 重新查询   enter 开始升级   q 退出")
	}

	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	return v
}
