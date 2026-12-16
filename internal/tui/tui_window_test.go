package tui

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/fengzhi09/upagt/internal/agent"
)

// Windowing: when the list does not fit, only a slice around the cursor is
// rendered, with one line above and below telling how many rows are hidden.
func TestListWindowing(t *testing.T) {
	newModel := func(n, height int) Model {
		m := New(nil, agent.Opts{Out: io.Discard}, Banner("0.1.6"))
		rows := make([]row, n)
		for i := range rows {
			rows[i] = row{name: fmt.Sprintf("agent%02d", i+1), state: agent.StateUpToDate}
		}
		m.rows = rows
		m.pending = 0
		m.width = 100
		m.height = height
		return m
	}

	parseHint := func(t *testing.T, lines []string, prefix string) (int, bool) {
		t.Helper()
		for _, l := range lines {
			if !strings.HasPrefix(l, prefix) {
				continue
			}
			rest := strings.TrimSuffix(strings.TrimPrefix(l, prefix), " 个")
			n, err := strconv.Atoi(rest)
			if err != nil {
				t.Fatalf("提示行 %q 里的数量解析失败: %v", l, err)
			}
			return n, true
		}
		return 0, false
	}

	countRows := func(lines []string) int {
		n := 0
		for _, l := range lines {
			if strings.HasPrefix(l, "  [") || strings.HasPrefix(l, "> [") {
				n++
			}
		}
		return n
	}

	t.Run("列表放得下时不加提示行", func(t *testing.T) {
		m := newModel(3, 24)
		lines := viewLines(m)
		content := strings.Join(lines, "\n")
		if strings.Contains(content, "上面还有") || strings.Contains(content, "下面还有") {
			t.Fatalf("列表放得下时不应出现提示行:\n%s", content)
		}
		if got := countRows(lines); got != 3 {
			t.Fatalf("应渲染全部 3 行,实际 %d 行:\n%s", got, content)
		}
	})

	t.Run("列表放不下时上下提示条数正确", func(t *testing.T) {
		m := newModel(14, 19)
		m.cursor = 7
		lines := viewLines(m)
		content := strings.Join(lines, "\n")
		above, ok := parseHint(t, lines, "↑ 上面还有 ")
		if !ok {
			t.Fatalf("应显示上方提示行:\n%s", content)
		}
		below, ok := parseHint(t, lines, "↓ 下面还有 ")
		if !ok {
			t.Fatalf("应显示下方提示行:\n%s", content)
		}
		shown := countRows(lines)
		if above+below+shown != 14 {
			t.Fatalf("隐藏 %d + %d 行,窗口 %d 行,应等于 14:\n%s", above, below, shown, content)
		}
		if above != 4 || below != 3 || shown != 7 {
			t.Fatalf("窗口应为 7 行,上 4 下 3,实际 上 %d 下 %d 窗口 %d:\n%s", above, below, shown, content)
		}
	})

	t.Run("窗口行数加提示行数不超过可用行数", func(t *testing.T) {
		avail := 19 - viewFixedLines - viewMinUpgradeLines
		for cursor := 0; cursor < 14; cursor++ {
			m := newModel(14, 19)
			m.cursor = cursor
			lines := viewLines(m)
			list := countRows(lines)
			if _, ok := parseHint(t, lines, "↑ 上面还有 "); ok {
				list++
			}
			if _, ok := parseHint(t, lines, "↓ 下面还有 "); ok {
				list++
			}
			if list > avail {
				t.Fatalf("cursor=%d: 列表区 %d 行超过可用 %d 行:\n%s", cursor, list, avail, strings.Join(lines, "\n"))
			}
		}
	})

	t.Run("光标在顶部中部底部时窗口都包含光标行", func(t *testing.T) {
		for _, cursor := range []int{0, 7, 13} {
			m := newModel(14, 19)
			m.cursor = cursor
			lines := viewLines(m)
			content := strings.Join(lines, "\n")
			cursorLine := ""
			for _, l := range lines {
				if !strings.HasPrefix(l, "> [") {
					continue
				}
				if cursorLine != "" {
					t.Fatalf("cursor=%d: 只能有一行光标行:\n%s", cursor, content)
				}
				cursorLine = l
			}
			if cursorLine == "" {
				t.Fatalf("cursor=%d: 光标行不在窗口内:\n%s", cursor, content)
			}
			want := fmt.Sprintf("agent%02d", cursor+1)
			if !strings.Contains(cursorLine, want) {
				t.Fatalf("cursor=%d: 光标行应为 %s,实际 %q", cursor, want, cursorLine)
			}
		}
	})

	t.Run("14 个 agent 在高度 19 和 24 下不超出终端高度", func(t *testing.T) {
		for _, h := range []int{19, 24} {
			m := newModel(14, h)
			lines := viewLines(m)
			content := strings.Join(lines, "\n")
			if len(lines) > h {
				t.Fatalf("高度 %d 下总行数 %d 超过终端高度:\n%s", h, len(lines), content)
			}
			if !strings.HasPrefix(lines[len(lines)-1], "↑/↓ 移动") {
				t.Fatalf("高度 %d 下最后一行应是按键提示,实际 %q", h, lines[len(lines)-1])
			}
		}
	})

	t.Run("升级中结果区仍有位置且总行数不超终端高度", func(t *testing.T) {
		m := newModel(14, 19)
		m.running = true
		m.total = 14
		m.done = 2
		m.ok = 2
		m.curName = "agent03"
		m.curAction = agent.ActionUpdate
		m.curOut = []string{"out-1", "out-2", "out-3", "out-4", "out-5"}
		m.log = []string{"✓ agent01 [更新] 完成", "✓ agent02 [更新] 完成"}
		lines := viewLines(m)
		content := strings.Join(lines, "\n")
		if len(lines) > 19 {
			t.Fatalf("升级中总行数 %d 超过终端高度 19:\n%s", len(lines), content)
		}
		if !strings.HasPrefix(lines[len(lines)-1], "↑/↓ 移动") {
			t.Fatalf("最后一行应是按键提示,实际 %q", lines[len(lines)-1])
		}
		if _, ok := findLine(lines, "主进度:"); !ok {
			t.Fatalf("升级中应显示主进度:\n%s", content)
		}
		if _, ok := findLine(lines, "子进度:"); !ok {
			t.Fatalf("升级中应显示子进度:\n%s", content)
		}
		if _, ok := findLine(lines, "结果:"); !ok {
			t.Fatalf("升级中结果区应有位置:\n%s", content)
		}
	})
}

