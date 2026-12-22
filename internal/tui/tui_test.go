package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/fengzhi09/upagt/internal/agent"
	"github.com/fengzhi09/upagt/internal/manifest"
)

func testModel() Model {
	m := New(nil, agent.Opts{Out: io.Discard}, Banner("0.1.6"))
	m.rows = []row{
		{name: "alpha", state: agent.StateUpgradable},
		{name: "beta", state: agent.StateUpToDate},
		{name: "gamma", state: agent.StateUpgradable},
	}
	m.pending = 0
	return m
}

func space() tea.KeyPressMsg { return tea.KeyPressMsg(tea.Key{Code: tea.KeySpace}) }
func enter() tea.KeyPressMsg { return tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}) }
func letter(r rune) tea.KeyPressMsg {
	return tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)})
}

func fakeLookup(agents ...agent.Agent) func(string) (agent.Agent, bool) {
	byName := make(map[string]agent.Agent, len(agents))
	for _, a := range agents {
		byName[a.Name] = a
	}
	return func(name string) (agent.Agent, bool) {
		a, ok := byName[name]
		return a, ok
	}
}

func viewLines(m Model) []string {
	return strings.Split(m.View().Content, "\n")
}

func findLine(lines []string, prefix string) (string, bool) {
	for _, l := range lines {
		if strings.HasPrefix(l, prefix) {
			return l, true
		}
	}
	return "", false
}

func TestSpaceTogglesSelection(t *testing.T) {
	m := testModel()
	next, _ := m.Update(space())
	got := next.(Model)
	if !got.rows[0].selected {
		t.Fatal("空格应勾选当前行")
	}
	again, _ := got.Update(space())
	if again.(Model).rows[0].selected {
		t.Fatal("再按空格应取消勾选")
	}
}

func TestSpaceOnlyAffectsCursorRow(t *testing.T) {
	m := testModel()
	m.cursor = 2
	next, _ := m.Update(space())
	got := next.(Model)
	if got.rows[0].selected || got.rows[1].selected || !got.rows[2].selected {
		t.Fatalf("只应勾选光标所在行,实际 %v %v %v", got.rows[0].selected, got.rows[1].selected, got.rows[2].selected)
	}
}

func TestAllSelectsOnlyUpgradable(t *testing.T) {
	m := testModel()
	next, _ := m.Update(letter('a'))
	got := next.(Model)
	if !got.rows[0].selected || !got.rows[2].selected {
		t.Fatal("a 应勾选全部可升级的行")
	}
	if got.rows[1].selected {
		t.Fatal("a 不应勾选已是最新或未安装的行")
	}
	off, _ := got.Update(letter('a'))
	if off.(Model).rows[0].selected {
		t.Fatal("再按 a 应取消全选")
	}
}

func TestEnterWithoutSelectionDoesNothing(t *testing.T) {
	m := testModel()
	next, cmd := m.Update(enter())
	if next.(Model).running {
		t.Fatal("没有勾选时 enter 不应开始升级")
	}
	if cmd != nil {
		t.Fatal("没有勾选时不应返回命令")
	}
}

func TestEnterWithSelectionStartsUpgrade(t *testing.T) {
	m := testModel()
	sel, _ := m.Update(space())
	next, cmd := sel.(Model).Update(enter())
	got := next.(Model)
	if !got.running {
		t.Fatal("有勾选时 enter 应开始升级")
	}
	if cmd == nil {
		t.Fatal("有勾选时应返回升级命令")
	}
	if len(got.queue) != 0 {
		t.Fatalf("只勾选一行时队列应为空,实际 %v", got.queue)
	}
}

func TestCursorMoves(t *testing.T) {
	m := testModel()
	down, _ := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	if down.(Model).cursor != 1 {
		t.Fatal("↓ 应下移一行")
	}
	up, _ := down.(Model).Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyUp}))
	if up.(Model).cursor != 0 {
		t.Fatal("↑ 应上移一行")
	}
	top, _ := up.(Model).Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyUp}))
	if top.(Model).cursor != 0 {
		t.Fatal("在首行按 ↑ 不应越界")
	}
}

func TestProbeMsgUpdatesRow(t *testing.T) {
	m := testModel()
	next, _ := m.Update(probeMsg{name: "beta", cur: "1.0.0", latest: "1.1.0", state: agent.StateUpgradable})
	got := next.(Model)
	if got.rows[1].cur != "1.0.0" || got.rows[1].latest != "1.1.0" || got.rows[1].state != agent.StateUpgradable {
		t.Fatalf("探测结果应写入对应行,实际 %+v", got.rows[1])
	}
}

func TestUpgradeMsgLogsActionTag(t *testing.T) {
	cases := []struct {
		name   string
		rows   []row
		dryRun bool
		msg    upgradeMsg
		want   string
	}{
		{
			name: "upgradable done",
			rows: []row{{name: "alpha", state: agent.StateUpgradable, selected: true}},
			msg:  upgradeMsg{name: "alpha"},
			want: "✓ alpha [更新] 完成",
		},
		{
			name: "not installed done",
			rows: []row{{name: "beta", state: agent.StateNotInstalled, selected: true}},
			msg:  upgradeMsg{name: "beta"},
			want: "✓ beta [新装] 完成",
		},
		{
			name:   "not installed dry run",
			rows:   []row{{name: "beta", state: agent.StateNotInstalled, selected: true}},
			dryRun: true,
			msg:    upgradeMsg{name: "beta"},
			want:   "· beta [新装] 演练结束,未执行",
		},
		{
			name: "unsupported failed",
			rows: []row{{name: "gamma", state: agent.StateUnsupported, selected: true}},
			msg:  upgradeMsg{name: "gamma", err: errors.New("不支持当前平台")},
			want: "✗ gamma [不支持] 失败: 不支持当前平台",
		},
		{
			name: "missing row falls back to unknown",
			rows: []row{{name: "alpha", state: agent.StateUpgradable}},
			msg:  upgradeMsg{name: "ghost"},
			want: "✓ ghost [未知] 完成",
		},
		{
			// The tag says what the gate did instead of the action that
			// never ran. Ticking the row is naming the agent, so the stop
			// still counts as a failure.
			name: "gate skip is tagged and counts as a failure",
			rows: []row{{name: "delta", state: agent.StateUpgradable, selected: true}},
			msg:  upgradeMsg{name: "delta", err: fmt.Errorf("%w delta:没有可干预的会话入口", agent.ErrSkipped)},
			want: "✗ delta [跳过] 失败: 跳过 delta:没有可干预的会话入口",
		},
		{
			name: "gate abort is tagged and counts as a failure",
			rows: []row{{name: "epsilon", state: agent.StateUpToDate, selected: true}},
			msg:  upgradeMsg{name: "epsilon", err: fmt.Errorf("%w epsilon:查不了运行中的会话,未终止进程", agent.ErrAborted)},
			want: "✗ epsilon [中止] 失败: 中止 epsilon:查不了运行中的会话,未终止进程",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := New(nil, agent.Opts{Out: io.Discard, DryRun: c.dryRun}, Banner("0.1.6"))
			m.rows = c.rows
			m.pending = 0
			m.running = true
			next, _ := m.Update(c.msg)
			got := next.(Model)
			if len(got.log) == 0 || got.log[0] != c.want {
				t.Fatalf("m.log = %v, want first line %q", got.log, c.want)
			}
			wantFail := 0
			if c.msg.err != nil {
				wantFail = 1
			}
			if got.fail != wantFail || got.ok != 1-wantFail {
				t.Fatalf("计数应为成功 %d 失败 %d,实际成功 %d 失败 %d", 1-wantFail, wantFail, got.ok, got.fail)
			}
		})
	}
}

func TestViewAltScreenAndWindowSize(t *testing.T) {
	m := testModel()
	if m.width != 80 || m.height != 24 {
		t.Fatalf("初始尺寸应为 80x24,实际 %dx%d", m.width, m.height)
	}
	v := m.View()
	if !v.AltScreen {
		t.Fatal("View 应设置 AltScreen = true")
	}
	if strings.Contains(v.Content, "\x1b") {
		t.Fatalf("View 内容不应含 ANSI 转义:\n%q", v.Content)
	}

	next, _ := m.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
	got := next.(Model)
	if got.width != 60 || got.height != 30 {
		t.Fatalf("WindowSizeMsg 应覆盖尺寸为 60x30,实际 %dx%d", got.width, got.height)
	}
}

