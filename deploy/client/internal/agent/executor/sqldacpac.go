// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// SqlDacpacDeploy@1 of the sixth Tier 2 batch (docs/tasks/SqlDacpacDeploy.md, ADR 0028): a DACPAC
// through SqlPackage, or SQL through Invoke-Sqlcmd in PowerShell.
func init() {
	taskRunners["SqlDacpacDeploy@1"] = runSqlDacpacDeploy
}

func runSqlDacpacDeploy(_ context.Context, s *stepRun) (string, error) {
	if p := s.inputs["SqlPassword"]; p != "" && sqlLogin(s) {
		s.m.Add(p)
	}
	switch pick(cmp.Or(s.inputs["TaskType"], "dacpac"), "dacpac", "sqlQuery", "sqlInline") {
	case "dacpac":
		found, err := globFind(s.workDir, s.inputs["DacpacFile"], false, false)
		if err != nil {
			return "", err
		}
		if len(found) != 1 {
			return "", fmt.Errorf("DacpacFile %s matches %d files: it must match exactly one", s.inputs["DacpacFile"], len(found))
		}
		exe, err := sqlPackage(s)
		if err != nil {
			return "", err
		}
		argv, profile, err := sqlPackageArgs(s, exe, found[0])
		if profile != "" {
			defer os.Remove(profile)
		}
		if err != nil {
			return "", err
		}
		return runCLI(s, argv, s.workDir, s.env)
	case "sqlQuery":
		p, err := inputPath(s, "SqlFile")
		if err != nil {
			return "", err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return "", fmt.Errorf("the SQL file cannot be read: %w", err)
		}
		return runSqlcmd(s, sqlText(b))
	case "sqlInline":
		return runSqlcmd(s, s.inputs["InlineSql"])
	}
	return "", fmt.Errorf("the input TaskType is %q: use dacpac, sqlQuery or sqlInline", s.inputs["TaskType"])
}

func sqlLogin(s *stepRun) bool {
	return strings.EqualFold(s.inputs["AuthScheme"], "sqlServerAuthentication")
}

// sqlPackageArgs is the SqlPackage command line that publishes dacpac to the target the inputs
// name. A target connection string or SQL login never goes on the command line, where any other
// user of the machine could read it from the process list while the step runs. It travels in a
// 0600 publish profile instead, merged into the user's profile when one is given, because
// SqlPackage takes a single /Profile. Only a Windows-auth server, which carries no secret, and a
// bare publish profile stay on the command line. profile is the file written, "" for none.
func sqlPackageArgs(s *stepRun, exe, dacpac string) (argv []string, profile string, err error) {
	in := s.inputs
	a := []string{exe, "/Action:Publish", "/SourceFile:" + dacpac}
	userProfile := ""
	if p := in["PublishProfile"]; p != "" {
		userProfile = s.underWorkDir(p)
	}
	var conn, profileDB string
	switch pick(cmp.Or(in["TargetMethod"], "server"), "server", "connectionString", "publishProfile") {
	case "connectionString":
		if in["ConnectionString"] == "" {
			return nil, "", errors.New("the input ConnectionString is required when TargetMethod = connectionString")
		}
		// A connection string usually holds a password, so the whole of it is masked.
		s.m.Add(in["ConnectionString"])
		conn = in["ConnectionString"]
	case "publishProfile":
		if in["PublishProfile"] == "" {
			return nil, "", errors.New("the input PublishProfile is required when TargetMethod = publishProfile")
		}
	default:
		if sqlLogin(s) {
			conn = sqlConnString(cmp.Or(in["ServerName"], "localhost"), in["DatabaseName"], in["SqlUsername"], in["SqlPassword"])
			profileDB = in["DatabaseName"]
		} else {
			a = append(a, "/TargetServerName:"+cmp.Or(in["ServerName"], "localhost"), "/TargetDatabaseName:"+in["DatabaseName"])
		}
	}
	switch {
	case conn != "":
		if profile, err = writeSqlProfile(s, conn, profileDB, userProfile); err != nil {
			return nil, "", err
		}
		a = append(a, "/Profile:"+profile)
	case userProfile != "":
		a = append(a, "/Profile:"+userProfile)
	}
	extra, err := splitArgs(in["AdditionalArguments"])
	return append(a, extra...), profile, err
}

