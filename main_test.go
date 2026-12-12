package main

import (
	"strings"
	"testing"

	"github.com/fengzhi09/upagt/internal/agent"
)

func TestParseArgsTreatsStatusAndAllAsFlags(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		status  bool
		all     bool
		dryRun  bool
		names   []string
		wantErr bool
	}{
		{name: "status", args: []string{"status"}, status: true},
		{name: "all", args: []string{"all"}, all: true},
		{name: "all then status", args: []string{"all", "status"}, status: true, all: true},
		{name: "status then all", args: []string{"status", "all"}, status: true, all: true},
		{name: "dry run all status", args: []string{"--dry-run", "all", "status"}, status: true, all: true, dryRun: true},
		{name: "names", args: []string{"kimi", "codex"}, names: []string{"kimi", "codex"}},
		{name: "status with name", args: []string{"status", "kimi"}, status: true, names: []string{"kimi"}},
		{name: "all with name is rejected", args: []string{"all", "codex"}, wantErr: true},
		{name: "all status with name is rejected", args: []string{"all", "status", "codex"}, wantErr: true},
		{name: "unknown flag", args: []string{"--nope"}, wantErr: true},
		{name: "manifest without value", args: []string{"--manifest"}, wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o, err := parseArgs(c.args)
			if c.wantErr {
				if err == nil {
					t.Fatal("应当报错")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if o.status != c.status || o.all != c.all || o.dryRun != c.dryRun {
				t.Fatalf("status=%v all=%v dryRun=%v,应为 %v %v %v", o.status, o.all, o.dryRun, c.status, c.all, c.dryRun)
			}
			if strings.Join(o.names, ",") != strings.Join(c.names, ",") {
				t.Fatalf("names = %v,应为 %v", o.names, c.names)
			}
		})
	}
}

func TestParseArgsProxyAndManifest(t *testing.T) {
	o, err := parseArgs([]string{"--gh-proxy", "https://mirror.example/", "orca"})
	if err != nil || o.ghProxy != "https://mirror.example/" || len(o.names) != 1 {
		t.Fatalf("ghProxy=%q names=%v err=%v", o.ghProxy, o.names, err)
	}
	o, err = parseArgs([]string{"--gh-proxy=https://mirror.example", "orca"})
	if err != nil || o.ghProxy != "https://mirror.example" {
		t.Fatalf("ghProxy=%q err=%v", o.ghProxy, err)
	}
	o, err = parseArgs([]string{"--manifest", "/tmp/agents.json"})
	if err != nil || o.manifestSrc != "/tmp/agents.json" {
		t.Fatalf("manifestSrc=%q err=%v", o.manifestSrc, err)
	}
	o, err = parseArgs([]string{"--manifest=/tmp/other.json"})
	if err != nil || o.manifestSrc != "/tmp/other.json" {
		t.Fatalf("manifestSrc=%q err=%v", o.manifestSrc, err)
	}
}

func TestUsageListsEveryAgent(t *testing.T) {
	u := usageText()
	for _, a := range agent.All {
		if !strings.Contains(u, a.Name) {
			t.Fatalf("帮助里缺少 %s", a.Name)
		}
	}
}
