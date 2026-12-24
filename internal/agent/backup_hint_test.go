package agent

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpgradeCheckedPrintsBackupHints(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	dir := filepath.Join(root, "backups")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	newer := filepath.Join(dir, "demo-20260101-000000.tar.gz")
	older := filepath.Join(dir, "demo-20250101-000000.tar.gz")
	if err := os.WriteFile(older, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newer, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "other-20260101-000000.tar.gz"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := Agent{
		Name:    "demo",
		Upgrade: func(context.Context, Opts) error { return nil },
	}
	var buf bytes.Buffer
	if err := a.UpgradeChecked(context.Background(), Opts{Out: &buf, DryRun: true}); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	idxNew := strings.Index(out, newer)
	idxOld := strings.Index(out, older)
	if idxNew < 0 || idxOld < 0 || idxNew > idxOld {
		t.Fatalf("hints missing or wrong order:\n%s", out)
	}
	if !strings.Contains(out, "(3 字节)") || !strings.Contains(out, "(1 字节)") {
		t.Fatalf("sizes missing:\n%s", out)
	}
	if strings.Contains(out, "other-") {
		t.Fatalf("unrelated archive listed:\n%s", out)
	}
}

func TestBackupArchivesExactNameAndTimestampMatch(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UPAGT_HOME", root)
	dir := filepath.Join(root, "backups")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	valid := []string{
		"a-20260101-000000.tar.gz",
		"a-20260201-000000.tar.gz",
		"a-20260201-000000-2.tar.gz",
		"a-20260201-000000-10.tar.gz",
	}
	invalid := []string{
		"a-1.tar.gz",
		"a-x.tar.gz",
		"a-2-20260201-000000.tar.gz",
		"a-2-20260401-000000.tar.gz",
		"ab-20260201-000000.tar.gz",
		"a-20260201-000000-x.tar.gz",
		"a-20260201-00000.tar.gz",
		"a-2026020-000000.tar.gz",
		"a-20260201-000000-2-extra.tar.gz",
		"a-20260201-000000.tar.gz.bak",
		"b-20260201-000000.tar.gz",
	}
	for _, n := range append(valid, invalid...) {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := BackupArchives("a")
	want := []string{
		filepath.Join(dir, "a-20260201-000000-10.tar.gz"),
		filepath.Join(dir, "a-20260201-000000-2.tar.gz"),
		filepath.Join(dir, "a-20260201-000000.tar.gz"),
		filepath.Join(dir, "a-20260101-000000.tar.gz"),
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("BackupArchives(a) =\n%v\nwant:\n%v", got, want)
	}
	gotA2 := BackupArchives("a-2")
	wantA2 := []string{
		filepath.Join(dir, "a-2-20260401-000000.tar.gz"),
		filepath.Join(dir, "a-2-20260201-000000.tar.gz"),
	}
	if strings.Join(gotA2, "\n") != strings.Join(wantA2, "\n") {
		t.Fatalf("BackupArchives(a-2) = %v, want %v", gotA2, wantA2)
	}
}
