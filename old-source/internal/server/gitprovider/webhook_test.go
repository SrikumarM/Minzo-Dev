// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
)

// The GitHub test vector (docs.github.com, validating webhook deliveries).
const (
	vectorSecret = "It's a Secret to Everybody"
	vectorBody   = "Hello, World!"
	vectorSig    = "sha256=757107ea0eb2509fc211221cce984b8a37570b6d7586c22c46f4379c8b043e17"
)

func TestVerify(t *testing.T) {
	basicAuth := func(user, pass string) http.Header {
		r, _ := http.NewRequest(http.MethodPost, "/", nil)
		r.SetBasicAuth(user, pass)
		return r.Header
	}
	tests := []struct {
		name, kind   string
		header       http.Header
		body, secret string
		want         bool
	}{
		{"github vector", GitHub, http.Header{"X-Hub-Signature-256": {vectorSig}}, vectorBody, vectorSecret, true},
		{"github changed byte", GitHub, http.Header{"X-Hub-Signature-256": {vectorSig}}, "Hello, World?", vectorSecret, false},
		{"github no signature", GitHub, http.Header{}, vectorBody, vectorSecret, false},
		{"github other secret", GitHub, http.Header{"X-Hub-Signature-256": {vectorSig}}, vectorBody, "other", false},
		{"gitlab token", GitLab, http.Header{"X-Gitlab-Token": {"s3cret"}}, "", "s3cret", true},
		{"gitlab wrong token", GitLab, http.Header{"X-Gitlab-Token": {"s3creT"}}, "", "s3cret", false},
		{"ms-git-repos basic", MSGit, basicAuth("hook", "s3cret"), "", "s3cret", true},
		{"ms-git-repos wrong password", MSGit, basicAuth("hook", "nope"), "", "s3cret", false},
		{"ms-git-repos no auth", MSGit, http.Header{}, "", "s3cret", false},
		{"generic-git hmac", GenericGit, http.Header{"X-Signature-256": {vectorSig}}, vectorBody, vectorSecret, true},
		{"generic-git changed byte", GenericGit, http.Header{"X-Signature-256": {vectorSig}}, "Hello, World?", vectorSecret, false},
		{"generic-git github header", GenericGit, http.Header{"X-Hub-Signature-256": {vectorSig}}, vectorBody, vectorSecret, false},
		{"empty secret", GitLab, http.Header{"X-Gitlab-Token": {""}}, "", "", false},
		{"not a git kind", "registry", http.Header{"X-Gitlab-Token": {"s3cret"}}, "", "s3cret", false},
	}
	for _, tt := range tests {
		if got := Verify(tt.kind, tt.header, []byte(tt.body), []byte(tt.secret)); got != tt.want {
			t.Errorf("%s: Verify = %v, want %v", tt.name, got, tt.want)
		}
	}
	if !BodySigned(GitHub) || !BodySigned(GenericGit) || BodySigned(GitLab) || BodySigned(MSGit) {
		t.Error("BodySigned must hold for github and generic-git only")
	}
}

func fixture(t *testing.T, name string, replace ...string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return []byte(strings.NewReplacer(replace...).Replace(string(b)))
}

var (
	shaA = strings.Repeat("a", 40)
	shaB = strings.Repeat("b", 40)
	shaC = strings.Repeat("c", 40)
	shaD = strings.Repeat("d", 40)
)

func TestDeliveryID(t *testing.T) {
	tests := []struct {
		name, kind string
		header     http.Header
		body       []byte
		want       string
	}{
		{"github", GitHub, http.Header{"X-Github-Event": {"ping"}, "X-Github-Delivery": {"72d3162e"}}, []byte(`{}`), "72d3162e"},
		{"gitlab idempotency key", GitLab, http.Header{"X-Gitlab-Event": {"Note Hook"}, "Idempotency-Key": {"k1"}, "X-Gitlab-Event-Uuid": {"u1"}}, []byte(`{}`), "k1"},
		{"gitlab event uuid", GitLab, http.Header{"X-Gitlab-Event": {"Note Hook"}, "X-Gitlab-Event-Uuid": {"u1"}}, []byte(`{}`), "u1"},
		{"ms-git-repos payload id", MSGit, http.Header{}, fixture(t, "msgit-push.json"), "03c164c2-8912-4d5e-8009-3707d5f83734"},
		{"generic-git header", GenericGit, http.Header{"X-Delivery-Id": {"d-9"}}, fixture(t, "generic-git-push.json"), "d-9"},
		{"generic-git none", GenericGit, http.Header{}, fixture(t, "generic-git-push.json"), ""},
	}
	for _, tt := range tests {
		d, err := Parse(tt.kind, tt.header, tt.body)
		if err != nil || d.ID != tt.want {
			t.Errorf("%s: id %q, %v; want %q", tt.name, d.ID, err, tt.want)
		}
	}
}