// The title line is the banner: the version and what upagt does. It has
// to stay one line, so the height budget of the interface does not change.
func TestViewTitleIsTheBanner(t *testing.T) {
	m := New(nil, agent.Opts{Out: io.Discard}, Banner("0.1.6"))
	lines := viewLines(m)
	if len(lines) == 0 {
		t.Fatal("视图不应为空")
	}
	title := lines[0]
	if !strings.Contains(title, "0.1.6") {
		t.Fatalf("标题行应当含版本号,实际 %q", title)
	}
	if !strings.Contains(title, "查看并升级本机的 AI Agent CLI 与官方桌面版") {
		t.Fatalf("标题行应当含功能说明,实际 %q", title)
	}
	short := viewLines(New(nil, agent.Opts{Out: io.Discard}, "upagt"))
	if len(lines) != len(short) {
		t.Fatalf("横幅占的行数应当与短标题相同,实际 %d 与 %d", len(lines), len(short))
	}
}

func TestDisplayWidthAndTruncate(t *testing.T) {
	widthCases := []struct {
		s    string
		want int
	}{
		{"", 0},
		{"hello", 5},
		{"中文", 4},
		{"a中b文", 6},
		{"主进度:第 1/3 个", 16},
		{"，：", 4},
		{"한글", 4},
		{"\U00020000", 2},
		{"…", 1},
	}
	for _, c := range widthCases {
		if got := displayWidth(c.s); got != c.want {
			t.Errorf("displayWidth(%q) = %d, want %d", c.s, got, c.want)
		}
	}

	truncCases := []struct {
		name  string
		s     string
		width int
		want  string
	}{
		{"zero width", "hello", 0, ""},
		{"negative width", "中文", -3, ""},
		{"ascii fits", "hello", 5, "hello"},
		{"ascii truncated", "abcdef", 4, "abc…"},
		{"ascii width 1", "abcdef", 1, "…"},
		{"cjk fits", "中文", 4, "中文"},
		{"cjk exact boundary", "中文测试", 5, "中文…"},
		{"cjk odd boundary leaves room", "中文测试", 4, "中…"},
		{"cjk width 2", "中文", 2, "…"},
		{"cjk width 1", "中", 1, "…"},
		{"mixed exact", "a中b文c", 5, "a中b…"},
		{"mixed avoids overflow on wide rune", "a中b文c", 6, "a中b…"},
	}
	for _, c := range truncCases {
		t.Run(c.name, func(t *testing.T) {
			got := truncate(c.s, c.width)
			if got != c.want {
				t.Fatalf("truncate(%q, %d) = %q, want %q", c.s, c.width, got, c.want)
			}
			if c.width >= 0 && displayWidth(got) > c.width {
				t.Fatalf("displayWidth(%q) = %d > %d", got, displayWidth(got), c.width)
			}
		})
	}
}

func TestMainProgressAndSummary(t *testing.T) {
	newThree := func(dryRun bool) Model {
		m := New(nil, agent.Opts{Out: io.Discard, DryRun: dryRun}, Banner("0.1.6"))
		m.rows = []row{
			{name: "alpha", state: agent.StateUpgradable, selected: true},
			{name: "beta", state: agent.StateNotInstalled, selected: true},
			{name: "gamma", state: agent.StateUpgradable, selected: true},
		}
		m.pending = 0
		m.lookup = fakeLookup(
			agent.Agent{Name: "alpha"},
			agent.Agent{Name: "beta"},
			agent.Agent{Name: "gamma"},
		)
		m.runUpgrade = func(context.Context, agent.Agent, agent.Opts) error { return nil }
		m.sudoNeedsPassword = func() bool { return false }
		return m
	}

	t.Run("normal run progress summary and reset on restart", func(t *testing.T) {
		m := newThree(false)
		before := m.View().Content
		if strings.Contains(before, "主进度:") || strings.Contains(before, "子进度:") || strings.Contains(before, "完成:") {
			t.Fatalf("未开始升级时不应显示主进度/子进度/汇总:\n%s", before)
		}

		next, _ := m.Update(enter())
		m = next.(Model)
		if got, ok := findLine(viewLines(m), "主进度:"); !ok || got != "主进度:第 1/3 个 · 成功 0 · 失败 0" {
			t.Fatalf("第 1 个开始时主进度 = %q (ok=%v)", got, ok)
		}

		next, _ = m.Update(upgradeMsg{name: "alpha"})
		m = next.(Model)
		if got, ok := findLine(viewLines(m), "主进度:"); !ok || got != "主进度:第 2/3 个 · 成功 1 · 失败 0" {
			t.Fatalf("第 1 个完成后主进度 = %q (ok=%v)", got, ok)
		}

		next, _ = m.Update(upgradeMsg{name: "beta", err: errors.New("boom")})
		m = next.(Model)
		if got, ok := findLine(viewLines(m), "主进度:"); !ok || got != "主进度:第 3/3 个 · 成功 1 · 失败 1" {
			t.Fatalf("第 2 个失败后主进度 = %q (ok=%v)", got, ok)
		}

		next, _ = m.Update(upgradeMsg{name: "gamma"})
		m = next.(Model)
		if m.running {
			t.Fatal("3 个都完成后 running 应为 false")
		}
		lines := viewLines(m)
		gotProg, ok := findLine(lines, "主进度:")
		if !ok || !strings.Contains(gotProg, "第 3/3 个 · 成功 2 · 失败 1") {
			t.Fatalf("完成时主进度行 = %q, 应包含 %q", gotProg, "第 3/3 个 · 成功 2 · 失败 1")
		}
		gotSum, ok := findLine(lines, "完成:")
		if !ok || gotSum != "完成:成功 2 个,失败 1 个" {
			t.Fatalf("汇总行 = %q, 应为 %q", gotSum, "完成:成功 2 个,失败 1 个")
		}
		if len(m.log) != 3 {
			t.Fatalf("应保留 3 条结果行,实际 %v", m.log)
		}

		m.rows[0].selected = true
		restarted, _ := m.Update(enter())
		m = restarted.(Model)
		if len(m.log) != 0 {
			t.Fatalf("再次开始升级应清空结果,实际 %v", m.log)
		}
		if strings.Contains(m.View().Content, "完成:") {
			t.Fatalf("再次开始升级时不应再显示旧汇总:\n%s", m.View().Content)
		}
		if got, _ := findLine(viewLines(m), "主进度:"); got != "主进度:第 1/1 个 · 成功 0 · 失败 0" {
			t.Fatalf("重新开始后主进度 = %q", got)
		}
	})

	t.Run("dry run summary label", func(t *testing.T) {
		m := newThree(true)
		next, _ := m.Update(enter())
		m = next.(Model)
		next, _ = m.Update(upgradeMsg{name: "alpha"})
		next, _ = next.(Model).Update(upgradeMsg{name: "beta", err: errors.New("bad")})
		next, _ = next.(Model).Update(upgradeMsg{name: "gamma"})
		m = next.(Model)

		gotSum, ok := findLine(viewLines(m), "演练结束:")
		if !ok || gotSum != "演练结束:成功 2 个,失败 1 个" {
			t.Fatalf("演练模式汇总行 = %q, 应为 %q", gotSum, "演练结束:成功 2 个,失败 1 个")
		}
	})
}

