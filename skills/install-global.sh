#!/usr/bin/env bash
# Installs the publishing skill for the agents of this machine, at user level:
# every agent that reads a skills folder then offers it in any project.
#
#   skills/install-global.sh
#
# It copies skills/aifolio-publish into each of the usual folders that exists
# on the machine (~/.agents/skills first: it is the one shared by agents that
# follow the convention). A folder that does not exist is not created: an
# agent that is not installed needs no skill. Run it again after a release
# that changed the skill: the copy is replaced.
set -euo pipefail

src=$(cd "$(dirname "$0")/aifolio-publish" && pwd)
[ -f "$src/SKILL.md" ] || { echo "no skill next to this script: $src" >&2; exit 1; }
version=$(git -C "$src" describe --tags --always 2>/dev/null || echo unknown)

installed=0
for folder in "$HOME/.agents/skills" "$HOME/.claude/skills" "$HOME/.codex/skills"; do
	[ -d "$folder" ] || continue
	dest="$folder/aifolio-publish"
	case "$dest" in
		*/.agents/skills/aifolio-publish | */.claude/skills/aifolio-publish | */.codex/skills/aifolio-publish) ;;
		*) echo "refusing to replace $dest" >&2; exit 1 ;;
	esac
	[ -L "$dest" ] && rm "$dest"
	[ -e "$dest" ] && rm -rf "$dest"
	cp -R "$src" "$dest"
	diff -rq "$src" "$dest" > /dev/null
	echo "installed $version into $dest"
	installed=$((installed + 1))
done
[ "$installed" -gt 0 ] || {
	echo "no skills folder found: create ~/.agents/skills and run again" >&2
	exit 1
}
echo
echo "The skill needs two values in the agent's environment: AIFOLIO_URL and AIFOLIO_TOKEN."
echo "The token comes from the dashboard page «Подключения»; keep it out of committed files."