func TestParse(t *testing.T) {
	ghPush := http.Header{"X-Github-Event": {"push"}}
	ghPull := http.Header{"X-Github-Event": {"pull_request"}}
	glPush := http.Header{"X-Gitlab-Event": {"Push Hook"}}
	glTag := http.Header{"X-Gitlab-Event": {"Tag Push Hook"}}
	glMerge := http.Header{"X-Gitlab-Event": {"Merge Request Hook"}}
	branch := func(repo, ref, before, after string) Change {
		return Change{Repository: repo, Kind: ChangeBranch, Ref: ref, Before: before, After: after}
	}
	pull := func(repo string, number int, before string, closed bool, p PullRequest) Change {
		p.Number = number
		return Change{Repository: repo, Kind: ChangePull, Before: before, Pull: p, Closed: closed}
	}
	login := PullRequest{Head: shaC, Source: "refs/heads/feature/login", Target: "refs/heads/main"}
	draft := login
	draft.Draft = true
	tests := []struct {
		name, kind string
		header     http.Header
		body       []byte
		want       []Change
	}{
		{"github push", GitHub, ghPush, fixture(t, "github-push.json"),
			[]Change{branch("acme/app", "refs/heads/main", shaA, shaB)}},
		{"github delete", GitHub, ghPush, fixture(t, "github-push-delete.json"),
			[]Change{{Repository: "acme/app", Kind: ChangeBranch, Ref: "refs/heads/old-feature", Before: shaA, Deleted: true}}},
		{"github tag", GitHub, ghPush, fixture(t, "github-push-tag.json"),
			[]Change{{Repository: "acme/app", Kind: ChangeTag, Ref: "refs/tags/v1.0", After: shaD}}},
		{"github synchronize", GitHub, ghPull, fixture(t, "github-pull_request.json"),
			[]Change{pull("acme/app", 7, shaA, false, login)}},
		{"github ready_for_review", GitHub, ghPull, fixture(t, "github-pull_request.json", `"synchronize"`, `"ready_for_review"`),
			[]Change{pull("acme/app", 7, "", false, login)}},
		{"github converted_to_draft", GitHub, ghPull, fixture(t, "github-pull_request.json", `"synchronize"`, `"converted_to_draft"`, `"draft": false`, `"draft": true`),
			[]Change{pull("acme/app", 7, "", false, draft)}},
		{"github edited base", GitHub, ghPull, fixture(t, "github-pull_request-edited.json"),
			[]Change{pull("acme/app", 7, "", false, login)}},
		{"github edited title", GitHub, ghPull, fixture(t, "github-pull_request-edited.json", `"base": {`, `"title": {`), nil},
		{"github closed", GitHub, ghPull, fixture(t, "github-pull_request.json", `"synchronize"`, `"closed"`, `"state": "open"`, `"state": "closed"`),
			[]Change{pull("acme/app", 7, "", true, login)}},
		{"github reopened", GitHub, ghPull, fixture(t, "github-pull_request.json", `"synchronize"`, `"reopened"`),
			[]Change{pull("acme/app", 7, "", false, login)}},
		{"github assigned", GitHub, ghPull, fixture(t, "github-pull_request.json", `"synchronize"`, `"assigned"`), nil},
		{"github fork", GitHub, ghPull, fixture(t, "github-pull_request-fork.json"),
			[]Change{pull("acme/app", 8, "", false, PullRequest{Head: shaC, Source: "refs/heads/typo", Target: "refs/heads/main", Fork: true})}},
		{"github other event", GitHub, http.Header{"X-Github-Event": {"issues"}}, fixture(t, "github-push.json"), nil},

		{"gitlab push", GitLab, glPush, fixture(t, "gitlab-push.json"),
			[]Change{branch("acme/app", "refs/heads/main", shaA, shaB)}},
		{"gitlab delete", GitLab, glPush, fixture(t, "gitlab-push.json", `"after": "`+shaB, `"after": "`+strings.Repeat("0", 40)),
			[]Change{{Repository: "acme/app", Kind: ChangeBranch, Ref: "refs/heads/main", Before: shaA, Deleted: true}}},
		{"gitlab tag", GitLab, glTag, fixture(t, "gitlab-tag_push.json"),
			[]Change{{Repository: "acme/app", Kind: ChangeTag, Ref: "refs/tags/v1.0", After: shaD}}},
		{"gitlab update", GitLab, glMerge, fixture(t, "gitlab-merge_request.json"),
			[]Change{pull("acme/app", 7, shaA, false, login)}},
		{"gitlab update without oldrev", GitLab, glMerge, fixture(t, "gitlab-merge_request.json", `"oldrev": "`+shaA+`",`, ``),
			[]Change{pull("acme/app", 7, "", false, login)}},
		{"gitlab draft", GitLab, glMerge, fixture(t, "gitlab-merge_request.json", `"draft": false`, `"draft": true`),
			[]Change{pull("acme/app", 7, shaA, false, draft)}},
		{"gitlab close", GitLab, glMerge, fixture(t, "gitlab-merge_request.json", `"update"`, `"close"`, `"opened"`, `"closed"`),
			[]Change{pull("acme/app", 7, shaA, true, login)}},
		{"gitlab merge", GitLab, glMerge, fixture(t, "gitlab-merge_request.json", `"update"`, `"merge"`, `"opened"`, `"merged"`),
			[]Change{pull("acme/app", 7, shaA, true, login)}},
		{"gitlab approved", GitLab, glMerge, fixture(t, "gitlab-merge_request.json", `"update"`, `"approved"`), nil},
		{"gitlab fork", GitLab, glMerge, fixture(t, "gitlab-merge_request.json", `"source_project_id": 15`, `"source_project_id": 99`),
			[]Change{pull("acme/app", 7, shaA, false, PullRequest{Head: shaC, Source: "refs/heads/feature/login", Target: "refs/heads/main", Fork: true})}},

		{"ms-git-repos push", MSGit, nil, fixture(t, "msgit-push.json"),
			[]Change{branch("Platform/app", "refs/heads/main", shaA, shaB)}},
		{"ms-git-repos tag delete", MSGit, nil, fixture(t, "msgit-push.json", `"refs/heads/main", "oldObjectId"`, `"refs/tags/v1.0", "oldObjectId"`, `"newObjectId": "`+shaB, `"newObjectId": "`+strings.Repeat("0", 40)),
			[]Change{{Repository: "Platform/app", Kind: ChangeTag, Ref: "refs/tags/v1.0", Before: shaA, Deleted: true}}},
		{"ms-git-repos pull request", MSGit, nil, fixture(t, "msgit-pull_request.json"),
			[]Change{pull("Platform/app", 7, "", false, login)}},
		{"ms-git-repos completed", MSGit, nil, fixture(t, "msgit-pull_request.json", `"git.pullrequest.updated"`, `"git.pullrequest.merged"`, `"active"`, `"completed"`),
			[]Change{pull("Platform/app", 7, "", true, login)}},
		{"ms-git-repos fork", MSGit, nil, fixture(t, "msgit-pull_request.json", `"forkSource": null`, `"forkSource": {"repository": {"name": "app"}}`), nil},
		{"ms-git-repos other event", MSGit, nil, fixture(t, "msgit-push.json", `"git.push"`, `"build.complete"`), nil},

		{"generic-git push", GenericGit, nil, fixture(t, "generic-git-push.json"),
			[]Change{branch("team/app.git", "refs/heads/main", shaA, shaB)}},
		{"generic-git new branch", GenericGit, nil, fixture(t, "generic-git-push.json", shaA, strings.Repeat("0", 40)),
			[]Change{branch("team/app.git", "refs/heads/main", "", shaB)}},

		{"short before", GenericGit, nil, fixture(t, "generic-git-push.json", shaA, "aaaa"), nil},
		{"uppercase after", GenericGit, nil, fixture(t, "generic-git-push.json", shaB, strings.ToUpper(shaB)), nil},
		{"ref starting with -", GenericGit, nil, fixture(t, "generic-git-push.json", `"refs/heads/main"`, `"--upload-pack=x"`), nil},
		{"component starting with -", GitHub, ghPush, fixture(t, "github-push.json", `"refs/heads/main"`, `"refs/heads/--output=x"`), nil},
		{"pull head not hex", GitHub, ghPull, fixture(t, "github-pull_request.json", `"sha": "`+shaC, `"sha": "-x`), nil},
		{"repository path with ..", GenericGit, nil, fixture(t, "generic-git-push.json", "team/app.git", "../other/app.git"), nil},
		{"other ref namespace", GenericGit, nil, fixture(t, "generic-git-push.json", "refs/heads/main", "refs/notes/commits"), nil},
	}
	for _, tt := range tests {
		d, err := Parse(tt.kind, tt.header, tt.body)
		if err != nil {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		if !reflect.DeepEqual(d.Changes, tt.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", tt.name, d.Changes, tt.want)
		}
	}
}
