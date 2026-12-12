package ver

import "testing"

func TestNormalize(t *testing.T) {
	cases := map[string]string{
		"codex-cli 0.177.0":     "0.177.0",
		"2.1.301 (Claude Code)": "2.1.301",
		"v1.4.306":              "1.4.306",
		"4.2.0-11320":           "4.2.0-11320",
		"0.2.2-rc.5":            "0.2.2-rc.5",
		"  2.9.0  ":             "2.9.0",
		"kimi 2.9.0":            "2.9.0",
	}
	for in, want := range cases {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCompareStrings(t *testing.T) {
	cases := []struct {
		cur, latest string
		want        int
	}{
		{"0.177.0", "0.177.3", -1},
		{"2.1.301", "2.1.346", -1},
		{"2.9.0", "2.10.0", -1},
		{"0.2.2-rc.5", "0.2.2-rc.5", 0},
		{"0.8.2", "0.8.8", -1},
		{"1.4.304", "1.4.306", -1},
		{"4.2.0-11320", "4.2.0", 0},
		{"0.2.2-rc.5", "0.2.2", -1},
		{"1.0.0", "1.0.0-rc.1", 1},
		{"codex-cli 0.177.0", "0.177.3", -1},
		{"2.1.301 (Claude Code)", "2.1.346", -1},
		{"v1.4.304", "v1.4.306", -1},
	}
	for _, c := range cases {
		got, ok := CompareStrings(c.cur, c.latest)
		if !ok {
			t.Fatalf("CompareStrings(%q, %q) 解析失败", c.cur, c.latest)
		}
		if got != c.want {
			t.Errorf("CompareStrings(%q, %q) = %d, want %d", c.cur, c.latest, got, c.want)
		}
	}
}

func TestParseRejectsGarbage(t *testing.T) {
	for _, in := range []string{"", "unknown", "abc.def"} {
		if _, ok := Parse(in); ok {
			t.Errorf("Parse(%q) 应当失败", in)
		}
	}
}
