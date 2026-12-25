// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"minzo.dev/minzo/internal/protocol"
)

// XcodeBuild@1 (docs/tasks/XcodeBuild.md, ADR 0028), built in batch macOS.
// shortcut: this file, applesign.go and the LaunchAgent were built without a Mac and are tested only
// against fake xcodebuild, xcpretty, security, openssl and launchctl programs; run them on a real
// Mac and add a macOS test runner before relying on them (TD-212)
func init() {
	taskRunners["XcodeBuild@1"] = runXcodeBuild
}

// shQuote quotes v for a POSIX shell.
func shQuote(v string) string { return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'" }

// XcodePath is the developer folder of the selected Xcode, for the xcode capability: what
// xcode-select -p prints when that folder holds xcodebuild. It is "" outside macOS and when only
// the Command Line Tools are selected.
func XcodePath() string {
	if appleOS != "darwin" {
		return ""
	}
	out, err := exec.Command("xcode-select", "-p").Output()
	dir := strings.TrimSpace(string(out))
	if err != nil || dir == "" {
		return ""
	}
	if _, err := os.Stat(filepath.Join(dir, "usr", "bin", "xcodebuild")); err != nil {
		return ""
	}
	return dir
}

// runXcodeBuild runs xcodebuild with the actions on the first workspace or project that
// xcWorkspacePath matches, through xcpretty when it is on PATH and wanted, publishes xcpretty's
// JUnit report on request, and with packageApp archives the scheme and exports the archive.
func runXcodeBuild(ctx context.Context, s *stepRun) (string, error) {
	if err := appleOnly("XcodeBuild@1"); err != nil {
		return "", err
	}
	env, err := xcodeEnv(s)
	if err != nil {
		return "", err
	}
	xcb, err := stepLookPath(s, "xcodebuild")
	if err != nil {
		return "", err
	}
	pattern := inputOr(s, "xcWorkspacePath", "**/*.xcodeproj/project.xcworkspace")
	found, err := globFind(s.workDir, pattern, true, false)
	if err != nil {
		return "", err
	}
	if len(found) == 0 {
		return "", fmt.Errorf("no workspace or project matches the input xcWorkspacePath %q", pattern)
	}
	if len(found) > 1 {
		s.warn(fmt.Sprintf("%d workspaces or projects match xcWorkspacePath; building %s", len(found), found[0]))
	}
	common := []string{xcb, "-workspace", found[0]}
	if strings.EqualFold(filepath.Ext(found[0]), ".xcodeproj") {
		common[1] = "-project"
	}
	scheme := s.inputs["scheme"]
	if scheme != "" {
		common = append(common, "-scheme", scheme)
	}
	config, sdk := macroInput(s, "configuration"), macroInput(s, "sdk")
	if config != "" {
		common = append(common, "-configuration", config)
	}
	if sdk != "" {
		common = append(common, "-sdk", sdk)
	}
	sign, err := xcodeSigning(s)
	if err != nil {
		return "", err
	}
	dests, err := xcodeDestinations(s)
	if err != nil {
		return "", err
	}
	actions, err := splitArgs(inputOr(s, "actions", "build"))
	if err != nil {
		return "", err
	}
	extra, err := splitArgs(s.inputs["args"])
	if err != nil {
		return "", err
	}
	var pretty []string
	if boolInput(s, "useXcpretty", true) {
		p, err := stepLookPath(s, "xcpretty")
		if err != nil {
			s.warn("xcpretty is not on the agent's PATH, so the output of xcodebuild is shown as it is")
		} else {
			args, err := splitArgs(s.inputs["xcprettyArgs"])
			if err != nil {
				return "", err
			}
			pretty = append([]string{p}, args...)
		}
	}
	publish := boolInput(s, "publishJUnitResults", false)
	main, junit := pretty, ""
	if publish && pretty != nil {
		junit = filepath.Join(s.temp, fmt.Sprintf("xcpretty-junit-%d.xml", s.step.Seq))
		os.Remove(junit) // left by an earlier attempt
		main = append(slices.Clip(pretty), "--report", "junit", "--output", junit)
	}
	dir := dirInput(s, "workingDirectory")
	res, err := xcodebuildPiped(s, slices.Concat(common, actions, dests, sign, extra), dir, env, main)
	if publish {
		if _, serr := os.Stat(junit); junit == "" || serr != nil {
			s.warn("publishJUnitResults needs the JUnit report of xcpretty, and there is none, so no test results were published")
		} else if perr := s.publishTestResults(ctx, testResults{Format: "JUnit", Files: []string{junit}, RunTitle: s.inputs["testRunTitle"]}); perr != nil {
			s.warn("the test results were not published: " + perr.Error())
		}
	}
	if err != nil || res != protocol.Succeeded || !boolInput(s, "packageApp", false) {
		return res, err
	}

	if scheme == "" {
		return "", errors.New("packageApp needs the input scheme")
	}
	archive := dir
	if a := s.inputs["archivePath"]; a != "" {
		archive = s.underWorkDir(a)
	}
	if !strings.EqualFold(filepath.Ext(archive), ".xcarchive") {
		archive = filepath.Join(archive, scheme+".xcarchive")
	}
	if res, err := xcodebuildPiped(s, slices.Concat(common, []string{"archive", "-archivePath", archive}, sign, extra), dir, env, pretty); err != nil || res != protocol.Succeeded {
		return res, err
	}
	plist, err := exportOptions(ctx, s, archive, env)
	if err != nil {
		return "", err
	}
	exportPath := s.inputs["exportPath"]
	if exportPath == "" || strings.Contains(exportPath, "$(") {
		exportPath = filepath.Join("output", sdk, config)
	}
	exportArgs, err := splitArgs(s.inputs["exportArgs"])
	if err != nil {
		return "", err
	}
	return xcodebuildPiped(s, append([]string{xcb, "-exportArchive", "-archivePath", archive, "-exportPath", s.underWorkDir(exportPath),
		"-exportOptionsPlist", plist}, exportArgs...), dir, env, pretty)
}

// xcodebuildPiped runs argv, piped through the xcpretty command line pretty when it is set. bash's
// pipefail keeps a failing xcodebuild failing the step although xcpretty ends well.
func xcodebuildPiped(s *stepRun, argv []string, dir string, env []string, pretty []string) (string, error) {
	if pretty == nil {
		return runCLI(s, argv, dir, env)
	}
	bash, err := stepLookPath(s, "bash")
	if err != nil {
		return "", err
	}
	s.command(slices.Concat(argv, []string{"|"}, pretty))
	quoted := make([]string, len(pretty))
	for i, a := range pretty {
		quoted[i] = shQuote(a)
	}
	return runScript(s, append([]string{bash, "-o", "pipefail", "-c", `"$@" | ` + strings.Join(quoted, " "), "xcodebuild"}, argv...), dir, env, "", false)
}

// xcodeEnv is the step's environment with DEVELOPER_DIR set to the Xcode xcodeVersion asks for:
// xcodeDeveloperDir for specifyPath, the folder in XCODE_<version>_DEVELOPER_DIR for a version.
func xcodeEnv(s *stepRun) ([]string, error) {
	var dir string
	switch v := pick(inputOr(s, "xcodeVersion", "default"), "default", "specifyPath"); v {
	case "default":
		return s.env, nil
	case "specifyPath":
		if dir = s.inputs["xcodeDeveloperDir"]; dir == "" {
			return nil, errors.New("the input xcodeDeveloperDir is required when xcodeVersion = specifyPath")
		}
	default:
		if dir = envValue(s.env, "XCODE_"+v+"_DEVELOPER_DIR"); dir == "" {
			return nil, fmt.Errorf("Xcode %s is not set up on this agent: set XCODE_%s_DEVELOPER_DIR to its Developer folder, or use xcodeVersion: specifyPath", v, v)
		}
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("the Xcode developer folder %s does not exist", dir)
	}
	return append(slices.Clip(s.env), "DEVELOPER_DIR="+dir), nil
}

// macroInput is input name, "" when it is empty or still an unexpanded $(…) macro, such as the
// default $(SDK) when the pipeline has no SDK variable.
func macroInput(s *stepRun, name string) string {
	if v := strings.TrimSpace(s.inputs[name]); !strings.HasPrefix(v, "$(") {
		return v
	}
	return ""
}

// xcodeSigning is the build settings signingOption sets.
func xcodeSigning(s *stepRun) ([]string, error) {
	switch opt := pick(inputOr(s, "signingOption", "nosign"), "nosign", "default", "manual", "auto"); opt {
	case "nosign":
		return []string{"CODE_SIGNING_ALLOWED=NO"}, nil
	case "default":
		return nil, nil
	case "manual":
		out := []string{"CODE_SIGN_STYLE=Manual"}
		if v := s.inputs["signingIdentity"]; v != "" {
			out = append(out, "CODE_SIGN_IDENTITY="+v)
		}
		uuid := s.inputs["provisioningProfileUuid"]
		if uuid != "" {
			out = append(out, "PROVISIONING_PROFILE="+uuid)
		}
		if v := cmp.Or(s.inputs["provisioningProfileName"], uuid); v != "" {
			out = append(out, "PROVISIONING_PROFILE_SPECIFIER="+v)
		}
		return out, nil
	case "auto":
		out := []string{"CODE_SIGN_STYLE=Automatic"}
		if v := s.inputs["teamId"]; v != "" {
			out = append(out, "DEVELOPMENT_TEAM="+v)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("the input signingOption is %q: use nosign, default, manual or auto", opt)
	}
}

// udid is a device identifier, as opposed to a device name.
var udid = regexp.MustCompile(`^[0-9A-Fa-f-]{24,}$`)

// xcodeDestinations is a -destination pair for macOS, or for each simulator or device of the
// destination platform.
func xcodeDestinations(s *stepRun) ([]string, error) {
	platform := inputOr(s, "destinationPlatformOption", "default")
	switch platform {
	case "default":
		return nil, nil
	case "macOS":
		return []string{"-destination", "platform=macOS"}, nil
	case "custom":
		if platform = s.inputs["destinationPlatform"]; platform == "" {
			return nil, errors.New("the input destinationPlatform is required when destinationPlatformOption = custom")
		}
	}
	input, devices := "destinationSimulators", strings.EqualFold(s.inputs["destinationTypeOption"], "devices")
	if devices {
		input = "destinationDevices"
	}
	var out []string
	for _, d := range strings.Split(s.inputs[input], ",") {
		switch d = strings.TrimSpace(d); {
		case d == "":
		case !devices:
			out = append(out, "-destination", "platform="+platform+" Simulator,name="+d)
		case udid.MatchString(d):
			out = append(out, "-destination", "platform="+platform+",id="+d)
		default:
			out = append(out, "-destination", "platform="+platform+",name="+d)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("the input %s names none, and destinationPlatformOption is %s", input, platform)
	}
	return out, nil
}

// exportOptions is the export options plist for the archive: exportOptionsPlist, or one written
// from exportMethod and exportTeamId, or for auto from the provisioning profile in the archive.
// shortcut: auto reads only the main app's profile and specify maps no profiles, so an app with
// extensions signed by their own profiles needs exportOptions: plist; read every embedded profile
// when pipelines need it (TD-211)
func exportOptions(ctx context.Context, s *stepRun, archive string, env []string) (string, error) {
	var method, team, bundle, profile string
	switch mode := pick(inputOr(s, "exportOptions", "auto"), "auto", "plist", "specify"); mode {
	case "plist":
		return inputPath(s, "exportOptionsPlist")
	case "specify":
		method, team = inputOr(s, "exportMethod", "development"), s.inputs["exportTeamId"]
	case "auto":
		var found []string
		for _, p := range []string{"Products/Applications/*.app/embedded.mobileprovision", "Products/Applications/*.app/Contents/embedded.provisionprofile"} {
			m, _ := filepath.Glob(filepath.Join(archive, filepath.FromSlash(p)))
			found = append(found, m...)
		}
		if len(found) == 0 {
			return "", fmt.Errorf("exportOptions auto found no provisioning profile in the app of %s; use exportOptions: plist or specify", archive)
		}
		v, err := decodeProfile(ctx, s, env, found[0])
		if err != nil {
			return "", err
		}
		method = profileMethod(v, strings.HasSuffix(found[0], ".provisionprofile"))
		if ids, _ := v["TeamIdentifier"].([]any); len(ids) > 0 {
			team, _ = ids[0].(string)
		}
		if strings.EqualFold(s.inputs["signingOption"], "manual") {
			ent, _ := v["Entitlements"].(map[string]any)
			app, _ := ent["application-identifier"].(string)
			if app == "" {
				app, _ = ent["com.apple.application-identifier"].(string)
			}
			_, bundle, _ = strings.Cut(app, ".")
			profile, _ = v["Name"].(string)
		}
	default:
		return "", fmt.Errorf("the input exportOptions is %q: use auto, plist or specify", mode)
	}
	var b strings.Builder
	b.WriteString(plistHead + "<dict>\n")
	key := func(k, v string) { fmt.Fprintf(&b, "\t<key>%s</key>\n\t<string>%s</string>\n", k, xmlAttr(v)) }
	key("method", method)
	if team != "" {
		key("teamID", team)
	}
	if strings.EqualFold(s.inputs["signingOption"], "manual") {
		key("signingStyle", "manual")
	}
	if bundle != "" && profile != "" {
		fmt.Fprintf(&b, "\t<key>provisioningProfiles</key>\n\t<dict>\n\t\t<key>%s</key>\n\t\t<string>%s</string>\n\t</dict>\n", xmlAttr(bundle), xmlAttr(profile))
	}
	b.WriteString("</dict>\n</plist>\n")
	f, err := writeTemp(s.temp, "exportOptions-*.plist", []byte(b.String()))
	if err != nil {
		return "", fmt.Errorf("write the export options: %w", err)
	}
	return f, nil
}

// plistHead starts an XML property list.
const plistHead = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
`

// profileMethod is the export method a provisioning profile v is for: one for every device is
// enterprise (developer-id on macOS), one with devices development when it allows a debugger
// and ad-hoc when not, and one without devices the store.
func profileMethod(v map[string]any, mac bool) string {
	_, devices := v["ProvisionedDevices"]
	all, _ := v["ProvisionsAllDevices"].(bool)
	ent, _ := v["Entitlements"].(map[string]any)
	debug, _ := ent["get-task-allow"].(bool)
	if !debug {
		debug, _ = ent["com.apple.security.get-task-allow"].(bool)
	}
	switch {
	case all && mac:
		return "developer-id"
	case all:
		return "enterprise"
	case devices && (debug || mac):
		return "development"
	case devices:
		return "ad-hoc"
	}
	return "app-store"
}