// sqlConnString is an ADO.NET connection string for SQL Server authentication against server/db.
func sqlConnString(server, db, user, pass string) string {
	return "Data Source=" + sqlConnValue(server) + ";Initial Catalog=" + sqlConnValue(db) +
		";User ID=" + sqlConnValue(user) + ";Password=" + sqlConnValue(pass)
}

// sqlConnValue quotes v for a connection string: a value with a quote, a semicolon, an equals sign
// or an edge space is wrapped in double quotes, each inner double quote doubled, so a password
// survives whatever it holds.
func sqlConnValue(v string) string {
	if strings.ContainsAny(v, `"';=`) || v != strings.TrimSpace(v) {
		return `"` + strings.ReplaceAll(v, `"`, `""`) + `"`
	}
	return v
}

var (
	sqlProfileDecl = regexp.MustCompile(`(?is)^\s*<\?xml.*?\?>\s*`)
	sqlProfileConn = regexp.MustCompile(`(?is)\s*<TargetConnectionString\b(?:[^>]*/>|[^>]*>.*?</TargetConnectionString>)`)
	sqlProfileDB   = regexp.MustCompile(`(?is)\s*<TargetDatabaseName\b(?:[^>]*/>|[^>]*>.*?</TargetDatabaseName>)`)
)

// writeSqlProfile writes a 0600 SqlPackage publish profile in Agent.TempDirectory that sets the
// target connection string, and the database name when db is set, and returns its path. When
// userProfile is a path, its contents are merged in, its own TargetConnectionString (and
// TargetDatabaseName, when db is set) removed first so one definition is left and precedence never
// arises. The caller deletes the file when the step ends.
func writeSqlProfile(s *stepRun, conn, db, userProfile string) (string, error) {
	var set strings.Builder
	set.WriteString("  <PropertyGroup>\n    <TargetConnectionString>" + xmlAttr(conn) + "</TargetConnectionString>\n")
	if db != "" {
		set.WriteString("    <TargetDatabaseName>" + xmlAttr(db) + "</TargetDatabaseName>\n")
	}
	set.WriteString("  </PropertyGroup>\n")

	var doc string
	if userProfile == "" {
		doc = `<?xml version="1.0" encoding="utf-8"?>` + "\n" +
			`<Project ToolsVersion="Current" xmlns="http://schemas.microsoft.com/developer/msbuild/2003">` + "\n" +
			set.String() + "</Project>\n"
	} else {
		b, err := os.ReadFile(userProfile)
		if err != nil {
			return "", fmt.Errorf("the publish profile cannot be read: %w", err)
		}
		// sqlText drops a BOM and decodes UTF-16, so the merged file is the utf-8 the new
		// declaration below promises.
		text := sqlProfileConn.ReplaceAllString(sqlProfileDecl.ReplaceAllString(sqlText(b), ""), "")
		if db != "" {
			text = sqlProfileDB.ReplaceAllString(text, "")
		}
		i := strings.LastIndex(text, "</Project>")
		if i < 0 {
			return "", fmt.Errorf("the publish profile %s has no </Project> element", userProfile)
		}
		doc = `<?xml version="1.0" encoding="utf-8"?>` + "\n" + text[:i] + "\n" + set.String() + "</Project>\n"
	}
	f, err := writeTemp(s.temp, "sqldacpac-*.xml", []byte(doc))
	if err != nil {
		return "", fmt.Errorf("write the publish profile: %w", err)
	}
	return f, nil
}

// sqlPackage is SqlPackage on the step's PATH, else the newest in the SQL Server DAC folders.
func sqlPackage(s *stepRun) (string, error) {
	if p, err := stepLookPath(s, "sqlpackage"); err == nil {
		return p, nil
	}
	if p := installedSqlPackage(); p != "" {
		return p, nil
	}
	return "", errors.New("SqlPackage is not on the agent's PATH or in a Microsoft SQL Server DAC folder: install SqlPackage")
}

