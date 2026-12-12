package tui

import (
	"io"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/fengzhi09/upagt/internal/agent"
)

func testModel() Model {
	m := New(nil, agent.Opts{Out: io.Discard})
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
