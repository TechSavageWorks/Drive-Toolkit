#!/usr/bin/env bash
# Prints "<run> <tested>" for a run that already signed the program of exactly these files, or nothing
# (rule 1023). On main that is the run on the branch that was merged, which also tested the update;
# in a repeated run it is an earlier attempt of the run itself. Records of releases may differ.
# Fails when such a run exists but its signed program is gone: then nothing may be signed again unasked.
set -euo pipefail
: "${GITHUB_REPOSITORY:?}" "${GITHUB_SHA:?}" "${GITHUB_REF:?}" "${GITHUB_RUN_ID:?}"
kept() {
  gh api "repos/$GITHUB_REPOSITORY/actions/runs/$1/artifacts?name=drive-toolkit-signed&per_page=100" \
    -q '[.artifacts[]|select(.expired|not)]|length'
}
if [ "${GITHUB_RUN_ATTEMPT:-1}" -gt 1 ] && [ "$(kept "$GITHUB_RUN_ID")" -gt 0 ]; then
  echo "$GITHUB_RUN_ID false"; exit 0
fi
[ "$GITHUB_REF" = refs/heads/main ] || exit 0
heads=$(gh api "repos/$GITHUB_REPOSITORY/commits/$GITHUB_SHA/pulls" -q '.[]|select(.merged_at!=null)|.head.sha')
for head in $heads; do
  git fetch -q --depth=1 origin "$head"
  other=$(git diff --name-only "$head" "$GITHUB_SHA" | grep -vE '^(DEVELOPMENT_HANDOFF|README)\.md$' || true)
  if [ -n "$other" ]; then echo "Differs from $head: $other" >&2; continue; fi
  run=$(gh api "repos/$GITHUB_REPOSITORY/commits/$head/check-runs?check_name=signed&per_page=100" \
    -q '[.check_runs[]|select(.conclusion=="success" and .app.slug=="github-actions")|.details_url][0] // ""' |
    sed -nE 's#^.*/actions/runs/([0-9]+)/.*$#\1#p')
  [ -n "$run" ] || continue
  if [ "$(kept "$run")" -eq 0 ]; then
    echo "::error::Nothing was signed. Run $run already signed exactly these files, but its program is gone. To sign it again on purpose, push a commit with [sign all again] in its message." >&2
    exit 1
  fi
  echo "$run true"; exit 0
done