// installedSqlPackage is the SqlPackage.exe of the newest <ProgramFiles>\Microsoft SQL
// Server\<nnn>\DAC\bin folder, "" when there is none.
// shortcut: SqlPackage is found on PATH and in the DAC folders only, not inside Visual Studio installs, add the vswhere lookup when an agent has only that copy (TD-153)
func installedSqlPackage() string {
	best, newest := "", -1
	for _, pf := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)")} {
		if pf == "" {
			continue
		}
		found, _ := filepath.Glob(filepath.Join(pf, "Microsoft SQL Server", "*", "DAC", "bin", "SqlPackage.exe"))
		for _, p := range found {
			if n, err := strconv.Atoi(filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(p))))); err == nil && n > newest {
				best, newest = p, n
			}
		}
	}
	return best
}

// SqlPackagePath is SqlPackage for the sqlpackage capability: on PATH, else the newest in the SQL
// Server DAC folders; "" when there is none.
func SqlPackagePath() string {
	if p, err := exec.LookPath("sqlpackage"); err == nil {
		return p
	}
	return installedSqlPackage()
}

// sqlText is the text of a .sql file, which SQL Server tools often save as UTF-16 or with a BOM.
func sqlText(b []byte) string {
	if len(b) >= 2 && b[0] == 0xff && b[1] == 0xfe {
		u := make([]uint16, (len(b)-2)/2)
		for i := range u {
			u[i] = uint16(b[2+2*i]) | uint16(b[3+2*i])<<8
		}
		return string(utf16.Decode(u))
	}
	return string(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")))
}

// runSqlcmd runs sql with Invoke-Sqlcmd against ServerName and DatabaseName. The SQL goes through
// a file so its GO batch separators work; the password goes through the environment so it is in
// no file.
func runSqlcmd(s *stepRun, sql string) (string, error) {
	in := s.inputs
	if boolInput(s, "ExecuteInTransaction", false) {
		lock := ""
		if boolInput(s, "ExclusiveLock", false) {
			if lock = in["AppLockName"]; lock == "" {
				return "", errors.New("the input AppLockName is required when ExclusiveLock = true")
			}
		}
		sql = sqlTransaction(sql, lock)
	}
	file, err := writeScript(s, ".sql", "\ufeff"+sql)
	if err != nil {
		return "", err
	}
	script, err := writeScript(s, ".ps1", "\ufeff"+sqlcmdScript(s, file))
	if err != nil {
		return "", err
	}
	env := s.env
	if sqlLogin(s) {
		env = append(slices.Clip(env), "SQL_TASK_PASSWORD="+in["SqlPassword"])
	}
	exe := "pwsh"
	if runtime.GOOS == "windows" {
		exe = "powershell.exe"
	}
	return runCLI(s, []string{exe, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Unrestricted", "-File", script}, s.workDir, env)
}

// sqlcmdScript is the PowerShell that runs the SQL file with Invoke-Sqlcmd. AdditionalArgumentsSql
// is PowerShell parameter text, so it is added as written.
func sqlcmdScript(s *stepRun, file string) string {
	in := s.inputs
	var b strings.Builder
	b.WriteString("$ErrorActionPreference = 'Stop'\n")
	fmt.Fprintf(&b, "$p = @{ ServerInstance = %s; Database = %s; InputFile = %s }\n",
		psQuote(cmp.Or(in["ServerName"], "localhost")), psQuote(in["DatabaseName"]), psQuote(file))
	if sqlLogin(s) {
		fmt.Fprintf(&b, "$p.Username = %s\n$p.Password = $env:SQL_TASK_PASSWORD\n", psQuote(in["SqlUsername"]))
	}
	b.WriteString("Invoke-Sqlcmd @p " + in["AdditionalArgumentsSql"] + "\n")
	return b.String()
}

// sqlTransaction wraps sql in one transaction that XACT_ABORT rolls back on the first error,
// holding the exclusive application lock lock until it ends when lock is set.
func sqlTransaction(sql, lock string) string {
	head := "SET XACT_ABORT ON;\nBEGIN TRANSACTION;\n"
	if lock != "" {
		head += "DECLARE @lock int;\nEXEC @lock = sp_getapplock @Resource = N'" + strings.ReplaceAll(lock, "'", "''") +
			"', @LockMode = 'Exclusive', @LockOwner = 'Transaction';\nIF @lock < 0 RAISERROR('the application lock was not granted', 16, 1);\n"
	}
	return head + "GO\n" + sql + "\nGO\nCOMMIT TRANSACTION;\n"
}
