// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"fmt"

	"github.com/batikair/pipelines/internal/protocol"
)

func init() { taskRunners["TestResultsPublish@1"] = runTestResultsPublish }

// runTestResultsPublish publishes the result files testResultsFiles matches under searchFolder
// to the run's Tests tab (docs/tasks/TestResultsPublish.md).
func runTestResultsPublish(ctx context.Context, s *stepRun) (string, error) {
	dir := s.underWorkDir(inputOr(s, "searchFolder", "$(System.DefaultWorkingDirectory)"))
	files, err := globFind(dir, inputOr(s, "testResultsFiles", "**/TEST-*.xml"), false, true)
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		msg := "no test result file under " + dir + " matches testResultsFiles"
		if boolInput(s, "failTaskOnMissingResultsFile", false) {
			return "", fmt.Errorf("%s, and failTaskOnMissingResultsFile is set", msg)
		}
		s.warn(msg + ", so nothing was published")
		return protocol.Succeeded, nil
	}
	t, err := s.publishTests(ctx, testResults{Format: inputOr(s, "testResultsFormat", "JUnit"), Files: files,
		RunTitle: s.inputs["testRunTitle"], Merge: boolInput(s, "mergeTestResults", false), Platform: s.inputs["buildPlatform"],
		Configuration: s.inputs["buildConfiguration"], Attach: boolInput(s, "publishRunAttachments", true)})
	if err != nil {
		if boolInput(s, "failTaskOnFailureToPublishResults", false) {
			return "", fmt.Errorf("publish the test results: %w", err)
		}
		s.warn("the test results were not published: " + err.Error())
	}
	if t.failed > 0 && boolInput(s, "failTaskOnFailedTests", false) {
		s.addIssue(protocol.Issue{Type: protocol.IssueError, Message: fmt.Sprintf("%d tests failed, and failTaskOnFailedTests is set", t.failed)})
		return protocol.Failed, nil
	}
	return protocol.Succeeded, nil
}
