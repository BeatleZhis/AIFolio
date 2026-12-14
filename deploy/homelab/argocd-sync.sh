#!/usr/bin/env bash
# Moves the home installation to a released version.
#
#   deploy/homelab/argocd-sync.sh vX.Y.Z            prepare the commit
#   deploy/homelab/argocd-sync.sh vX.Y.Z --push     prepare, commit and push
#
# The installation is managed by Argo CD from a GitLab project: a wrapper
# chart that carries objects the service chart has no business knowing
# (namespace label, the NFS volume, the gateway timeout) and a copy of
# aifolio-chart under charts/. The copy is there because the chart package in
# ghcr is private: Argo CD could not pull it. Values pin no image tag, so the
# version of the installation is the version of that copy.
#
# This script takes the chart from a git tag of this repository, replaces the
# copy, raises appVersion of the wrapper chart and checks that the result
# renders. Argo CD picks the push up and syncs it.
set -euo pipefail

usage() { echo "usage: $0 vX.Y.Z [--push]" >&2; exit 2; }
tag=${1:-}; [ -n "$tag" ] || usage
push=${2:-}; case "$push" in ""|--push) ;; *) usage ;; esac
case "$tag" in v[0-9]*.[0-9]*.[0-9]*) ;; *) echo "tag must look like vX.Y.Z: $tag" >&2; exit 2 ;; esac
version=${tag#v}

repo=${ARGOCD_APP_REPO:-git@gitlab.com:zhis1/homelab/argocd-apps/aifolio.git}
work=${ARGOCD_APP_DIR:-"${TMPDIR:-/tmp}/aifolio/argocd-app"}
root=$(cd "$(dirname "$0")/../.." && pwd)
exported=$(mktemp -d)
trap 'rm -rf "$exported"' EXIT

git -C "$root" archive "$tag" deploy/helm/aifolio-chart | tar -x -C "$exported"
chart="$exported/deploy/helm/aifolio-chart"
[ -f "$chart/Chart.yaml" ] || { echo "no chart at tag $tag" >&2; exit 1; }
chart_version=$(awk '/^version:/ { print $2; exit }' "$chart/Chart.yaml")
[ "$chart_version" = "$version" ] || { echo "chart at $tag is version $chart_version, tag says $version" >&2; exit 1; }

if [ -d "$work/.git" ]; then
	git -C "$work" fetch -q origin
	git -C "$work" checkout -q main
	git -C "$work" reset -q --hard origin/main
else
	git clone -q "$repo" "$work"
fi

old=$(awk '/^appVersion:/ { gsub(/"/, "", $2); print $2; exit }' "$work/Chart.yaml")
rm -rf "$work/charts/aifolio-chart"
cp -R "$chart" "$work/charts/aifolio-chart"
sed -i.bak -E "s/^appVersion: \".*\"/appVersion: \"$version\"/; s/v$old/v$version/g" "$work/Chart.yaml" && rm -f "$work/Chart.yaml.bak"
if grep -rn "v$old\b" "$work" --include=*.yaml --include=*.md | grep -v "^$work/charts/" > /dev/null; then
	echo "the old version is still mentioned outside the vendored chart:" >&2
	grep -rn "v$old\b" "$work" --include=*.yaml --include=*.md | grep -v "^$work/charts/" >&2
	exit 1
fi

# The vendored chart is also a declared dependency, with its version: without
# the entry helm lint refuses the wrapper.
if grep -q '^  - name: aifolio-chart$' "$work/Chart.yaml"; then
	sed -i.bak -E '/^  - name: aifolio-chart$/{n; s/^    version: .*/    version: $version/;}' "$work/Chart.yaml" && rm -f "$work/Chart.yaml.bak"
else
	printf '\ndependencies:\n  - name: aifolio-chart\n    version: %s\n' "$version" >> "$work/Chart.yaml"
fi

helm lint "$work" > /dev/null
helm template aifolio "$work" --namespace aifolio > /dev/null

git -C "$work" add -A
git -C "$work" -c user.name="${GIT_AUTHOR_NAME:-BeatleZhis}" -c user.email="${GIT_AUTHOR_EMAIL:-beatlezhis@users.noreply.github.com}" \
	commit -q -m "AIFolio $tag

Чарт в charts/aifolio-chart заменён на копию из тега $tag репозитория
BeatleZhis/AIFolio; appVersion обёрточного чарта — $version."
echo "committed in $work: $(git -C "$work" log --oneline -1 | cut -c1-80)"
git -C "$work" show --stat --format= HEAD | tail -4

if [ "$push" = "--push" ]; then
	git -C "$work" push -q origin main
	echo "pushed: Argo CD picks it up on its next reconciliation"
else
	echo "not pushed; review with: git -C $work show, then: git -C $work push origin main"
fi
