#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
#
# The git host container's command (test/e2e/run.sh): creates the empty bare repositories the
# driver pushes to, with pushes over http allowed, then serves them.
set -eu
for repo in app templates; do
	git init -q --bare -b main "/repos/team/$repo.git"
	git -C "/repos/team/$repo.git" config http.receivepack true
done
exec /githost/githost
