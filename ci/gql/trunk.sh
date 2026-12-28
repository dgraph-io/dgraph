#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Inside the rootless quality job. Give Trunk a private copy for its hooks
# and caches. The GitHub checkout is mounted read-only and has no credentials.
set -euo pipefail

mkdir /tmp/review
cp -a --no-preserve=ownership /src/. /tmp/review
cd /tmp/review
base=${1-}
if [[ -z ${base} ]] || ! git cat-file -e "${base}^{commit}" 2>/dev/null; then
	base=$(git merge-base HEAD origin/main)
	tip=$(git rev-parse HEAD)
	if [[ ${base} == "${tip}" ]]; then
		base=HEAD^
	fi
fi
git branch gql-lint-base "${base}"
git diff --name-only --no-renames --diff-filter=AMT -z gql-lint-base HEAD -- \
	.github/workflows/ci-dgraph-gql.yml ci/gql gql dgraph/cmd/alpha/gql systest/gql \
	audit/gql.go edgraph/access.go edgraph/server.go 'edgraph/gql*.go' \
	worker/task.go 'worker/gql*.go' >/tmp/paths
mapfile -d '' -t files </tmp/paths
if ((${#files[@]} == 0)); then
	echo "No remaining GQL files to lint."
	exit 0
fi

# Match the repository pin. Verify the archive before unpacking it.
grep -qx '  version: 1\.25\.0' .trunk/trunk.yaml
curl -fsSL --retry 3 https://trunk.io/releases/1.25.0/trunk-1.25.0-linux-x86_64.tar.gz -o /tmp/trunk.tar.gz
echo '3845ff76a70cebb10e61a267ff719ffdccfa3ef6d877d51870a2c62b79603ab9  /tmp/trunk.tar.gz' | sha256sum --check
tar --no-same-owner -xzf /tmp/trunk.tar.gz -C /tmp
GOTOOLCHAIN=auto /tmp/trunk check --ci --no-fix --print-failures --no-progress --upstream=gql-lint-base "${files[@]}"