func TestSubProgressAndOutputBuffer(t *testing.T) {
	m := testModel()
	m.lookup = fakeLookup(agent.Agent{Name: "alpha"})
	m.runUpgrade = func(context.Context, agent.Agent, agent.Opts) error { return nil }
	m.sudoNeedsPassword = func() bool { return false }
	m.rows[0].selected = true

	next, _ := m.Update(enter())
	m = next.(Model)

	sub0, ok := findLine(viewLines(m), "子进度:")
	if !ok {
		t.Fatalf("升级进行中应显示子进度行:\n%s", m.View().Content)
	}
	if !strings.Contains(sub0, "alpha [更新]") {
		t.Fatalf("初始子进度应含名字与动作,实际 %q", sub0)
	}
	if strings.HasSuffix(sub0, " ") {
		t.Fatalf("没有输出时子进度不应有多余尾随空格: %q", sub0)
	}

	next, _ = m.Update(outMsg{name: "alpha", line: "downloading package..."})
	m = next.(Model)
	sub1, _ := findLine(viewLines(m), "子进度:")
	if !strings.Contains(sub1, "downloading package...") {
		t.Fatalf("收到 outMsg 后子进度应包含该行,实际 %q", sub1)
	}

	for i := 1; i <= 7; i++ {
		next, _ = m.Update(outMsg{name: "alpha", line: fmt.Sprintf("step-%d", i)})
		m = next.(Model)
	}
	if len(m.curOut) != 5 {
		t.Fatalf("输出缓冲应只保留最后 5 行,实际 %d 行: %v", len(m.curOut), m.curOut)
	}
	wantBuf := []string{"step-3", "step-4", "step-5", "step-6", "step-7"}
	for i, w := range wantBuf {
		if m.curOut[i] != w {
			t.Fatalf("m.curOut = %v, want %v", m.curOut, wantBuf)
		}
	}
	view := m.View().Content
	if strings.Contains(view, "step-1") || strings.Contains(view, "step-2") {
		t.Fatalf("旧输出不应留在视图里:\n%s", view)
	}
	subLast, _ := findLine(viewLines(m), "子进度:")
	if !strings.HasSuffix(subLast, "step-7") {
		t.Fatalf("子进度应显示最后一行 step-7,实际 %q", subLast)
	}
}

func TestSubProgressShowsResultTagWhenNotRunning(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"gate skip", fmt.Errorf("%w alpha:没有可干预的会话入口", agent.ErrSkipped), "子进度:✗ alpha [跳过]"},
		{"gate abort", fmt.Errorf("%w alpha:查不了运行中的会话,未终止进程", agent.ErrAborted), "子进度:✗ alpha [中止]"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := testModel()
			m.lookup = fakeLookup(agent.Agent{Name: "alpha"})
			m.runUpgrade = func(context.Context, agent.Agent, agent.Opts) error { return nil }
			m.sudoNeedsPassword = func() bool { return false }
			m.rows[0].selected = true

			next, _ := m.Update(enter())
			m = next.(Model)
			runningSub, ok := findLine(viewLines(m), "子进度:")
			if !ok || !strings.Contains(runningSub, "alpha [更新]") {
				t.Fatalf("运行中子进度应显示动作,实际 %q", runningSub)
			}

			next, _ = m.Update(upgradeMsg{name: "alpha", err: c.err})
			m = next.(Model)
			doneSub, ok := findLine(viewLines(m), "子进度:")
			if !ok || !strings.HasPrefix(doneSub, c.want) {
				t.Fatalf("停下后子进度应以 %q 开头,实际 %q", c.want, doneSub)
			}
		})
	}
}

func TestStreamingPipelineDeliversAllLinesWithoutInput(t *testing.T) {
	wantErr := errors.New("verify mismatch")
	var gotIn io.Reader = bytes.NewBufferString("sentinel")

	m := New(nil, agent.Opts{In: strings.NewReader("must-not-pass"), Out: io.Discard}, Banner("0.1.6"))
	m.rows = []row{{name: "alpha", state: agent.StateUpgradable, selected: true}}
	m.pending = 0
	m.lookup = fakeLookup(agent.Agent{Name: "alpha"})
	m.sudoNeedsPassword = func() bool { return false }
	m.runUpgrade = func(_ context.Context, _ agent.Agent, o agent.Opts) error {
		gotIn = o.In
		fmt.Fprint(o.Out, "first line\n\x1b[32msecond line\x1b[0m\r\nprogress 50%\rprogress 100%\nfinal-without-newline")
		return wantErr
	}

	next, cmd := m.Update(enter())
	m = next.(Model)

	var seen []string
	var finalMsg upgradeMsg
	gotFinal := false
	for cmd != nil {
		msg := cmd()
		switch msg := msg.(type) {
		case outMsg:
			seen = append(seen, msg.line)
			next, cmd = m.Update(msg)
			m = next.(Model)
		case upgradeMsg:
			finalMsg = msg
			gotFinal = true
			next, _ = m.Update(msg)
			m = next.(Model)
			cmd = nil
		default:
			t.Fatalf("意外消息类型 %T: %+v", msg, msg)
		}
	}

	if gotIn != nil {
		t.Fatalf("流式路径必须把 opts.In 置为 nil,实际 %T", gotIn)
	}
	wantLines := []string{"first line", "second line", "progress 50%", "progress 100%", "final-without-newline"}
	if strings.Join(seen, "|") != strings.Join(wantLines, "|") {
		t.Fatalf("流式行 = %v, want %v", seen, wantLines)
	}
	if !gotFinal || !errors.Is(finalMsg.err, wantErr) {
		t.Fatalf("最终 upgradeMsg = %+v (gotFinal=%v), want err %v", finalMsg, gotFinal, wantErr)
	}
}

func TestViewTruncatesEveryLineAndAlignsColumns(t *testing.T) {
	m := testModel()
	m.rows[0].cur = "2.1.301"
	m.rows[0].latest = "2.1.346"
	m.rows[1].cur = "0.177.0"
	m.rows[1].latest = "0.177.0"
	m.rows[2].cur = "4.2.0-11320"
	m.rows[2].latest = "4.2.0"
	m.running = true
	m.total = 3
	m.done = 1
	m.ok = 1
	m.curName = "alpha"
	m.curAction = agent.ActionUpdate
	m.curOut = []string{
		"超长输出测试：" + strings.Repeat("中文ABC123", 30),
		strings.Repeat("x", 200),
	}
	m.log = []string{
		"✗ beta [更新] 失败: " + strings.Repeat("错误信息abc", 20),
	}

	for _, w := range []int{30, 40, 60, 80, 120} {
		next, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: 30})
		got := next.(Model)
		v := got.View()
		if strings.Contains(v.Content, "\x1b") {
			t.Fatalf("width=%d: View 不应含 ANSI 转义", w)
		}
		for idx, line := range strings.Split(v.Content, "\n") {
			if dw := displayWidth(line); dw > w {
				t.Fatalf("width=%d: 第 %d 行宽度 %d 超限: %q", w, idx, dw, line)
			}
		}
	}

	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	lines := viewLines(next.(Model))
	header := lines[2]
	row0 := lines[3]
	colOffset := func(line, token string) int {
		idx := strings.Index(line, token)
		if idx < 0 {
			t.Fatalf("行 %q 中找不到 %q", line, token)
		}
		return displayWidth(line[:idx])
	}
	pairs := [][2]string{
		{"NAME", "alpha"},
		{"当前版本", "2.1.301"},
		{"最新版本", "2.1.346"},
		{"状态", "可升级"},
	}
	for _, p := range pairs {
		if h, r := colOffset(header, p[0]), colOffset(row0, p[1]); h != r {
			t.Fatalf("列 %s/%s 未对齐: 表头列=%d, 数据行=%d\nheader=%q\nrow0  =%q", p[0], p[1], h, r, header, row0)
		}
	}
	// Version column width 22: the current version column starts at 23, the latest at 46.
	if got := colOffset(header, "当前版本"); got != 23 {
		t.Fatalf("当前版本列起点 = %d,应为 23\nheader=%q", got, header)
	}
	if got := colOffset(header, "最新版本") - colOffset(header, "当前版本"); got != versionColWidth+1 {
		t.Fatalf("版本列宽 = %d,应为 %d\nheader=%q", got, versionColWidth, header)
	}
}

