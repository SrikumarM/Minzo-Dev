// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/diag"
)

func TestCheckInputs(t *testing.T) {
	c := load(t)
	// Input i is written on line i+1: its key at column 1, its value at column 5. The step is
	// at 9:1.
	tests := []struct {
		task    string
		in      []string // name=value
		aliases []string
		want    []string // name=value after canonicalising
		diags   []string // line:col: message
	}{
		{
			task: "ArtifactDownload@1",
			in:   []string{"source=current"},
			want: []string{"buildType=current"},
		},
		{
			task:  "ArtifactDownload@1",
			in:    []string{"source=current", "buildType=specific"},
			want:  []string{"buildType=current"},
			diags: []string{"2:1: input 'buildType' sets 'buildType', which is already set"},
		},
		{
			task:  "ArtifactDownload@1",
			in:    []string{"path=a", "DownloadPath=b"},
			want:  []string{"targetPath=a"},
			diags: []string{"2:1: input 'DownloadPath' sets 'targetPath', which is already set"},
		},
		{
			task:    "ArtifactDownload@1",
			in:      []string{"buildType=API"},
			aliases: []string{"api"},
			want:    []string{"buildType=API"},
		},
		{
			task:  "ArtifactDownload@1",
			in:    []string{"buildType=api"},
			want:  []string{"buildType=api"},
			diags: []string{"1:5: input 'buildType' must be one of current, specific, or a resources.pipelines alias not 'api'"},
		},
		{
			task: "ArtifactDownload@1",
			in:   []string{"buildType=$(x)", "allowFailedBuilds=$(fail)"},
			want: []string{"buildType=$(x)", "allowFailedBuilds=$(fail)"},
		},
		{
			task:  "ArtifactDownload@1",
			in:    []string{"downloadPth=a"},
			diags: []string{"1:1: unknown input 'downloadPth' for task 'ArtifactDownload@1'; did you mean 'targetPath'?"},
		},
		{
			task:  "FileArchive@1",
			in:    []string{"archiveType=7z"},
			want:  []string{"archiveType=7z"},
			diags: []string{"1:5: value '7z' of input 'archiveType' is not supported: 7z archives are not supported in v1"},
		},
		{
			task: "FileArchive@1",
			in:   []string{"archiveType=TAR", "includeRootFolder=True"},
			want: []string{"archiveType=TAR", "includeRootFolder=True"},
		},
		{
			task:  "FileArchive@1",
			in:    []string{"archiveType=rar"},
			want:  []string{"archiveType=rar"},
			diags: []string{"1:5: input 'archiveType' must be one of zip, 7z, tar, wim not 'rar'"},
		},
		{
			task:  "FileArchive@1",
			in:    []string{"sevenZipCompression=fast"},
			want:  []string{"sevenZipCompression=fast"},
			diags: []string{"1:1: input 'sevenZipCompression' of task 'FileArchive@1' is not supported: 7z archives are not supported in v1"},
		},
		{
			task:  "FileArchive@1",
			in:    []string{"includeRootFolder=yes"},
			want:  []string{"includeRootFolder=yes"},
			diags: []string{"1:5: input 'includeRootFolder' must be one of true, false not 'yes'"},
		},
		{
			task: "FileCopy@1",
			in:   []string{"sourceFolde=src", "targetfolder=out"},
			want: []string{"TargetFolder=out"},
			diags: []string{
				"1:1: unknown input 'sourceFolde' for task 'FileCopy@1'; did you mean 'SourceFolder'?",
			},
		},
		{
			task:  "FileCopy@1",
			in:    []string{"SourceFolder=src"},
			want:  []string{"SourceFolder=src"},
			diags: []string{"9:1: task 'FileCopy@1' needs input 'TargetFolder'"},
		},
		{
			task:  "FileCopy@1",
			in:    []string{"SourceFolder=src", "TargetFolder="},
			want:  []string{"SourceFolder=src", "TargetFolder="},
			diags: []string{"9:1: task 'FileCopy@1' needs input 'TargetFolder'"},
		},
		{
			task: "Wait@1", // delayForMinutes is required but has a default
		},
		{ // AE8
			task:  "ComposeServices@1",
			in:    []string{"action=Run a specific service"},
			want:  []string{"action=Run a specific service"},
			diags: []string{"9:1: task 'ComposeServices' needs input 'serviceName' when action = Run a specific service"},
		},
		{
			task: "ComposeServices@1",
			in:   []string{"action=Run a specific service", "serviceName=web"},
			want: []string{"action=Run a specific service", "serviceName=web"},
		},
		{ // AE8: a condition that reads a macro is left to run time.
			task: "ComposeServices@1",
			in:   []string{"action=$(act)"},
			want: []string{"action=$(act)"},
		},
		{ // The default action is "Run a Docker Compose command".
			task:  "ComposeServices@1",
			in:    []string{"dockerComposeCommand="},
			want:  []string{"dockerComposeCommand="},
			diags: []string{"9:1: task 'ComposeServices' needs input 'dockerComposeCommand' when action = Run a Docker Compose command"},
		},
		{
			task:  "ComposeServices@1",
			in:    []string{"cloudConnection=c", "cloudContainerRegistry=r", "dockerComposeCommand=up"},
			want:  []string{"cloudConnection=c", "cloudContainerRegistry=r", "dockerComposeCommand=up"},
			diags: []string{"1:1: input 'cloudConnection' of task 'ComposeServices@1' is not supported: cloud connections are not supported until cloud provider adapters exist", "2:1: input 'cloudContainerRegistry' of task 'ComposeServices@1' is not supported: cloud connections are not supported until cloud provider adapters exist"},
		},
		{ // "url is empty" holds for ''.
			task:  "HttpRequest@1",
			in:    []string{"url="},
			want:  []string{"url="},
			diags: []string{"9:1: task 'HttpRequest' needs input 'serviceConnection' when connectionType = connectedServiceName and url is empty"},
		},
		{
			task: "HttpRequest@1",
			in:   []string{"url=https://example.com", "successCriteria=eq(root['status'], 'ok')"},
			want: []string{"url=https://example.com", "successCriteria=eq(root['status'], 'ok')"},
		},
		{
			task:  "HttpRequest@1",
			in:    []string{"serviceConnection=api", "waitForCompletion=true", "cloudServiceConnection=c"},
			want:  []string{"serviceConnection=api", "waitForCompletion=true", "cloudServiceConnection=c"},
			diags: []string{"2:5: value 'true' of input 'waitForCompletion' is not supported: waiting for the called service to report back is not supported in v1", "3:1: input 'cloudServiceConnection' of task 'HttpRequest@1' is not supported: cloud connections are not supported until cloud provider adapters exist"},
		},
		{
			task:  "IISSiteDeploy@1",
			in:    []string{"WebSiteName=web", "SetParametersFile=p.xml", "AdditionalArguments=-x"},
			want:  []string{"WebSiteName=web", "SetParametersFile=p.xml", "AdditionalArguments=-x"},
			diags: []string{"2:1: input 'SetParametersFile' of task 'IISSiteDeploy@1' is not supported: Web Deploy is not supported in v1", "3:1: input 'AdditionalArguments' of task 'IISSiteDeploy@1' is not supported: Web Deploy is not supported in v1"},
		},
		// IISSiteManage compiles for each IISDeploymentType with its minimal inputs.
		{task: "IISSiteManage@1", in: []string{"WebsiteName=web"}, want: []string{"WebsiteName=web"}},
		{
			task:  "IISSiteManage@1",
			in:    []string{"IISDeploymentType=IISWebsite"},
			want:  []string{"IISDeploymentType=IISWebsite"},
			diags: []string{"9:1: task 'IISSiteManage' needs input 'WebsiteName' when IISDeploymentType = IISWebsite and ActionIISWebsite = CreateOrUpdateWebsite"},
		},
		{
			task: "IISSiteManage@1",
			in:   []string{"IISDeploymentType=IISWebApplication", "ParentWebsiteNameForApplication=web", "VirtualPathForApplication=/app"},
			want: []string{"IISDeploymentType=IISWebApplication", "ParentWebsiteNameForApplication=web", "VirtualPathForApplication=/app"},
		},
		{
			task: "IISSiteManage@1",
			in:   []string{"IISDeploymentType=IISVirtualDirectory", "ParentWebsiteNameForVD=web", "VirtualPathForVD=/vd"},
			want: []string{"IISDeploymentType=IISVirtualDirectory", "ParentWebsiteNameForVD=web", "VirtualPathForVD=/vd"},
		},
		{
			task: "IISSiteManage@1",
			in:   []string{"IISDeploymentType=IISApplicationPool", "AppPoolName=pool"},
			want: []string{"IISDeploymentType=IISApplicationPool", "AppPoolName=pool"},
		},
		{
			task:  "IISSiteManage@1",
			in:    []string{"IISDeploymentType=IISApplicationPool", "ActionIISApplicationPool=RecycleAppPool"},
			want:  []string{"IISDeploymentType=IISApplicationPool", "ActionIISApplicationPool=RecycleAppPool"},
			diags: []string{"9:1: task 'IISSiteManage' needs input 'StartStopRecycleAppPoolName' when IISDeploymentType = IISApplicationPool and ActionIISApplicationPool = StartAppPool or StopAppPool or RecycleAppPool"},
		},
	}
	for _, tt := range tests {
		name := tt.task + " " + strings.Join(tt.in, " ")
		task, err := c.Resolve(tt.task)
		if err != nil {
			t.Fatal(err)
		}
		var in []InputValue
		for i, s := range tt.in {
			k, v, _ := strings.Cut(s, "=")
			in = append(in, InputValue{Name: k, Value: v, KeyPos: diag.Pos{Line: i + 1, Col: 1}, ValuePos: diag.Pos{Line: i + 1, Col: 5}})
		}
		var l diag.List
		var got, diags []string
		for _, v := range task.CheckInputs(in, diag.Pos{Line: 9, Col: 1}, tt.aliases, &l) {
			got = append(got, v.Name+"="+v.Value)
		}
		for _, d := range l.Items() {
			diags = append(diags, fmt.Sprintf("%d:%d: %s", d.Line, d.Col, d.Message))
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: inputs = %q, want %q", name, got, tt.want)
		}
		if !reflect.DeepEqual(diags, tt.diags) {
			t.Errorf("%s: diagnostics = %q, want %q", name, diags, tt.diags)
		}
	}
}
