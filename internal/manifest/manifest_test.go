package manifest

import "testing"

func TestSupportsAliases(t *testing.T) {
	m := &Manifest{Agents: map[string]Entry{
		"orca": {Platforms: []string{"linux/x86_64", "darwin/arm_64", "windows/amd64"}},
	}}
	cases := []struct {
		platform string
		want     bool
	}{
		{"linux/amd64", true},
		{"linux/x86_64", true},
		{"darwin/arm64", true},
		{"macos/aarch64", true},
		{"windows/amd64", true},
		{"windows/arm64", false},
		{"linux/arm64", false},
	}
	for _, c := range cases {
		got, known := m.Supports("orca", c.platform)
		if !known {
			t.Fatalf("%s 应被视为已知条目", c.platform)
		}
		if got != c.want {
			t.Errorf("Supports(%s) = %v, want %v", c.platform, got, c.want)
		}
	}
}

func TestSupportsUnknownAgent(t *testing.T) {
	m := &Manifest{Agents: map[string]Entry{"orca": {Platforms: []string{"linux/amd64"}}}}
	if got, known := m.Supports("codex", "linux/amd64"); !got || known {
		t.Fatalf("清单里没有的 agent 应默认可用且未知,实际 %v %v", got, known)
	}
	var nilManifest *Manifest
	if got, known := nilManifest.Supports("codex", "linux/amd64"); !got || known {
		t.Fatal("nil 清单应默认可用")
	}
}

func TestMergeKeepsBaseAndAppliesOverride(t *testing.T) {
	base := &Manifest{Agents: map[string]Entry{
		"codex": {Platforms: []string{"linux/amd64"}},
		"orca":  {Platforms: []string{"linux/arm64"}},
	}, Source: "内置默认"}
	over := &Manifest{Agents: map[string]Entry{
		"orca": {Version: "1.4.306", URL: "https://example.com/orca.deb", Platforms: []string{"linux/arm64", "darwin/arm64"}},
	}, Source: "https://example.com/agents.json"}
	got := Merge(base, over)
	if got.Source != over.Source {
		t.Fatalf("来源 = %s", got.Source)
	}
	if len(got.Agents) != 2 {
		t.Fatalf("合并后应有 2 个 agent,实际 %d", len(got.Agents))
	}
	if got.Agents["codex"].Platforms[0] != "linux/amd64" {
		t.Fatal("未覆盖的条目应保留")
	}
	if got.Agents["orca"].Version != "1.4.306" || len(got.Agents["orca"].Platforms) != 2 {
		t.Fatalf("覆盖的条目应生效,实际 %+v", got.Agents["orca"])
	}
}

func TestParse(t *testing.T) {
	m, err := Parse([]byte(`{"agents":{"zcode":{"version":"4.2.0","platforms":["linux/arm64"]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if m.Agents["zcode"].Version != "4.2.0" {
		t.Fatalf("版本 = %s", m.Agents["zcode"].Version)
	}
	if _, err := Parse([]byte("not json")); err == nil {
		t.Fatal("非法 JSON 应报错")
	}
}

func TestFetchFallsBackToBase(t *testing.T) {
	base := &Manifest{Agents: map[string]Entry{"codex": {Platforms: []string{"linux/amd64"}}}, Source: "内置默认"}
	got := Fetch(t.Context(), []string{"http://127.0.0.1:1/agents.json"}, base)
	if got.Source != "内置默认" || len(got.Agents) != 1 {
		t.Fatalf("不可达来源应回退到内置默认,实际 %s %d", got.Source, len(got.Agents))
	}
}
