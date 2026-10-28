// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/batikair/pipelines/internal/protocol"
)

func init() { taskRunners["CoveragePublish@1"] = runCoveragePublish }

// runCoveragePublish sums the line and branch counts of the Cobertura and JaCoCo reports that
// summaryFileLocation matches, publishes the reports as an artifact of the run, and sends the
// summary to the run's Tests tab (docs/tasks/CoveragePublish.md). A report that does not read is
// a warning and is left out.
// shortcut: no HTML report is built and reports are summed, not merged by source file, so a file
// two reports cover counts twice; merge per file and render a report when the Tests tab shows
// coverage by file (TD-159)
func runCoveragePublish(ctx context.Context, s *stepRun) (string, error) {
	files, err := globFind(s.workDir, s.inputs["summaryFileLocation"], false, true)
	if err != nil {
		return "", err
	}
	var sum coverage
	var read, formats []string
	for _, p := range files {
		c, err := parseCoverageFile(p)
		if err != nil {
			s.warn(fmt.Sprintf("the coverage report %s was left out: %v", p, err))
			continue
		}
		read = append(read, p)
		if !slices.Contains(formats, c.format) {
			formats = append(formats, c.format)
		}
		sum.linesCovered += c.linesCovered
		sum.linesTotal += c.linesTotal
		sum.branchesCovered += c.branchesCovered
		sum.branchesTotal += c.branchesTotal
	}
	if sum.linesTotal == 0 && sum.branchesTotal == 0 {
		msg := "no coverage data to publish: no file matches summaryFileLocation, or the reports that match count no lines"
		if boolInput(s, "failIfCoverageEmpty", false) {
			return "", fmt.Errorf("%s, and failIfCoverageEmpty is set", msg)
		}
		s.warn(msg)
		return protocol.Succeeded, nil
	}
	if s.inputs["pathToSources"] != "" {
		s.log("pathToSources is not read: the summary needs no source files")
	}
	name := fmt.Sprintf("Coverage_%d_%d_%s", s.j.msg.DispatchID, s.step.Seq, reportKey()[:8])
	if err := s.publishFiles(ctx, read, name); err != nil {
		return "", fmt.Errorf("publish the coverage reports: %w", err)
	}
	c := &protocol.CoverageSummary{Format: strings.Join(formats, " + "), Files: len(read), LinesCovered: sum.linesCovered,
		LinesTotal: sum.linesTotal, BranchesCovered: sum.branchesCovered, BranchesTotal: sum.branchesTotal, Artifact: name}
	if err := s.postTestReport(ctx, protocol.TestReport{Coverage: c}); err != nil {
		return "", fmt.Errorf("publish the coverage summary: %w", err)
	}
	s.log(fmt.Sprintf("Published the coverage of %d reports: lines %s, branches %s", len(read),
		ratio(c.LinesCovered, c.LinesTotal), ratio(c.BranchesCovered, c.BranchesTotal)))
	return protocol.Succeeded, nil
}

// ratio is "n of total (p%)".
func ratio(n, total int64) string {
	if total == 0 {
		return "0 of 0"
	}
	return fmt.Sprintf("%d of %d (%.1f%%)", n, total, 100*float64(n)/float64(total))
}