func TestInteractiveRouting(t *testing.T) {
	t.Run("interactive true uses tea.Exec and passes terminal stdio", func(t *testing.T) {
		var ranIn io.Reader
		var ranOut io.Writer
		wantErr := errors.New("exec boom")

		m := New(nil, agent.Opts{Out: io.Discard}, Banner("0.1.6"))
		m.rows = []row{{name: "mcode", state: agent.StateUpgradable, selected: true}}
		m.pending = 0
		m.sudoNeedsPassword = func() bool { return false }
		m.lookup = fakeLookup(agent.Agent{
			Name:        "mcode",
			Interactive: func(context.Context, agent.Opts) bool { return true },
		})
		m.runUpgrade = func(_ context.Context, _ agent.Agent, o agent.Opts) error {
			ranIn = o.In
			ranOut = o.Out
			return wantErr
		}

		// Default execFn is tea.Exec, producing Bubble Tea's internal execMsg.
		next, cmd := m.Update(enter())
		if !next.(Model).running || cmd == nil {
			t.Fatal("应启动交互升级")
		}
		if typ := fmt.Sprintf("%T", cmd()); typ != "tea.execMsg" {
			t.Fatalf("Interactive=true 应走 tea.Exec 路径,实际消息类型 %s", typ)
		}

		// Also verify upgradeExecCmd SetStdin/SetStdout/SetStderr + Run + callback.
		var capturedCmd tea.ExecCommand
		var capturedFn tea.ExecCallback
		m.execFn = func(c tea.ExecCommand, fn tea.ExecCallback) tea.Cmd {
			capturedCmd = c
			capturedFn = fn
			return func() tea.Msg { return nil }
		}
		_, _ = m.Update(enter())
		if capturedCmd == nil || capturedFn == nil {
			t.Fatal("execFn 应收到 ExecCommand 与回调")
		}
		fakeIn := strings.NewReader("secret\n")
		var fakeOut, fakeErr bytes.Buffer
		capturedCmd.SetStdin(fakeIn)
		capturedCmd.SetStdout(&fakeOut)
		capturedCmd.SetStderr(&fakeErr)
		err := capturedCmd.Run()
		if !errors.Is(err, wantErr) {
			t.Fatalf("Run() err = %v, want %v", err, wantErr)
		}
		if ranIn != fakeIn || ranOut != &fakeOut {
			t.Fatalf("Run() 应将保存的 stdin/stdout 传给 opts,实际 in=%v out=%v", ranIn, ranOut)
		}
		cbMsg, ok := capturedFn(err).(upgradeMsg)
		if !ok || cbMsg.name != "mcode" || !errors.Is(cbMsg.err, wantErr) {
			t.Fatalf("回调应返回 upgradeMsg,实际 %#v", capturedFn(err))
		}
	})

	t.Run("interactive false uses streaming path", func(t *testing.T) {
		execCalled := false
		m := New(nil, agent.Opts{In: strings.NewReader("nope"), Out: io.Discard}, Banner("0.1.6"))
		m.rows = []row{{name: "codex", state: agent.StateUpgradable, selected: true}}
		m.pending = 0
		m.sudoNeedsPassword = func() bool { return false }
		m.lookup = fakeLookup(agent.Agent{
			Name:        "codex",
			Interactive: func(context.Context, agent.Opts) bool { return false },
		})
		m.execFn = func(c tea.ExecCommand, fn tea.ExecCallback) tea.Cmd {
			execCalled = true
			return tea.Exec(c, fn)
		}
		m.runUpgrade = func(_ context.Context, _ agent.Agent, o agent.Opts) error {
			fmt.Fprintln(o.Out, "streamed")
			return nil
		}

		_, cmd := m.Update(enter())
		if execCalled {
			t.Fatal("Interactive=false 不应走 tea.Exec 路径")
		}
		msg := cmd()
		om, ok := msg.(outMsg)
		if !ok || om.line != "streamed" {
			t.Fatalf("Interactive=false 应走流式路径返回 outMsg,实际 %#v", msg)
		}
	})

	t.Run("sudoNeedsPassword true forces tea.Exec when not dry run", func(t *testing.T) {
		execCalled := false
		m := New(nil, agent.Opts{Out: io.Discard}, Banner("0.1.6"))
		m.rows = []row{{name: "claude", state: agent.StateUpgradable, selected: true}}
		m.pending = 0
		m.sudoNeedsPassword = func() bool { return true }
		m.lookup = fakeLookup(agent.Agent{Name: "claude"})
		m.execFn = func(c tea.ExecCommand, fn tea.ExecCallback) tea.Cmd {
			execCalled = true
			return tea.Exec(c, fn)
		}

		_, cmd := m.Update(enter())
		if !execCalled || cmd == nil {
			t.Fatal("SudoNeedsPassword=true 时应走 tea.Exec 路径")
		}
	})

	t.Run("dry run never uses interactive even when Interactive and sudo are true", func(t *testing.T) {
		execCalled := false
		var gotIn io.Reader = strings.NewReader("sentinel")
		m := New(nil, agent.Opts{DryRun: true, In: strings.NewReader("nope"), Out: io.Discard}, Banner("0.1.6"))
		m.rows = []row{{name: "mcode", state: agent.StateUpgradable, selected: true}}
		m.pending = 0
		m.sudoNeedsPassword = func() bool { return true }
		m.lookup = fakeLookup(agent.Agent{
			Name:        "mcode",
			Interactive: func(context.Context, agent.Opts) bool { return true },
		})
		m.execFn = func(c tea.ExecCommand, fn tea.ExecCallback) tea.Cmd {
			execCalled = true
			return tea.Exec(c, fn)
		}
		m.runUpgrade = func(_ context.Context, _ agent.Agent, o agent.Opts) error {
			gotIn = o.In
			fmt.Fprintln(o.Out, "$ mcode update")
			return nil
		}

		_, cmd := m.Update(enter())
		if execCalled {
			t.Fatal("DryRun=true 时即使 Interactive=true 也不应走交互路径")
		}
		msg := cmd()
		om, ok := msg.(outMsg)
		if !ok || om.line != "$ mcode update" {
			t.Fatalf("DryRun 应走流式路径,实际 %#v", msg)
		}
		if gotIn != nil {
			t.Fatalf("DryRun 流式路径 opts.In 应为 nil,实际 %T", gotIn)
		}
	})

	t.Run("re-evaluates sudo before each agent in queue", func(t *testing.T) {
		sudo := true
		execNames := []string{}
		m := New(nil, agent.Opts{Out: io.Discard}, Banner("0.1.6"))
		m.rows = []row{
			{name: "alpha", state: agent.StateUpgradable, selected: true},
			{name: "beta", state: agent.StateUpgradable, selected: true},
		}
		m.pending = 0
		m.sudoNeedsPassword = func() bool { return sudo }
		m.lookup = fakeLookup(agent.Agent{Name: "alpha"}, agent.Agent{Name: "beta"})
		m.execFn = func(c tea.ExecCommand, fn tea.ExecCallback) tea.Cmd {
			execNames = append(execNames, c.(*upgradeExecCmd).agent.Name)
			return func() tea.Msg { return nil }
		}
		m.runUpgrade = func(_ context.Context, _ agent.Agent, o agent.Opts) error {
			fmt.Fprintln(o.Out, "beta ok")
			return nil
		}

		next, _ := m.Update(enter())
		m = next.(Model)
		if len(execNames) != 1 || execNames[0] != "alpha" {
			t.Fatalf("第一个 agent 应走交互路径,实际 %v", execNames)
		}

		sudo = false
		next, cmd := m.Update(upgradeMsg{name: "alpha"})
		m = next.(Model)
		if len(execNames) != 1 {
			t.Fatalf("第二个 agent 在 sudo 已缓存后不应再走交互路径,实际 %v", execNames)
		}
		if msg, ok := cmd().(outMsg); !ok || msg.line != "beta ok" {
			t.Fatalf("第二个 agent 应走流式路径,实际 %#v", msg)
		}
	})
}

// An agent the current platform does not support has no install channel, so it
// must not enter the upgrade queue.
func TestUnsupportedRowCannotBeTicked(t *testing.T) {
	m := New(nil, agent.Opts{Out: io.Discard}, Banner("0.1.6"))
	m.rows = []row{
		{name: "orca", state: agent.StateUnsupported},
		{name: "alpha", state: agent.StateUpgradable},
	}
	m.pending = 0
	m.sudoNeedsPassword = func() bool { return false }
	m.lookup = fakeLookup(agent.Agent{Name: "alpha"})
	m.runUpgrade = func(context.Context, agent.Agent, agent.Opts) error { return nil }

	next, _ := m.Update(space())
	m = next.(Model)
	if m.rows[0].selected {
		t.Fatal("空格不应勾选当前平台不支持的行")
	}
	next, _ = m.Update(letter('a'))
	m = next.(Model)
	if m.rows[0].selected {
		t.Fatal("a 不应勾选当前平台不支持的行")
	}
	if !m.rows[1].selected {
		t.Fatal("a 应勾选可升级的行")
	}
}

