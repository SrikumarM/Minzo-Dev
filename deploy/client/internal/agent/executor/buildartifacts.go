// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/batikair/pipelines/internal/protocol"
)

// BuildArtifactPublish@1 and BuildArtifactDownload@1 are the older input sets of the artifact
// tasks (docs/tasks/BuildArtifactPublish.md, BuildArtifactDownload.md). Each reads its inputs
// and runs the publish or download of ArtifactPublish@1 and ArtifactDownload@1, with the same
// object store, sha256 checks and retries.

// runBuildArtifactPublish publishes PathtoPublish as ArtifactName, failing when the packed
// archive is larger than MaxArtifactSize. StoreAsTar changes nothing: the archive is always a
// tar.gz.
func runBuildArtifactPublish(ctx context.Context, s *stepRun) (string, error) {
	limit, err := strconv.ParseInt(inputOr(s, "MaxArtifactSize", "0"), 10, 64)
	if err != nil || limit < 0 {
		return "", errors.New("the input MaxArtifactSize must be 0 or a whole number of bytes")
	}
	name := inputOr(s, "ArtifactName", "drop")
	if err := protocol.ArtifactNameError(name); err != nil {
		return "", err
	}
	return s.publishArtifact(ctx, s.underWorkDir(inputOr(s, "PathtoPublish", "$(Build.ArtifactStagingDirectory)")), name, nil, limit)
}

// runBuildArtifactDownload picks the source run as ArtifactDownload@1 does, then puts each
// artifact in <downloadPath>/<artifact>. downloadType single takes artifactName; specific takes
// every artifact, and its itemPattern paths start with the artifact name. Each archive is checked
// entry by entry before anything is extracted, which is what checkDownloadedFiles asks for; the
// agent's own retry policy and one file at a time stand in for retryDownloadCount and
// parallelizationLimit.
func runBuildArtifactDownload(ctx context.Context, s *stepRun) (string, error) {
	in := s.inputs
	single := !strings.EqualFold(in["downloadType"], "specific")
	req := protocol.ResolveRequest{DispatchID: s.j.msg.DispatchID, BuildType: cmp.Or(in["buildType"], "current"),
		Project: in["project"], Definition: in["pipeline"],
		SpecificBuildWithTriggering: boolInput(s, "specificBuildWithTriggering", false),
		BuildVersionToDownload:      cmp.Or(in["buildVersionToDownload"], "latest"), BranchName: cmp.Or(in["branchName"], "refs/heads/master"),
		PipelineID: in["buildId"], Tags: in["tags"],
		AllowPartiallySucceededBuilds: boolInput(s, "allowPartiallySucceededBuilds", false)}
	if single {
		if req.Artifact = in["artifactName"]; req.Artifact == "" {
			return "", errors.New("the input artifactName is required when downloadType = single")
		}
	}
	var res protocol.ResolveResponse
	if err := s.try(ctx, "Picking the source run", func(ctx context.Context) (err error) {
		res, err = s.j.cfg.Client.Resolve(ctx, s.jobToken, req)
		return err
	}); err != nil {
		return "", fmt.Errorf("pick the run to download from: %w", err)
	}
	run := strconv.FormatInt(res.RunID, 10)
	s.setOutput("BuildNumber", run)
	if len(res.Artifacts) == 0 {
		if single {
			return "", fmt.Errorf("run %s has no artifact %s", run, req.Artifact)
		}
		return "", fmt.Errorf("run %s has no artifacts", run)
	}
	base := s.underWorkDir(inputOr(s, "downloadPath", "$(System.ArtifactsDirectory)"))
	if boolInput(s, "cleanDestinationFolder", false) {
		if err := cleanFolder(s, base); err != nil {
			return "", err
		}
	}
	pattern := newItemPattern(cmp.Or(in["itemPattern"], "**"))
	for _, a := range res.Artifacts {
		if err := protocol.ArtifactNameError(a.Name); err != nil {
			return "", err
		}
		keep := pattern.keep
		if !single {
			keep = func(p string) bool { return pattern.keep(a.Name + "/" + p) }
		}
		if err := s.downloadArtifact(ctx, res.RunID, a, base, a.Name, false, keep); err != nil {
			return "", err
		}
		if boolInput(s, "extractTars", false) {
			if err := extractTars(ctx, s, filepath.Join(base, a.Name)); err != nil {
				return "", err
			}
		}
	}
	return protocol.Succeeded, nil
}

// extractTars unpacks each .tar file under dir into the folder that holds it, overwriting what is
// there, so the Unix modes a tar kept come back. The .tar files stay.
func extractTars(ctx context.Context, s *stepRun, dir string) error {
	var tars []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() && strings.EqualFold(filepath.Ext(p), ".tar") {
			tars = append(tars, p)
		}
		return err
	})
	if err != nil {
		return err
	}
	for _, t := range tars {
		root, err := os.OpenRoot(filepath.Dir(t))
		if err != nil {
			return err
		}
		n, err := extractInto(ctx, s, t, root, true)
		root.Close()
		if err != nil {
			return fmt.Errorf("extract %s: %w", t, err)
		}
		s.log(fmt.Sprintf("Extracted %d files from %s", n, t))
	}
	return nil
}
