#!/usr/bin/env bash
# Builds the public history of KUnion from this (private) repository.
#
# The public repository (github.com/ByronGary/kunion) has its own history: one
# commit per publish, whose tree is the given ref's tree without the files
# listed in EXCLUDE. This script adds that commit to the local branch `public`
# and prints the push commands; it never pushes.
#
#   hack/publish-public.sh -m "KUnion v0.2.0"            publish HEAD
#   hack/publish-public.sh -m "KUnion v0.2.1" v0.2.1-rc  publish another ref
#
# Then, after reviewing `git show --stat public`:
#   git push public public:main
#   GIT_COMMITTER_NAME=ByronGary GIT_COMMITTER_EMAIL=25884394+ByronGary@users.noreply.github.com \
#     git tag -a v0.2.0 -m v0.2.0 public && git push public v0.2.0
set -euo pipefail

# Paths kept out of the public tree (pathspecs, relative to the repository root).
EXCLUDE=(CLAUDE.md AGENTS.md .claude hack/publish-public.sh)
# Names that must not appear anywhere in the public tree.
FORBIDDEN='(^|/)(CLAUDE\.md|AGENTS\.md|\.claude/|\.env$|\.env\.|id_rsa|kubeconfig$)'
# Public commits carry the GitHub noreply address, never the personal one.
export GIT_AUTHOR_NAME=ByronGary GIT_COMMITTER_NAME=ByronGary
export GIT_AUTHOR_EMAIL=25884394+ByronGary@users.noreply.github.com
export GIT_COMMITTER_EMAIL=$GIT_AUTHOR_EMAIL

msg=""
while getopts "m:" opt; do
  case $opt in
    m) msg=$OPTARG ;;
    *) echo "usage: $0 -m message [ref]" >&2; exit 2 ;;
  esac
done
shift $((OPTIND - 1))
ref=${1:-HEAD}
[[ -n $msg ]] || { echo "usage: $0 -m message [ref]" >&2; exit 2; }

cd "$(git rev-parse --show-toplevel)"
src=$(git rev-parse --verify "$ref^{commit}")

index=$(mktemp)
trap 'rm -f "$index"' EXIT
export GIT_INDEX_FILE=$index
git read-tree "$src"
git rm --cached -r -q --ignore-unmatch -- "${EXCLUDE[@]}"
if bad=$(git ls-files | grep -E "$FORBIDDEN"); then
  echo "refusing to publish, the tree still contains:" >&2
  echo "$bad" >&2
  exit 1
fi
tree=$(git write-tree)
unset GIT_INDEX_FILE

parent=$(git rev-parse -q --verify refs/heads/public || true)
if [[ -n $parent && $(git rev-parse "$parent^{tree}") == "$tree" ]]; then
  echo "public already matches $ref; nothing to publish"
  exit 0
fi
commit=$(git commit-tree "$tree" ${parent:+-p "$parent"} -m "$msg")
git update-ref refs/heads/public "$commit" ${parent:+"$parent"}

echo "public -> $(git log -1 --format='%h %s' "$commit") (tree of $(git rev-parse --short "$src"))"
if refs=$(git grep -lI 'CLAUDE\.md' "$commit" -- 2>/dev/null); then
  echo "note: these public files still mention CLAUDE.md:" >&2
  echo "$refs" | sed "s/^$commit://" >&2
fi
cat <<EOF

Review:  git show --stat public | head
Push:    git push public public:main
EOF