// When the queue holds an unsupported entry, starting the upgrade skips it and says why.
func TestStartSkipsUnsupportedEntries(t *testing.T) {
	m := New(nil, agent.Opts{Out: io.Discard}, Banner("0.1.6"))
	m.rows = []row{
		{name: "orca", state: agent.StateUnsupported, selected: true},
		{name: "alpha", state: agent.StateUpgradable, selected: true},
	}
	m.pending = 0
	m.sudoNeedsPassword = func() bool { return false }
	m.lookup = fakeLookup(agent.Agent{Name: "alpha"})
	m.runUpgrade = func(context.Context, agent.Agent, agent.Opts) error { return nil }

	next, cmd := m.Update(enter())
	m = next.(Model)
	if !m.running {
		t.Fatal("有可升级的行时 enter 应开始升级")
	}
	if cmd == nil {
		t.Fatal("有可升级的行时应返回升级命令")
	}
	if m.curName != "alpha" {
		t.Fatalf("第一个升级的应是 alpha,实际 %q", m.curName)
	}
	if len(m.queue) != 0 {
		t.Fatalf("队列里不应有当前平台不支持的条目,实际 %v", m.queue)
	}
	if m.rows[0].selected {
		t.Fatal("跳过的行不应还显示成已勾选")
	}
	joined := strings.Join(m.log, "\n")
	if !strings.Contains(joined, "orca") || !strings.Contains(joined, "跳过") {
		t.Fatalf("应提示跳过了不支持的条目,实际 %v", m.log)
	}
}

// With only unsupported rows, a skipped row must not still look ticked.
func TestStartClearsUnsupportedSelection(t *testing.T) {
	m := New(nil, agent.Opts{Out: io.Discard}, Banner("0.1.6"))
	m.rows = []row{
		{name: "orca", state: agent.StateUnsupported, selected: true},
	}
	m.pending = 0
	m.sudoNeedsPassword = func() bool { return false }

	next, cmd := m.Update(enter())
	got := next.(Model)
	if cmd != nil {
		t.Fatal("只有不支持的行时不应返回升级命令")
	}
	if got.rows[0].selected {
		t.Fatal("跳过的行不应还显示成已勾选")
	}
	if len(got.log) == 0 || !strings.Contains(strings.Join(got.log, "\n"), "orca") {
		t.Fatalf("应说明跳过了不支持的条目,实际 %v", got.log)
	}
}

// A row the manifest rules out cannot be ticked before the probe returns
// either, and it must not enter the upgrade queue.
func TestManifestUnsupportedRowCannotBeTickedBeforeProbe(t *testing.T) {
	mf, err := manifest.Parse([]byte(`{"agents":{"kimi-desktop":{"platforms":["linux/s390x"]}}}`))
	if err != nil {
		t.Fatalf("解析清单失败: %v", err)
	}
	kimi := agent.Agent{Name: "kimi-desktop"}
	m := New([]agent.Agent{kimi}, agent.Opts{Out: io.Discard, Manifest: mf}, Banner("0.1.6"))
	m.sudoNeedsPassword = func() bool { return false }
	m.lookup = fakeLookup(kimi)
	m.runUpgrade = func(context.Context, agent.Agent, agent.Opts) error { return nil }
	if m.pending == 0 {
		t.Fatal("探测没返回时 pending 应当大于 0")
	}
	if m.rows[0].state != agent.StateUnknown {
		t.Fatalf("探测没返回时行状态应当是未知,实际 %v", m.rows[0].state)
	}

	next, _ := m.Update(space())
	got := next.(Model)
	if got.rows[0].selected {
		t.Fatal("清单不支持的行在探测返回前也不该被空格勾上")
	}

	got.rows[0].selected = true
	next, cmd := got.start()
	started := next.(Model)
	if cmd != nil {
		t.Fatal("只有清单不支持的行时不应返回升级命令")
	}
	if started.running || len(started.queue) != 0 {
		t.Fatalf("清单不支持的行不应进升级队列,实际 %v", started.queue)
	}
	if started.rows[0].selected {
		t.Fatal("跳过的行不应还显示成已勾选")
	}
	if !strings.Contains(strings.Join(started.log, "\n"), "kimi-desktop") {
		t.Fatalf("应说明跳过了不支持的条目,实际 %v", started.log)
	}
}

// When the latest version cannot be read, the status column says the latest
// is unknown instead of only showing a failed query.
func TestLatestUnknownRowShowsStatusAndCanBeTicked(t *testing.T) {
	m := New(nil, agent.Opts{Out: io.Discard}, Banner("0.1.6"))
	m.rows = []row{
		{name: "chatgpt", state: agent.StateUnknown},
		{name: "claude-desktop", state: agent.StateUnknown},
		{name: "kimi", cur: "1.0.0", state: agent.StateUpToDate},
	}
	m.pending = 0
	m.width = 100
	m.height = 24

	for _, name := range []string{"chatgpt", "claude-desktop"} {
		next, _ := m.Update(probeMsg{name: name, cur: "1.2.3", state: agent.StateUnknown, err: agent.ErrLatestUnknown})
		m = next.(Model)
	}
	seen := 0
	for _, l := range viewLines(m) {
		if !strings.HasPrefix(l, "  [") && !strings.HasPrefix(l, "> [") {
			continue
		}
		if !strings.Contains(l, "chatgpt") && !strings.Contains(l, "claude-desktop") {
			continue
		}
		seen++
		if !strings.Contains(l, "最新未知") {
			t.Fatalf("最新版本未知的行应显示最新未知,实际 %q", l)
		}
		if strings.Contains(l, "查询失败") {
			t.Fatalf("最新版本未知的行不应显示查询失败,实际 %q", l)
		}
		if !strings.Contains(l, "1.2.3") {
			t.Fatalf("最新版本未知的行仍应显示已安装版本,实际 %q", l)
		}
	}
	if seen != 2 {
		t.Fatalf("应渲染 2 行最新未知的行,实际 %d 行", seen)
	}

	next, _ := m.Update(letter('a'))
	got := next.(Model)
	if !got.rows[0].selected || !got.rows[1].selected {
		t.Fatalf("a 应勾选已安装且最新未知的行,实际 %v %v", got.rows[0].selected, got.rows[1].selected)
	}
	if got.rows[2].selected {
		t.Fatal("a 不应勾选已是最新或未安装的行")
	}
}

func TestQuitCancelsBlockedStreamWithoutDeadlock(t *testing.T) {
	done := make(chan struct{})
	m := New(nil, agent.Opts{Out: io.Discard}, Banner("0.1.6"))
	m.rows = []row{{name: "alpha", state: agent.StateUpgradable, selected: true}}
	m.pending = 0
	m.sudoNeedsPassword = func() bool { return false }
	m.lookup = fakeLookup(agent.Agent{Name: "alpha"})
	m.runUpgrade = func(ctx context.Context, _ agent.Agent, o agent.Opts) error {
		defer close(done)
		for i := 0; i < 200; i++ {
			fmt.Fprintf(o.Out, "line-%d\n", i)
		}
		<-ctx.Done()
		return ctx.Err()
	}

	next, cmd := m.Update(enter())
	m = next.(Model)
	msg := cmd()
	if _, ok := msg.(outMsg); !ok {
		t.Fatalf("应先收到首行 outMsg,实际 %#v", msg)
	}

	// User quits while producer is blocked writing > channel buffer.
	_, quitCmd := m.Update(letter('q'))
	if quitCmd == nil {
		t.Fatal("按 q 应返回 tea.Quit")
	}
	<-done
}

