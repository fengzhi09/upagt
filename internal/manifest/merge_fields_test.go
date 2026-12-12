package manifest

import "testing"

func TestMergeKeepsBaseFieldsWhenOverOmitsThem(t *testing.T) {
	base := &Manifest{Agents: map[string]Entry{
		"zcode": {Platforms: []string{"linux/arm64"}, URL: "https://example.com/base.deb"},
	}}
	over := &Manifest{Agents: map[string]Entry{
		"zcode": {Version: "4.2.1"},
	}}
	e := Merge(base, over).Agents["zcode"]
	if e.Version != "4.2.1" {
		t.Fatalf("版本 = %q", e.Version)
	}
	if len(e.Platforms) != 1 || e.Platforms[0] != "linux/arm64" {
		t.Fatalf("省略 platforms 时应沿用内置矩阵,实际 %v", e.Platforms)
	}
	if e.URL != "https://example.com/base.deb" {
		t.Fatalf("省略 url 时应沿用内置地址,实际 %q", e.URL)
	}
}

func TestMergeOverReplacesFieldsItSets(t *testing.T) {
	base := &Manifest{Agents: map[string]Entry{
		"orca": {Platforms: []string{"linux/arm64"}, Version: "1.4.304"},
	}}
	over := &Manifest{Agents: map[string]Entry{
		"orca": {Platforms: []string{"windows/amd64"}},
	}}
	e := Merge(base, over).Agents["orca"]
	if len(e.Platforms) != 1 || e.Platforms[0] != "windows/amd64" {
		t.Fatalf("显式给出的 platforms 应生效,实际 %v", e.Platforms)
	}
	if e.Version != "1.4.304" {
		t.Fatalf("未给出的 version 应沿用内置值,实际 %q", e.Version)
	}
}
