// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"testing"
)

func TestAllRepositoriesEveryKind(t *testing.T) {
	srv := listHost(t)
	want := []string{"ops/Docs", "ops/tools", "team/api", "team/web"}
	for _, kind := range []string{GitHub, GitLab, MSGit} {
		repos, truncated, err := AllRepositories(context.Background(), srv.Client(), kind, srv.URL, Auth{Token: "tok"})
		var got []string
		for _, r := range repos {
			got = append(got, r.Path)
		}
		if err != nil || truncated || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v truncated %v err %v, want %v", kind, got, truncated, err, want)
		}
	}
	if _, _, err := AllRepositories(context.Background(), srv.Client(), "generic-git", srv.URL, Auth{}); err == nil {
		t.Error("generic-git listed repositories")
	}
}

// A token that sees more than 2000 repositories gets the first 2000 after 20 host calls.
func TestAllRepositoriesIsBounded(t *testing.T) {
	var calls int
	var base string
	base, client := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		rows := make([]map[string]any, 100)
		for i := range rows {
			rows[i] = map[string]any{"full_name": fmt.Sprintf("acme/r%d-%d", page, i), "default_branch": "main"}
		}
		w.Header().Set("Link", `<`+base+`/api/v3/user/repos?page=next>; rel="next"`)
		writeJSON(t, w, rows)
	})
	repos, truncated, err := AllRepositories(context.Background(), client, GitHub, base, Auth{Token: "tok"})
	if err != nil || !truncated || calls != 20 || len(repos) != 2000 {
		t.Errorf("%d repositories, truncated %v, err %v after %d calls; want 2000, truncated, 20 calls", len(repos), truncated, err, calls)
	}
}