func TestResultLogHeightTruncation(t *testing.T) {
	makeRows := func(n int) []row {
		rows := make([]row, n)
		for i := range rows {
			rows[i] = row{name: fmt.Sprintf("agent%d", i+1), state: agent.StateUpToDate}
		}
		return rows
	}

	makeDoneModel := func(rowCount, width, height int, logs []string, okCount, failCount int) Model {
		m := New(nil, agent.Opts{Out: io.Discard}, Banner("0.1.6"))
		m.rows = makeRows(rowCount)
		m.pending = 0
		m.width = width
		m.height = height
		m.total = len(logs)
		m.done = len(logs)
		m.ok = okCount
		m.fail = failCount
		m.curName = "agent8"
		m.curAction = agent.ActionUpdate
		m.log = logs
		return m
	}

	resultSection := func(t *testing.T, m Model, lines []string) ([]string, int) {
		t.Helper()
		mNoLog := m
		mNoLog.log = nil
		baseLines := viewLines(mNoLog)
		if len(baseLines) < 2 || len(lines) < 2 {
			t.Fatalf("视图尾部缺少空行与按键提示行:\n%s", strings.Join(lines, "\n"))
		}
		prefix := len(baseLines) - 2
		if len(lines) < prefix+2 {
			t.Fatalf("视图行数 %d 小于固定内容行数 %d:\n%s", len(lines), prefix+2, strings.Join(lines, "\n"))
		}
		resLines := lines[prefix : len(lines)-2]
		avail := maxLogLines
		if m.height > 0 {
			avail = m.height - prefix - 2
		}
		budget := max(avail, 0)
		if len(resLines) > budget {
			t.Fatalf("结果区占用 %d 行,超过预算 max(avail=%d, 0)=%d:\n%s", len(resLines), avail, budget, strings.Join(lines, "\n"))
		}
		return resLines, avail
	}

	logs8 := []string{
		"✓ agent1 [更新] 完成",
		"✗ agent2 [更新] 失败: 升级后版本仍是 1.0.0,最新是 2.0.0 (可升级);升级命令已返回成功,但版本没有变化",
		"✓ agent3 [更新] 完成",
		"✓ agent4 [更新] 完成",
		"✓ agent5 [更新] 完成",
		"✓ agent6 [更新] 完成",
		"✓ agent7 [更新] 完成",
		"✓ agent8 [更新] 完成",
	}

	t.Run("short terminal keeps failure, shows omitted notice, and respects width", func(t *testing.T) {
		m := makeDoneModel(9, 80, 24, logs8, 7, 1)
		lines := viewLines(m)
		content := strings.Join(lines, "\n")

		if !strings.Contains(content, "✗ agent2 [更新] 失败:") {
			t.Fatalf("高度不足时失败行应保留在屏上:\n%s", content)
		}
		if _, ok := findLine(lines, "… 另有 4 条结果未显示"); !ok {
			t.Fatalf("应显示被省略条数提示行,实际:\n%s", content)
		}
		if len(lines) > m.height {
			t.Fatalf("总行数 %d 不应超过终端高度 %d:\n%s", len(lines), m.height, content)
		}
		resultSection(t, m, lines)

		// Selected rows must preserve original order: agent2 (fail) before agent6, agent7, agent8.
		wantOrder := []string{
			"✗ agent2 [更新] 失败:",
			"✓ agent6 [更新] 完成",
			"✓ agent7 [更新] 完成",
			"✓ agent8 [更新] 完成",
			"… 另有 4 条结果未显示",
		}
		lastIdx := -1
		for _, tok := range wantOrder {
			idx := -1
			for i, l := range lines {
				if strings.HasPrefix(l, tok) {
					idx = i
					break
				}
			}
			if idx < 0 {
				t.Fatalf("缺少预期行 %q:\n%s", tok, content)
			}
			if idx <= lastIdx {
				t.Fatalf("结果行顺序被打乱: %q 在第 %d 行,前一项在第 %d 行:\n%s", tok, idx, lastIdx, content)
			}
			lastIdx = idx
		}

		for idx, line := range lines {
			if dw := displayWidth(line); dw > m.width {
				t.Fatalf("第 %d 行宽度 %d 超过 %d: %q", idx, dw, m.width, line)
			}
		}

		// Narrow terminal must also truncate the notice line via add().
		m.width = 16
		narrowLines := viewLines(m)
		resultSection(t, m, narrowLines)
		for idx, line := range narrowLines {
			if dw := displayWidth(line); dw > m.width {
				t.Fatalf("窄屏第 %d 行宽度 %d 超过 %d: %q", idx, dw, m.width, line)
			}
		}
	})

	t.Run("failure in middle preserves chronological order with newer successes", func(t *testing.T) {
		midLogs := []string{
			"✓ agent1 [更新] 完成",
			"✓ agent2 [更新] 完成",
			"✓ agent3 [更新] 完成",
			"✓ agent4 [更新] 完成",
			"✓ agent5 [更新] 完成",
			"✗ agent6 [更新] 失败: boom",
			"✓ agent7 [更新] 完成",
			"✓ agent8 [更新] 完成",
		}
		m := makeDoneModel(9, 80, 24, midLogs, 7, 1)
		lines := viewLines(m)
		resultSection(t, m, lines)
		wantOrder := []string{
			"✓ agent5 [更新] 完成",
			"✗ agent6 [更新] 失败: boom",
			"✓ agent7 [更新] 完成",
			"✓ agent8 [更新] 完成",
			"… 另有 4 条结果未显示",
		}
		lastIdx := -1
		for _, tok := range wantOrder {
			idx := -1
			for i, l := range lines {
				if l == tok {
					idx = i
					break
				}
			}
			if idx < 0 || idx <= lastIdx {
				t.Fatalf("顺序不符,期望 %v,实际:\n%s", wantOrder, strings.Join(lines, "\n"))
			}
			lastIdx = idx
		}
	})

	t.Run("more failures than available lines keeps first failures", func(t *testing.T) {
		manyFails := []string{
			"✗ agent1 [更新] 失败: e1",
			"✓ agent2 [更新] 完成",
			"✗ agent3 [更新] 失败: e3",
			"✗ agent4 [更新] 失败: e4",
			"✗ agent5 [更新] 失败: e5",
			"✗ agent6 [更新] 失败: e6",
			"✓ agent7 [更新] 完成",
			"✗ agent8 [更新] 失败: e8",
		}
		// 10 rows -> 17 lines before results + 2 trailing -> avail = 5 -> label + 3 failures + 1 notice.
		m := makeDoneModel(10, 80, 24, manyFails, 2, 6)
		lines := viewLines(m)
		resultSection(t, m, lines)
		content := strings.Join(lines, "\n")
		for _, want := range []string{
			"✗ agent1 [更新] 失败: e1",
			"✗ agent3 [更新] 失败: e3",
			"✗ agent4 [更新] 失败: e4",
			"… 另有 5 条结果未显示",
		} {
			if !strings.Contains(content, want) {
				t.Fatalf("应包含 %q,实际:\n%s", want, content)
			}
		}
		if strings.Contains(content, "✗ agent5 [更新] 失败: e5") {
			t.Fatalf("超过可用行数时不应多显示第 4 条失败:\n%s", content)
		}
	})

	t.Run("very tight terminal avail=1 shows failure without label or notice", func(t *testing.T) {
		fourLogs := []string{
			"✓ agent1 [更新] 完成",
			"✗ agent2 [更新] 失败: err2",
			"✓ agent3 [更新] 完成",
			"✓ agent4 [更新] 完成",
		}
		m := makeDoneModel(1, 80, 11, fourLogs, 3, 1)
		lines := viewLines(m)
		resLines, avail := resultSection(t, m, lines)
		content := strings.Join(lines, "\n")
		if avail != 1 {
			t.Fatalf("期望 avail=1,实际 %d:\n%s", avail, content)
		}
		if len(resLines) != 1 {
			t.Fatalf("avail=1 时结果区应恰好占 1 行,实际 %d 行: %v", len(resLines), resLines)
		}
		if resLines[0] != "✗ agent2 [更新] 失败: err2" {
			t.Fatalf("avail=1 时应优先保留失败行,实际 %q:\n%s", resLines[0], content)
		}
		if strings.Contains(content, "结果:") {
			t.Fatalf("avail=1 时不应显示结果标签行:\n%s", content)
		}
		if strings.Contains(content, "条结果未显示") {
			t.Fatalf("avail=1 时不应显示提示行:\n%s", content)
		}
		if len(lines) > m.height {
			t.Fatalf("总行数 %d 不应超过终端高度 %d:\n%s", len(lines), m.height, content)
		}

		allOK := []string{
			"✓ agent1 [更新] 完成",
			"✓ agent2 [更新] 完成",
			"✓ agent3 [更新] 完成",
		}
		mOK := makeDoneModel(1, 80, 11, allOK, 3, 0)
		okLines := viewLines(mOK)
		okRes, okAvail := resultSection(t, mOK, okLines)
		okContent := strings.Join(okLines, "\n")
		if okAvail != 1 || len(okRes) != 1 || okRes[0] != "✓ agent3 [更新] 完成" {
			t.Fatalf("avail=1 且无失败时应显示最新成功行且无提示,实际 avail=%d res=%v", okAvail, okRes)
		}
		if strings.Contains(okContent, "结果:") {
			t.Fatalf("avail=1 且无失败时不应显示结果标签行:\n%s", okContent)
		}
	})

	t.Run("19 lines with 9 agents all done fits and keeps failure", func(t *testing.T) {
		logs9 := []string{
			"✓ agent1 [更新] 完成",
			"✓ agent2 [更新] 完成",
			"✓ agent3 [更新] 完成",
			"✗ fail [更新] 失败: 故意失败",
			"✓ agent5 [更新] 完成",
			"✓ agent6 [更新] 完成",
			"✓ agent7 [更新] 完成",
			"✓ agent8 [更新] 完成",
			"✓ agent9 [更新] 完成",
		}
		m := makeDoneModel(9, 80, 19, logs9, 8, 1)
		lines := viewLines(m)
		resLines, avail := resultSection(t, m, lines)
		content := strings.Join(lines, "\n")
		if avail != 3 {
			t.Fatalf("期望 avail=3,实际 %d:\n%s", avail, content)
		}
		if len(lines) > 19 {
			t.Fatalf("19 行终端总行数 %d 超过 19:\n%s", len(lines), content)
		}
		if len(resLines) != 3 {
			t.Fatalf("期望结果区为标签+失败行+提示行,实际 %v:\n%s", resLines, content)
		}
		if resLines[0] != "结果:" {
			t.Fatalf("结果区首行应是标签,实际 %q:\n%s", resLines[0], content)
		}
		if resLines[1] != "✗ fail [更新] 失败: 故意失败" {
			t.Fatalf("结果区应保留失败行,实际 %v:\n%s", resLines, content)
		}
		if !strings.HasPrefix(resLines[2], "… 另有 8 条结果未显示") {
			t.Fatalf("结果区末尾应是未显示条数提示,实际 %q:\n%s", resLines[2], content)
		}
	})

	t.Run("avail <= 0 leaves result section completely empty", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			height    int
			wantAvail int
		}{
			{name: "avail=0 at 11 lines", height: 11, wantAvail: 0},
			{name: "avail<0 at 9 lines", height: 9, wantAvail: -2},
		} {
			t.Run(tc.name, func(t *testing.T) {
				m := makeDoneModel(9, 80, tc.height, logs8, 7, 1)
				lines := viewLines(m)
				resLines, avail := resultSection(t, m, lines)
				content := strings.Join(lines, "\n")
				if avail != tc.wantAvail {
					t.Fatalf("期望 avail=%d,实际 %d:\n%s", tc.wantAvail, avail, content)
				}
				if len(resLines) != 0 {
					t.Fatalf("avail=%d 时结果区应为空,实际 %v:\n%s", avail, resLines, content)
				}
				if strings.Contains(content, "结果:") {
					t.Fatalf("avail=%d 时连结果标签都不应输出:\n%s", avail, content)
				}
				if strings.Contains(content, "条结果未显示") {
					t.Fatalf("avail=%d 时不应显示提示行:\n%s", avail, content)
				}
				if tc.wantAvail == 0 && len(lines) > m.height {
					t.Fatalf("18 行终端下总行数 %d 不应超过 %d:\n%s", len(lines), m.height, content)
				}
			})
		}
	})

	t.Run("result section respects budget across heights", func(t *testing.T) {
		heights := []int{16, 18, 19, 20, 24, 30, 40}
		for _, h := range heights {
			m := makeDoneModel(9, 80, h, logs8, 7, 1)
			lines := viewLines(m)
			resLines, avail := resultSection(t, m, lines)
			content := strings.Join(lines, "\n")
			if avail >= 0 && len(lines) > h {
				t.Fatalf("height=%d avail=%d: 总行数 %d 超过高度 %d", h, avail, len(lines), h)
			}
			switch {
			case avail <= 0:
				if len(resLines) != 0 || strings.Contains(content, "结果:") {
					t.Fatalf("height=%d avail=%d: 结果区应完全为空,实际 %v", h, avail, resLines)
				}
			case avail == 1:
				if len(resLines) != 1 || !strings.HasPrefix(resLines[0], "✗ agent2 [更新] 失败:") {
					t.Fatalf("height=%d avail=1: 期望只显示失败行,实际 %v", h, resLines)
				}
				if strings.Contains(content, "结果:") || strings.Contains(content, "条结果未显示") {
					t.Fatalf("height=%d avail=1: 不应有标签或提示行:\n%s", h, content)
				}
			case avail-1 >= len(logs8):
				if len(resLines) != 1+len(logs8) || resLines[0] != "结果:" {
					t.Fatalf("height=%d avail=%d: 期望标签+全部 %d 行,实际 %d 行", h, avail, len(logs8), len(resLines))
				}
				if strings.Contains(content, "条结果未显示") {
					t.Fatalf("height=%d avail=%d: 全部能显示时不应出现提示行", h, avail)
				}
			default:
				if len(resLines) != avail || resLines[0] != "结果:" {
					t.Fatalf("height=%d avail=%d: 期望结果区占 %d 行且首行为标签,实际 %v", h, avail, avail, resLines)
				}
				if avail == 2 {
					if strings.Contains(content, "条结果未显示") {
						t.Fatalf("height=%d avail=2: 仅 1 行结果时不应出现提示行", h)
					}
				} else if !strings.HasPrefix(resLines[len(resLines)-1], "… 另有 ") {
					t.Fatalf("height=%d avail=%d: 末尾应为提示行,实际 %q", h, avail, resLines[len(resLines)-1])
				}
			}
		}
	})

	t.Run("running 9 agents with full curOut and 3 logs fits 24 lines", func(t *testing.T) {
		m := New(nil, agent.Opts{Out: io.Discard}, Banner("0.1.6"))
		m.rows = makeRows(9)
		m.pending = 0
		m.width = 80
		m.height = 24
		m.running = true
		m.total = 9
		m.done = 3
		m.ok = 2
		m.fail = 1
		m.curName = "agent4"
		m.curAction = agent.ActionUpdate
		m.curOut = []string{"out-1", "out-2", "out-3", "out-4", "out-5"}
		m.log = []string{
			"✓ agent1 [更新] 完成",
			"✗ agent2 [更新] 失败: boom",
			"✓ agent3 [更新] 完成",
		}

		lines := viewLines(m)
		content := strings.Join(lines, "\n")
		if len(lines) > 24 {
			t.Fatalf("9 个 agent 运行中 curOut 满 5 行且有 3 条 log 时总行数 %d 超过 24:\n%s", len(lines), content)
		}
		resLines, avail := resultSection(t, m, lines)
		if avail != 2 {
			t.Fatalf("期望 avail=2,实际 %d:\n%s", avail, content)
		}
		if len(resLines) != 2 || resLines[0] != "结果:" || resLines[1] != "✗ agent2 [更新] 失败: boom" {
			t.Fatalf("期望结果区为标签+失败行,实际 %v:\n%s", resLines, content)
		}
		if strings.Contains(content, "条结果未显示") {
			t.Fatalf("avail=2 时不应出现提示行:\n%s", content)
		}
		if !strings.HasPrefix(lines[len(lines)-1], "↑/↓ 移动") {
			t.Fatalf("底部按键提示行应保留在最后一行,实际 %q", lines[len(lines)-1])
		}
	})

	t.Run("zero height falls back to maxLogLines", func(t *testing.T) {
		logs7 := logs8[:7]
		m := makeDoneModel(9, 80, 0, logs7, 6, 1)
		lines := viewLines(m)
		resLines, avail := resultSection(t, m, lines)
		content := strings.Join(lines, "\n")
		if avail != maxLogLines || len(resLines) != maxLogLines {
			t.Fatalf("7 条结果加标签应占 %d 行,实际 avail=%d len=%d", maxLogLines, avail, len(resLines))
		}
		if strings.Contains(content, "条结果未显示") {
			t.Fatalf("7 条结果加标签等于 maxLogLines 时不应截断:\n%s", content)
		}

		m = makeDoneModel(9, 80, 0, logs8, 7, 1)
		lines = viewLines(m)
		resLines, _ = resultSection(t, m, lines)
		content = strings.Join(lines, "\n")
		if len(resLines) != maxLogLines {
			t.Fatalf("超过 maxLogLines 时整个结果区应占 %d 行,实际 %d 行", maxLogLines, len(resLines))
		}
		if _, ok := findLine(lines, "… 另有 2 条结果未显示"); !ok {
			t.Fatalf("8 条结果在 maxLogLines=8 预算下应保留标签 + 6 行结果 + 1 行提示,实际:\n%s", content)
		}
	})

	t.Run("tall terminal shows all results without notice", func(t *testing.T) {
		m := makeDoneModel(9, 80, 40, logs8, 7, 1)
		lines := viewLines(m)
		resultSection(t, m, lines)
		content := strings.Join(lines, "\n")
		for _, want := range logs8 {
			expected := truncate(sanitizeLine(want), m.width)
			if _, ok := findLine(lines, expected); !ok {
				t.Fatalf("高度足够时应显示全部结果行,缺少 %q:\n%s", expected, content)
			}
		}
		if strings.Contains(content, "条结果未显示") {
			t.Fatalf("高度足够时不应出现未显示提示行:\n%s", content)
		}
		for idx, line := range lines {
			if dw := displayWidth(line); dw > m.width {
				t.Fatalf("第 %d 行宽度 %d 超过 %d: %q", idx, dw, m.width, line)
			}
		}
	})
}

