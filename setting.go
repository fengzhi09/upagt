package main

import (
	"io"
	"os"

	"github.com/fengzhi09/upagt/internal/agent"
	"github.com/fengzhi09/upagt/internal/config"
	"github.com/fengzhi09/upagt/internal/setting"
)

// The setting implementation lives in internal/setting so the interactive
// interface runs the same parser and executor as the command line.

type settingCommand = setting.Command

func settingUsageText() string {
	return setting.UsageText()
}

func parseSettingArgs(args []string) (settingCommand, error) {
	return setting.ParseArgs(args)
}

func runSetting(args []string) int {
	return setting.Execute(args, os.Stdout, os.Stderr).ExitCode
}

func runSettingIO(args []string, stdout, stderr io.Writer) setting.Result {
	return setting.Execute(args, stdout, stderr)
}

func printMissingHints(w io.Writer, reg *agent.Registry) {
	setting.MissingHints(w, reg)
}

func settingsForWrite(root string) (*config.Settings, error) {
	return setting.SettingsForWrite(root)
}

func validateAgentName(name string) error {
	return setting.ValidateName(name)
}

func fileExists(path string) bool {
	return setting.Exists(path)
}
