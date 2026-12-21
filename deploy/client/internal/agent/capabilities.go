// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"minzo.dev/minzo/internal/agent/executor"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/version"
)

// tools are the programs reported as capabilities when found on PATH, with their path (R23);
// bash comes from the resolver BashScript@1 uses.
var tools = []string{"git", "sh", "pwsh", "powershell", "python3", "python", "docker", "node", "npm",
	"java", "dotnet", "go", "make", "curl", "tar", "zip", "unzip", "psql", "cmd", "cmake", "ant", "pod"}

// OSName is the Agent.OS value: Linux, Windows or Darwin (macOS).
func OSName() string {
	switch runtime.GOOS {
	case "linux":
		return "Linux"
	case "windows":
		return "Windows"
	case "darwin":
		return "Darwin"
	}
	return runtime.GOOS
}

// Arch is the Agent.OSArchitecture value: X64 or ARM64.
func Arch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "X64"
	case "arm64":
		return "ARM64"
	}
	return strings.ToUpper(runtime.GOARCH)
}

// ipAddress is the machine's own IPv4 address: the one it uses on its default route, which tells
// apart servers that share a host name and passes over the bridges Docker and Hyper-V add. Dialing
// UDP only looks the route up, it sends nothing; 192.0.2.1 is reserved for documentation. A machine
// with no default route gives its first address, and one with no IPv4 gives "".
func ipAddress() string {
	if c, err := net.Dial("udp4", "192.0.2.1:9"); err == nil {
		defer c.Close()
		return c.LocalAddr().(*net.UDPAddr).IP.String()
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsGlobalUnicast() {
			return n.IP.String()
		}
	}
	return ""
}

// Capabilities detects the system capabilities of agent name with its tags and lays user over them; a user
// value replaces a detected one whose name differs only in case.
func Capabilities(name string, tags []string, user map[string]string) map[string]string {
	host, _ := os.Hostname()
	caps := map[string]string{
		"Agent.Name":                     name,
		"Agent.OS":                       OSName(),
		"Agent.OSArchitecture":           Arch(),
		"Agent.Version":                  version.Version,
		protocol.CapabilityComputerName:  host,
		protocol.CapabilityFileArtifacts: "true",
	}
	if ip := ipAddress(); ip != "" {
		caps["Agent.IPAddress"] = ip
	}
	if len(tags) > 0 {
		caps["Agent.Tags"] = strings.Join(tags, ",")
	}
	for _, t := range tools {
		if p, err := exec.LookPath(t); err == nil {
			caps[t] = p
		}
	}
	if p, err := executor.BashPath(); err == nil {
		caps["bash"] = p
	}
	// Container jobs run on Linux with the docker CLI (ADR 0030); the compiler demands this.
	if caps["docker"] != "" && runtime.GOOS == "linux" {
		caps[protocol.CapabilityContainerJobs] = "true"
	}
	// The automatic demands of the build tasks: Maven's program is mvn, Node.js's is node, and on
	// Windows MSBuild, Visual Studio and SqlPackage live in install folders rather than on PATH;
	// on macOS xcode is the developer folder of the selected Xcode.
	for name, prog := range map[string]string{"maven": "mvn", "node.js": "node"} {
		if p, err := exec.LookPath(prog); err == nil {
			caps[name] = p
		}
	}
	for name, p := range map[string]string{"msbuild": executor.MSBuildPath(), "visualstudio": executor.VisualStudioPath(),
		"sqlpackage": executor.SqlPackagePath(), "xcode": executor.XcodePath()} {
		if p != "" {
			caps[name] = p
		}
	}
	for k, v := range user {
		for d := range caps {
			if strings.EqualFold(d, k) {
				delete(caps, d)
			}
		}
		caps[k] = v
	}
	return caps
}