func TestEmojiAndCombiningDisplayWidth(t *testing.T) {
	cases := []struct {
		name string
		s    string
		want int
	}{
		{"U+1F300 wide", "\U0001F300", 2},
		{"U+1F600 wide", "\U0001F600", 2},
		{"U+1F680 wide", "\U0001F680", 2},
		{"U+1FA70 wide", "\U0001FA70", 2},
		{"U+2705 wide", "\u2705", 2},
		{"U+2600 narrow", "\u2600", 1},
		{"check mark narrow", "✓", 1},
		{"heavy check mark narrow", "\u2714", 1},
		{"heavy multiplication narrow", "\u2716", 1},
		{"ballot x narrow", "✗", 1},
		{"middle dot narrow", "·", 1},
		{"ellipsis narrow", "…", 1},
		{"combining start zero", "\u0300", 0},
		{"combining acute zero", "\u0301", 0},
		{"combining end zero", "\u036f", 0},
		{"zwj zero", "\u200d", 0},
		{"vs1 zero", "\ufe00", 0},
		{"vs16 zero", "\ufe0f", 0},
		{"latin with combining", "e\u0301", 1},
		{"emoji with vs16", "🚀\ufe0f", 2},
		{"zwj emoji pair", "👨\u200d👩", 4},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := displayWidth(c.s); got != c.want {
				t.Fatalf("displayWidth(%q) = %d, want %d", c.s, got, c.want)
			}
		})
	}

	emojiLine := strings.Repeat("🚀🎉✅😀🌀🩰", 10)
	for _, w := range []int{1, 2, 5, 10, 21, 40, 80} {
		got := truncate(emojiLine, w)
		if dw := displayWidth(got); dw > w {
			t.Fatalf("truncate(emojiLine, %d) 宽度 %d 超限: %q", w, dw, got)
		}
	}

	m := testModel()
	m.running = true
	m.total = 1
	m.curName = "alpha"
	m.curAction = agent.ActionUpdate
	m.curOut = []string{
		"🚀 正在升级 " + strings.Repeat("🎉✅", 25),
		"e\u0301 " + strings.Repeat("🚀\ufe0f", 30),
	}
	m.log = []string{"✗ alpha [更新] 失败: " + strings.Repeat("🔥", 30)}
	for _, w := range []int{20, 40, 80} {
		m.width = w
		for idx, line := range viewLines(m) {
			if dw := displayWidth(line); dw > w {
				t.Fatalf("width=%d: 第 %d 行宽度 %d 超限: %q", w, idx, dw, line)
			}
		}
	}
}

