package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/mh-anwar/yggdrasil/internal/daemon"
	"github.com/mh-anwar/yggdrasil/internal/install"
	"github.com/mh-anwar/yggdrasil/internal/paths"
	"github.com/mh-anwar/yggdrasil/internal/rules"
)

// This is a setup report, never a grant or a claim that a vault is unlocked.
type setupReport struct {
	Schema int      `json:"schema"`
	Issues []string `json:"issues"`
}

var repairs = map[string]string{
	"install_unknown": "Cannot read the installation record. Run ygg status for the file location and repair instructions.",
	"install_missing": "No installation recorded. Preview setup with ygg install --dry-run.",
	"install_changed": "A recorded file or program changed. Review ygg status and ygg install --dry-run before reinstalling.",
	"config_invalid":  "Correct config.json before starting the background process.",
	"providers_empty": "No password manager is configured. Check the providers list in config.json.",
	"invalid_rules":   "Run ygg rules to locate the mistake. Requests are refused while the rules are invalid.",
}

func inspectSetup() setupReport {
	report := setupReport{Schema: 1, Issues: []string{}}
	add := func(code string) { report.Issues = append(report.Issues, code) }
	system, err := install.Current(func(string) {})
	if err != nil || system.State == "" {
		add("install_unknown")
	} else {
		names, problems, err := system.Installed()
		switch {
		case err != nil:
			add("install_unknown")
		case len(problems) > 0:
			add("install_changed")
		case len(names) == 0:
			add("install_missing")
		}
	}
	if valid, enabled := daemon.CheckConfig(); !valid {
		add("config_invalid")
	} else if !enabled {
		add("providers_empty")
	}
	if _, err := rules.Load(paths.Rules()); err != nil {
		add("invalid_rules")
	}
	return report
}

func doctorCmd(_ context.Context, _ *command, args []string) error {
	if len(args) > 1 || len(args) == 1 && args[0] != "--json" {
		return usageError{"Use ygg doctor or ygg doctor --json."}
	}
	report := inspectSetup()
	if len(args) == 1 {
		return json.NewEncoder(os.Stdout).Encode(report)
	}
	if len(report.Issues) == 0 {
		fmt.Println("Setup files look consistent. Use ygg status to check live connections.")
	} else {
		for _, code := range report.Issues {
			fmt.Println("-", repairs[code])
		}
	}
	return nil
}
