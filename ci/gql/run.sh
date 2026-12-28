#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Run from the checkout root. Test the committed tree, including this script.
set -euo pipefail

if [[ ${EUID} == 0 ]] || ! command -v podman >/dev/null ||
	! rootless=$(podman info --format '{{.Host.Security.Rootless}}') ||
	[[ ${rootless} != true ]]; then
	echo "GQL checks require working rootless Podman. Check the runner's user namespace." >&2
	exit 1
fi
image=docker.io/library/golang@sha256:8c4f7ee39e95f12739404475e5be21f2be462ddeb4470eb0f88f5edbd330a375
podman image exists "${image}" || podman pull "${image}" >&2

isolate=(--pull=never --network=none --http-proxy=false --cap-drop=ALL --security-opt=no-new-privileges)
if [[ ${1-} == --trunk ]]; then
	if [[ ${GITHUB_ACTIONS-} != true || ${GITHUB_WORKSPACE-} != "${PWD}" || ! -d .git ]]; then
		echo "The Trunk job requires a clean GitHub Actions checkout." >&2
		exit 1
	fi
	# The hosted runner provides a clean checkout without persisted credentials.
	podman run --rm --pull=never --cap-drop=ALL --security-opt=no-new-privileges \
		--http-proxy=false -v "${PWD}:/src:ro" "${image}" bash /src/ci/gql/trunk.sh "${2-}"
	exit
fi

ci=(podman run --rm "${isolate[@]}" -v "${PWD}/ci/gql:/ci:ro" -w /ci -e GO111MODULE=off -e GOMAXPROCS=3)
if [[ ${1-} == --plan ]]; then
	shift
	"${ci[@]}" -i "${image}" bash -ec 'go test -count=1 . >&2 && exec go run . plan "$@"' bash "$@"
	exit
fi

out=${1:?Supply a new directory for the summary and JUnit reports}
mkdir "${out}"
if [[ -z ${GQL_SUITES-} ]]; then
	GQL_SUITES=$("${ci[@]}" "${image}" go run . list)
fi
if [[ ${GQL_SUITES} == *$'\n'* || ${GQL_SUITES} == *$'\r'* ]]; then
	echo "List GQL suites on one line, separated by spaces." >&2
	exit 1
fi
read -r -a suites <<<"${GQL_SUITES}"

cache=$(podman volume create)
trap 'podman volume rm "${cache}" >/dev/null' EXIT
common=(--rm -v "${cache}:/cache"
	-e GOTOOLCHAIN=local -e GOMODCACHE=/cache/mod)
offline=("${isolate[@]}" -e GOPROXY=off -e GOFLAGS=-mod=readonly
	-e GOMAXPROCS=3 -e GOCACHE=/cache/build)

# Only dependency resolution sees the network. Keep the checkout and all
# GitHub credentials out of this container.
echo "Verifying Go modules"
git archive HEAD go.mod go.sum |
	podman run --pull=never -i "${common[@]}" --cap-drop=ALL --security-opt=no-new-privileges --network="${GQL_MODULE_NETWORK:-private}" "${image}" bash -ec '
    mkdir /tmp/deps
    cd /tmp/deps
    tar --no-same-owner -xf -
    go mod download
    go mod verify
  '

echo "Preparing selected tests offline"
git archive HEAD |
	podman run -i "${common[@]}" "${offline[@]}" -e GQL_SUITES="${GQL_SUITES}" "${image}" bash -ec '
    umask 077
    mkdir /cache/repo
    cd /cache/repo
    tar --no-same-owner -xf -
    go build -o /cache/gql-ci ./ci/gql
    /cache/gql-ci prepare
  '

# Every live test owns its Alpha, Zero and loopback ports. Finish the other
# suites after a failed assertion, then propagate the failure to Actions.
status=0
for suite in "${suites[@]}"; do
	echo "Checking GQL ${suite}"
	if ! podman run "${common[@]}" "${offline[@]}" -w /cache/repo "${image}" \
		/cache/gql-ci "${suite}" >>"${out}/summary.md"; then
		echo "GQL ${suite} failed. Check the report for the affected user." >&2
		status=1
	fi
	if ! podman run --rm "${isolate[@]}" \
		-v "${cache}:/cache:ro" "${image}" cat "/cache/${suite}.xml" >"${out}/${suite}.xml" || [[ ! -s "${out}/${suite}.xml" ]]; then
		rm -f "${out}/${suite}.xml"
		echo "Missing JUnit report for ${suite}" >>"${out}/summary.md"
		status=1
	fi
done
exit "${status}"
