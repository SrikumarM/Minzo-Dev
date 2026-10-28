// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// MySqlScriptRun@1 (docs/tasks/MySqlScriptRun.md, ADR 0028). The password goes to the mysql
// client in an option file in Agent.TempDirectory, read with --defaults-extra-file and deleted
// when the client ends, never on its command line.
func init() {
	taskRunners["MySqlScriptRun@1"] = runMySqlScriptRun
}

// runMySqlScriptRun runs mysql -e "source <script>", for SqlFile or for SqlInline written to a
// temporary file.
func runMySqlScriptRun(_ context.Context, s *stepRun) (string, error) {
	var script string
	if strings.EqualFold(inputOr(s, "TaskNameSelector", "SqlTaskFile"), "InlineSqlTask") {
		if strings.TrimSpace(s.inputs["SqlInline"]) == "" {
			return "", errors.New("the input SqlInline is required when TaskNameSelector = InlineSqlTask")
		}
		f, err := writeScript(s, ".sql", s.inputs["SqlInline"])
		if err != nil {
			return "", err
		}
		defer os.Remove(f)
		script = f
	} else {
		f, err := inputPath(s, "SqlFile")
		if err != nil {
			return "", err
		}
		script = f
	}
	user := s.inputs["SqlUsername"]
	if user == "" {
		return "", errors.New("the input SqlUsername is required")
	}
	pass := s.inputs["SqlPassword"]
	s.m.Add(pass)
	extra, err := splitArgs(s.inputs["SqlAdditionalArguments"])
	if err != nil {
		return "", err
	}
	mysql, err := stepLookPath(s, "mysql")
	if err != nil {
		return "", err
	}
	opt, err := writeTemp(s.temp, "mysql-*.cnf", []byte("[client]\npassword="+
		`"`+strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(pass)+`"`+"\n"))
	if err != nil {
		return "", fmt.Errorf("write the mysql option file: %w", err)
	}
	defer os.Remove(opt)
	// --defaults-extra-file must come first.
	argv := []string{mysql, "--defaults-extra-file=" + opt, "-h", inputOr(s, "ServerName", "localhost"), "-u", user}
	if db := s.inputs["DatabaseName"]; db != "" {
		argv = append(argv, "-D", db)
	}
	// The client reads a backslash in a command as an escape, so the path uses forward slashes.
	argv = append(append(argv, extra...), "-e", "source "+filepath.ToSlash(script))
	return runCLI(s, argv, s.workDir, s.env)
}
