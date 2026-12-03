// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/stewards"
	"github.com/spf13/cobra"
)

type lintOpts struct {
	public, failOn, sarif, format string
	disable, trusted              []string
	noRecord                      bool
}

func newStewardsCmd(version string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "stewards",
		Short: "Check workflow files for risky and slow patterns.",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return usageErr(fmt.Errorf("unknown command %q", args[0]))
			}
			return cmd.Help()
		},
	}
	cmd.AddCommand(newLintCmd(version))
	return cmd
}

func newLintCmd(version string) *cobra.Command {
	var o lintOpts
	cmd := &cobra.Command{
		Use:   "lint [PATH]",
		Short: "Read the workflow files in PATH/.github/workflows and report findings.",
		Long: "Read the workflow files in PATH/.github/workflows without running them.\n" +
			"PATH is a repository root. The default is the current folder.\n" +
			"The command makes no network call.",
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.MaximumNArgs(1)(cmd, args); err != nil {
				return usageErr(err)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			root := "."
			if len(args) == 1 {
				root = args[0]
			}
			return runLint(cmd, version, root, o)
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.public, "public", "auto", "treat the repository as public: auto, true or false")
	f.StringVar(&o.failOn, "fail-on", "error", "lowest level that gives exit code 1: error, warning, note or never")
	f.StringVar(&o.sarif, "sarif", "", "also write a SARIF 2.1.0 file")
	f.StringVar(&o.format, "format", "text", "output format: text or json")
	f.StringArrayVar(&o.disable, "disable", nil, "rule ID to turn off (repeat for more)")
	f.StringArrayVar(&o.trusted, "trusted-owner", nil, "action owner that PIT005 trusts (repeat for more)")
	f.BoolVar(&o.noRecord, "no-record", false, "do not append the findings to the results file")
	return cmd
}

func oneOf(flag, v string, allowed ...string) error {
	for _, a := range allowed {
		if v == a {
			return nil
		}
	}
	return usageErr(fmt.Errorf("--%s must be one of: %s", flag, strings.Join(allowed, ", ")))
}

// isPublic tells if the repository is public. With "auto", it reads the
// event file of GitHub Actions.
func isPublic(mode string, c ci.Context) bool {
	switch mode {
	case "true":
		return true
	case "false":
		return false
	}
	if c.EventPath == "" {
		return false
	}
	data, err := os.ReadFile(c.EventPath)
	if err != nil {
		return false
	}
	var ev struct {
		Repository struct {
			Private *bool `json:"private"`
		} `json:"repository"`
	}
	if json.Unmarshal(data, &ev) != nil || ev.Repository.Private == nil {
		return false
	}
	return !*ev.Repository.Private
}

type findingJSON struct {
	RuleID   string `json:"rule_id"`
	RuleName string `json:"rule_name"`
	Level    string `json:"level"`
	Message  string `json:"message"`
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Column   int    `json:"column"`
	Job      string `json:"job"`
}

func writeFindingsJSON(w io.Writer, fs []stewards.Finding) error {
	out := make([]findingJSON, 0, len(fs))
	for _, f := range fs {
		out = append(out, findingJSON{f.RuleID, f.RuleName, f.Level, f.Message, f.Path, f.Pos.Line, f.Pos.Col, f.Job})
	}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(data))
	return err
}

func runLint(cmd *cobra.Command, version, root string, o lintOpts) error {
	if err := oneOf("public", o.public, "auto", "true", "false"); err != nil {
		return err
	}
	if err := oneOf("fail-on", o.failOn, "error", "warning", "note", "never"); err != nil {
		return err
	}
	if err := oneOf("format", o.format, "text", "json"); err != nil {
		return err
	}
	if o.sarif == "-" {
		return usageErr(fmt.Errorf("--sarif needs a file name, not -"))
	}
	known := map[string]bool{}
	for _, r := range stewards.Rules() {
		known[r.ID] = true
	}
	disabled := map[string]bool{}
	for _, id := range o.disable {
		id = strings.ToUpper(strings.TrimSpace(id))
		if !known[id] {
			return usageErr(fmt.Errorf("--disable: unknown rule ID %q", id))
		}
		if id == "PIT000" {
			return usageErr(fmt.Errorf("--disable: PIT000 cannot be turned off"))
		}
		disabled[id] = true
	}
	st, err := os.Stat(root)
	if err != nil || !st.IsDir() {
		return usageErr(fmt.Errorf("PATH %q is not a folder", root))
	}

	c := ci.Detect(os.Getenv)
	stdout := cmd.OutOrStdout()
	files, err := stewards.Find(root, filepath.Join(".github", "workflows"))
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read the workflow folder: %w", err)
	}
	if len(files) == 0 {
		if o.format == "json" {
			err = writeFindingsJSON(stdout, nil)
		} else {
			_, err = fmt.Fprintln(stdout, "No workflow files.")
		}
		if err != nil {
			return err
		}
		// An upload step needs the file, also when there is nothing to report.
		return writeSARIF(o.sarif, nil, version)
	}

	ws, parse := stewards.Load(root, files)
	fs := stewards.Run(ws, parse, stewards.Config{Public: isPublic(o.public, c), TrustedOwners: trustedOwners(o.trusted, c), Disabled: disabled})

	if o.format == "json" {
		err = writeFindingsJSON(stdout, fs)
	} else {
		_, err = fmt.Fprint(stdout, stewards.Text(fs))
	}
	if err != nil {
		return err
	}
	if err := writeSARIF(o.sarif, fs, version); err != nil {
		return err
	}
	if !o.noRecord {
		if err := otlpout.Append(ci.ResultsFile(c, os.Getenv), stewards.Batch(c, version, fs)); err != nil {
			fmt.Fprintf(cmd.ErrOrStderr(), "pit stewards: cannot write the results: %s\n", ci.Scrub(err.Error(), os.Getenv))
		}
	}
	return lintExit(fs, o.failOn)
}

// trustedOwners adds the owner of the linted repository. In GitHub Actions it
// is the owner part of GITHUB_REPOSITORY. On a laptop, use --trusted-owner.
func trustedOwners(flags []string, c ci.Context) []string {
	out := append([]string(nil), flags...)
	if owner, _, ok := strings.Cut(c.Repository, "/"); ok && owner != "" {
		out = append(out, owner)
	}
	return out
}

func writeSARIF(file string, fs []stewards.Finding, version string) error {
	if file == "" {
		return nil
	}
	data, err := stewards.SARIF(fs, stewards.Rules(), version)
	if err != nil {
		return err
	}
	if err := os.WriteFile(file, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("write the SARIF file: %w", err)
	}
	return nil
}

func lintExit(fs []stewards.Finding, failOn string) error {
	min := map[string]int{"error": 3, "warning": 2, "note": 1}[failOn]
	n := 0
	for _, f := range fs {
		if f.RuleID == "PIT000" || (failOn != "never" && stewards.LevelRank(f.Level) >= min) {
			n++
		}
	}
	if n == 0 {
		return nil
	}
	return &ExitError{Code: 1, Err: fmt.Errorf("pit stewards: %d findings at or above the level, or a file that cannot be read", n)}
}
