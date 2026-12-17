#!/usr/bin/env bash
# Moves the home installation to a released version.
#
#   deploy/homelab/argocd-sync.sh vX.Y.Z            prepare the commit
#   deploy/homelab/argocd-sync.sh vX.Y.Z --push     prepare, commit and push
#
# The installation is managed by Argo CD from a GitLab project: a wrapper
# chart that carries objects the service chart has no business knowing
# (namespace label, the NFS volume, the gateway timeout) and declares
# aifolio-chart as a dependency from the public OCI registry
# oci://ghcr.io/beatlezhis. Nothing is vendored: when charts/ lacks the
# dependency, Argo CD runs helm dependency build itself and pulls the
# published package. The package in ghcr must stay public for that.
#
# This script raises the dependency version and appVersion in the wrapper
# chart, checks that the release is published and that the result renders,
# and with --push sends it. Argo CD picks the push up and syncs it.
set -euo pipefail

usage() { echo "usage: $0 vX.Y.Z [--push]" >&2; exit 2; }
tag=${1:-}; [ -n "$tag" ] || usage
push=${2:-}; case "$push" in ""|--push) ;; *) usage ;; esac
case "$tag" in v[0-9]*.[0-9]*.[0-9]*) ;; *) echo "tag must look like vX.Y.Z: $tag" >&2; exit 2 ;; esac
version=${tag#v}

repo=${ARGOCD_APP_REPO:-git@gitlab.com:zhis1/homelab/argocd-apps/aifolio.git}
work=${ARGOCD_APP_DIR:-"${TMPDIR:-/tmp}/aifolio/argocd-app"}
root=$(cd "$(dirname "$0")/../.." && pwd)

# image_exists asks the registry for a manifest: <repository> <tag>.
image_exists() {
	local repo=$1 tag=$2 token
	token=$(curl -fsSL "https://ghcr.io/token?scope=repository:${repo}:pull" 2>/dev/null | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
	[ -n "$token" ] || return 1
	curl -fsSI -H "Authorization: Bearer $token" \
		-H "Accept: application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.docker.distribution.manifest.v2+json" \
		"https://ghcr.io/v2/${repo}/manifests/${tag}" > /dev/null 2>&1
}

# Helm writes caches under the home directory by default; keep them beside the
# clone, so the script also runs where the home directory is read-only.
helm_home=${TMPDIR:-/tmp}/aifolio/helm
mkdir -p "$helm_home/cache" "$helm_home/config" "$helm_home/data"
export HELM_CACHE_HOME="$helm_home/cache" HELM_CONFIG_HOME="$helm_home/config" HELM_DATA_HOME="$helm_home/data"

git -C "$root" rev-parse -q --verify "refs/tags/$tag" > /dev/null || { echo "no tag $tag in $root" >&2; exit 1; }
# The registry is public; a failed anonymous pull means the release is not
# published yet, or the package was made private again.
chart=$(helm show chart oci://ghcr.io/beatlezhis/aifolio-chart --version "$version" 2>/dev/null) || {
	echo "the chart oci://ghcr.io/beatlezhis/aifolio-chart:$version is not published for anonymous pull" >&2
	exit 1
}
# The images the chart installs are tagged with its appVersion (not the tag:
# a chart-only release keeps the previous images). Syncing before they are
# published pulls the one pod into ImagePullBackOff, and single mode has no
# second pod: the site is down until they appear. That happened once.
app=$(sed -n 's/^appVersion: *"\{0,1\}\([^"]*\)"\{0,1\} *$/\1/p' <<<"$chart")
[ -n "$app" ] || { echo "no appVersion in the chart:" >&2; printf '%s\n' "$chart" >&2; exit 1; }
for image in aifolio aifolio-renderer; do
	if ! image_exists "beatlezhis/$image" "$app"; then
		echo "ghcr.io/beatlezhis/$image:$app is not published yet (the images workflow may still be running or have failed); not syncing" >&2
		exit 1
	fi
done

if [ -d "$work/.git" ]; then
	git -C "$work" fetch -q origin
	git -C "$work" checkout -q main
	git -C "$work" reset -q --hard origin/main
else
	git clone -q "$repo" "$work"
fi

# The wrapper chart is written whole: its shape is ours, and sed with a shell
# variable once left "$version" literally in the file.
cat > "$work/Chart.yaml" <<EOF
apiVersion: v2
name: aifolio
description: AIFolio — сервис публикации артефактов ИИ через MCP
type: application
version: 0.1.0
appVersion: "$version"

# Инфраструктура, которой нет в чарте сервиса: метка пространства для
# публичного шлюза, статический том на NFS, таймаут маршрута. Сам сервис —
# зависимость из публичного реестра ghcr; копии в charts/ нет: Argo CD сам
# запускает helm dependency build.
dependencies:
  - name: aifolio-chart
    version: "$version"
    repository: oci://ghcr.io/beatlezhis
EOF
cat > "$work/.gitignore" <<'EOF'
# Скачанное helm dependency build: Argo CD тянет пакет сам.
charts/*.tgz
Chart.lock
EOF
# A copy left from the vendored days would hide the published chart, and a
# lock file from an earlier run would pin the old version: start clean.
rm -rf "$work/charts" "$work/Chart.lock"

if git -C "$work" diff --quiet; then
	echo "already at $tag in $work; nothing to commit"
	exit 0
fi

( cd "$work" && helm dependency build . > /dev/null && helm lint . > /dev/null && helm template aifolio . --namespace aifolio > /dev/null )
echo "the chart renders; what goes out:"
git -C "$work" diff --stat | tail -4

git -C "$work" add -A
git -C "$work" -c user.name="${GIT_AUTHOR_NAME:-BeatleZhis}" -c user.email="${GIT_AUTHOR_EMAIL:-beatlezhis@users.noreply.github.com}" \
	commit -q -m "AIFolio $tag"
echo "committed in $work: $(git -C "$work" log --oneline -1 | cut -c1-80)"

if [ "$push" = "--push" ]; then
	git -C "$work" push -q origin main
	echo "pushed: Argo CD picks it up on its next reconciliation"
else
	echo "not pushed; review with: git -C $work show, then: git -C $work push origin main"
fi