// A terminal that is too narrow narrows the two version columns first; the
// status column must not be squeezed out entirely.
func TestNarrowTerminalKeepsStatusColumn(t *testing.T) {
	const (
		curVersion    = "26.1120.50957"
		latestVersion = "1.2.5-2612089j3jd34zh"
	)
	cases := []struct {
		name             string
		width            int
		wantVersionWidth int
		wantFullLatest   bool
	}{
		{name: "60 列时收窄版本列并保留状态", width: 60, wantVersionWidth: 13, wantFullLatest: false},
		{name: "80 列时版本列保持 22", width: 80, wantVersionWidth: 22, wantFullLatest: true},
		{name: "100 列时显示完整版本号", width: 100, wantVersionWidth: 22, wantFullLatest: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := New(nil, agent.Opts{Out: io.Discard}, Banner("0.1.6"))
			m.rows = []row{{
				name:   "chatgpt",
				cur:    curVersion,
				latest: latestVersion,
				state:  agent.StateUpgradable,
			}}
			m.pending = 0
			m.width = c.width
			m.height = 24

			lines := viewLines(m)
			content := strings.Join(lines, "\n")
			header, ok := findLine(lines, "      NAME")
			if !ok {
				t.Fatalf("应渲染出表头行:\n%s", content)
			}
			row := ""
			for _, l := range lines {
				if strings.Contains(l, "chatgpt") {
					row = l
					break
				}
			}
			if row == "" {
				t.Fatalf("应渲染出数据行:\n%s", content)
			}

			if !strings.Contains(row, "可升级") {
				t.Fatalf("状态列必须可见,实际行 %q", row)
			}
			if dw := displayWidth(row); dw > c.width {
				t.Fatalf("行宽 %d 超过终端宽度 %d: %q", dw, c.width, row)
			}
			if !strings.Contains(row, curVersion) {
				t.Fatalf("应显示当前版本 %q,实际行 %q", curVersion, row)
			}
			if c.wantFullLatest && !strings.Contains(row, latestVersion) {
				t.Fatalf("宽度足够时应显示完整最新版本 %q,实际行 %q", latestVersion, row)
			}

			offset := func(line, token string) int {
				t.Helper()
				idx := strings.Index(line, token)
				if idx < 0 {
					t.Fatalf("行 %q 中找不到 %q", line, token)
				}
				return displayWidth(line[:idx])
			}
			if h, r := offset(header, "状态"), offset(row, "可升级"); h != r {
				t.Fatalf("状态列未对齐: 表头 %d, 数据行 %d\nheader=%q\nrow   =%q", h, r, header, row)
			}
			got := offset(header, "最新版本") - offset(header, "当前版本")
			if got != c.wantVersionWidth+1 {
				t.Fatalf("版本列宽 = %d,应为 %d\nheader=%q", got, c.wantVersionWidth, header)
			}
		})
	}
}

func TestForceNoticeAndUpgradeOption(t *testing.T) {
	m := New([]agent.Agent{{Name: "alpha"}}, agent.Opts{Out: io.Discard, Force: true}, Banner("0.1.6"))
	m.rows = []row{{name: "alpha", state: agent.StateUpgradable, selected: true}}
	m.pending = 0
	lines := viewLines(m)
	if len(lines) < 2 || lines[0] != Banner("0.1.6") {
		t.Fatalf("首行应为横幅,实际:\n%s", strings.Join(lines, "\n"))
	}
	if lines[1] != forceNotice {
		t.Fatalf("横幅之后应提示 %q,实际 %q", forceNotice, lines[1])
	}
	if plain := New(nil, agent.Opts{Out: io.Discard}, Banner("0.1.6")); strings.Contains(plain.View().Content, forceNotice) {
		t.Error("不带 --force 时不应显示提示")
	}

	sawForce := false
	m.lookup = fakeLookup(agent.Agent{Name: "alpha"})
	m.sudoNeedsPassword = func() bool { return false }
	m.runUpgrade = func(_ context.Context, _ agent.Agent, o agent.Opts) error {
		sawForce = o.Force
		return nil
	}
	next, cmd := m.Update(enter())
	m = next.(Model)
	if cmd == nil {
		t.Fatal("开始升级应返回命令")
	}
	if msg := cmd(); msg == nil {
		t.Fatal("升级命令应返回消息")
	}
	if !sawForce {
		t.Error("界面升级应收到 Force=true")
	}
}