// The view during an upgrade must fit the terminal: list, progress, results
// and key help all stay inside the height.
func TestUpgradeViewFitsTerminalHeight(t *testing.T) {
	newModel := func(n, height int) Model {
		m := New(nil, agent.Opts{Out: io.Discard}, Banner("0.1.6"))
		rows := make([]row, n)
		for i := range rows {
			rows[i] = row{name: fmt.Sprintf("agent%02d", i+1), state: agent.StateUpToDate}
		}
		m.rows = rows
		m.pending = 0
		m.width = 100
		m.height = height
		return m
	}

	for _, h := range []int{19, 24, 30} {
		m := newModel(14, h)
		m.running = true
		m.total = 14
		m.done = 2
		m.ok = 2
		m.curName = "agent03"
		m.curAction = agent.ActionUpdate
		m.curOut = []string{"out-1", "out-2", "out-3", "out-4", "out-5"}
		m.log = []string{"✓ agent01 [更新] 完成", "✓ agent02 [更新] 完成"}
		lines := viewLines(m)
		content := strings.Join(lines, "\n")
		if len(lines) > h {
			t.Fatalf("高度 %d 下总行数 %d 超过终端高度:\n%s", h, len(lines), content)
		}
		if !strings.HasPrefix(lines[len(lines)-1], "↑/↓ 移动") {
			t.Fatalf("高度 %d 下最后一行应是按键提示,实际 %q", h, lines[len(lines)-1])
		}
	}

	// A list that fits with no progress area shows no window hint lines.
	m := newModel(3, 24)
	content := strings.Join(viewLines(m), "\n")
	if strings.Contains(content, "上面还有") || strings.Contains(content, "下面还有") {
		t.Fatalf("列表放得下时不应出现提示行:\n%s", content)
	}
}

// Version column width 22: desktop builds carry longer version strings than
// the CLIs, 18 columns truncates them and pushes the following columns out of
// line.
func TestVersionColumnWidth(t *testing.T) {
	m := New(nil, agent.Opts{Out: io.Discard}, Banner("0.1.6"))
	m.rows = []row{{
		name:   "comfyui-desktop",
		cur:    "1.2.5-2612089j3jd34zh",
		latest: "1.2.5-2612089j3jd34zh",
		state:  agent.StateUpToDate,
	}}
	m.pending = 0
	m.width = 100
	m.height = 24

	lines := viewLines(m)
	header := lines[2]
	row := ""
	for _, l := range lines {
		if strings.HasPrefix(l, "  [") || strings.HasPrefix(l, "> [") {
			row = l
			break
		}
	}
	if row == "" {
		t.Fatalf("没有找到数据行:\n%s", strings.Join(lines, "\n"))
	}
	if strings.Contains(row, "…") {
		t.Fatalf("版本号不应被截断: %q", row)
	}
	if !strings.Contains(row, "1.2.5-2612089j3jd34zh") {
		t.Fatalf("22 列应能放下 21 个字符的版本号,实际 %q", row)
	}

	offset := func(line, token string) int {
		idx := strings.Index(line, token)
		if idx < 0 {
			t.Fatalf("行 %q 中找不到 %q", line, token)
		}
		return displayWidth(line[:idx])
	}
	if got := offset(header, "最新版本") - offset(header, "当前版本"); got != versionColWidth+1 {
		t.Fatalf("表头版本列起点相差 %d,应为 %d", got, versionColWidth+1)
	}
	curOff := offset(row, "1.2.5-2612089j3jd34zh")
	latestOff := displayWidth(row[:strings.LastIndex(row, "1.2.5-2612089j3jd34zh")])
	if latestOff-curOff != versionColWidth+1 {
		t.Fatalf("数据行版本列起点相差 %d,应为 %d", latestOff-curOff, versionColWidth+1)
	}
}
