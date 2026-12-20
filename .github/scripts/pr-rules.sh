#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later

# Enforces the contribution rules of docs/WORKFLOW.md on one pull request.
# It reads the pull request through the GitHub API and never runs its code.
#
#   pr-rules.sh            enforce on $PR, with the environment the workflow sets
#   pr-rules.sh models     print the device models among the paths on stdin
#   pr-rules.sh entities   print those whose entity the paths on stdin change
#   pr-rules.sh records    print the evidence records among the pull request
#                          files on stdin, as the GitHub API lists them
set -euo pipefail

# models prints each device model, vendor/model, that the paths on stdin
# change: its entity or its evidence. Components and quirks are shared.
models() {
  sed -nE \
    -e 's|^catalog/entities/model/([^/]+/[^/]+)\.json$|\1|p' \
    -e 's|^evidence/model/([^/]+/[^/]+)/.*|\1|p' |
    sort -u
}

# entities prints each device model whose own entity the paths on stdin
# change.
entities() {
  sed -nE 's|^catalog/entities/model/([^/]+/[^/]+)\.json$|\1|p' | sort -u
}

# records reads a pull request's files, as the GitHub API lists them, and
# prints each evidence record it adds or changes. A name that is not plain
# enough to put into an API URL as it is gets " (not a record name)":
# anything but letters, digits, "_", "-" and ".", or a part that starts
# with "." ("?", "#", "%" and ".." would change what the URL reads). Names
# come JSON-encoded from jq, so one with a line break or a quote shows its
# backslash instead of splitting.
records() {
  jq -r '.[] | select(.status != "removed") | .filename
    | select(startswith("evidence/") and endswith(".json")) | @json' |
    while read -r quoted; do
      file=${quoted#\"}
      file=${file%\"}
      if [[ $file =~ ^[A-Za-z0-9_-][A-Za-z0-9._-]*(/[A-Za-z0-9_-][A-Za-z0-9._-]*)*$ ]]; then
        printf '%s\n' "$file"
      else
        printf '%s (not a record name)\n' "$file"
      fi
    done
}

case "${1:-}" in
  models | entities | records)
    "$1"
    exit 0
    ;;
esac

: "${REPO:?}" "${PR:?}" "${AUTHOR:?}" "${ASSOCIATION:?}" "${BASE:?}" "${HEAD_REPO:?}" "${HEAD_REF:?}" "${HEAD_SHA:?}"
rules="https://github.com/$REPO/blob/staging/docs/WORKFLOW.md#contribution-rules"
verify='^verify/[a-z0-9]+(-[a-z0-9]+)*/[a-z0-9]+(-[a-z0-9]+)*$'

# ahead prints how many commits verify branch $1 has that staging lacks,
# or nothing when the branch does not exist.
ahead() {
  gh api "repos/$REPO/compare/staging...$1" --jq .ahead_by 2>/dev/null || true
}

# A closed pull request leaves no verify branch behind that holds nothing
# of its own: one whose model pull request closed unmerged and that has no
# commit beyond staging and no other pull request, and one merged into
# staging, unless it moved on since.
if [ "${ACTION:-}" = closed ]; then
  if [ "${MERGED:-}" = true ] && [ "$BASE" = staging ] && [ "$HEAD_REPO" = "$REPO" ] &&
    [[ $HEAD_REF =~ $verify ]] &&
    [ "$(gh api "repos/$REPO/branches/$HEAD_REF" --jq .commit.sha 2>/dev/null || true)" = "$HEAD_SHA" ]; then
    gh api -X DELETE "repos/$REPO/git/refs/heads/$HEAD_REF" --silent
    gh pr comment "$PR" --repo "$REPO" --body "\`$HEAD_REF\` is merged into \`staging\`, so it is deleted. A later change to this model gets a new one."
  elif [ "${MERGED:-}" != true ] && [[ $BASE =~ $verify ]] && [ "$(ahead "$BASE")" = 0 ] &&
    [ -z "$(gh pr list --repo "$REPO" --state open --base "$BASE" --json number --jq '.[].number')" ] &&
    [ -z "$(gh pr list --repo "$REPO" --state open --head "$BASE" --json number --jq '.[].number')" ]; then
    gh api -X DELETE "repos/$REPO/git/refs/heads/$BASE" --silent
    gh pr comment "$PR" --repo "$REPO" --body "\`$BASE\` held nothing but this pull request, so it is deleted with it."
  fi
  exit 0
fi

# Promotion is the only change stable takes.
if [ "$BASE" = stable ] && [ "$HEAD_REPO/$HEAD_REF" = "$REPO/staging" ]; then
  exit 0
fi


# A member is anyone who may write to the repository. author_association
# alone misses members who keep their organisation membership private, so
# the author's permission on the repository counts too.
member=false
case "$ASSOCIATION" in
  OWNER | MEMBER | COLLABORATOR) member=true ;;
  *)
    case "$(gh api "repos/$REPO/collaborators/$AUTHOR/permission" --jq .permission 2>/dev/null || true)" in
      admin | maintain | write) member=true ;;
    esac
    ;;
esac

case "$member" in
  true) ;;
  *)
    # One open pull request per contributor; the oldest one stays.
    older=$(gh pr list --repo "$REPO" --author "$AUTHOR" --state open --json number \
      --jq "[.[] | select(.number < $PR) | \"#\(.number)\"] | join(\", \")")
    if [ -n "$older" ]; then
      gh pr comment "$PR" --repo "$REPO" --body "You already have $older open. Contributors have one open pull request at a time, and a new contributor's first one is merged before another. Reopen this one once that is done. See $rules"
      gh pr close "$PR" --repo "$REPO"
      exit 0
    fi
    ;;
esac

# A shared change moves the closure of every model using it at once, so a
# member's pull request may carry evidence for each of them; it still
# changes at most one model's own entity. Anyone else's changes one model.
files=$(gh api --paginate "repos/$REPO/pulls/$PR/files" --jq '.[].filename')
if [ "$member" = true ]; then
  changed=$(printf '%s\n' "$files" | entities)
else
  changed=$(printf '%s\n' "$files" | models)
fi
if [ "$(printf '%s' "$changed" | grep -c .)" -gt 1 ]; then
  gh pr comment "$PR" --repo "$REPO" --body "This pull request changes more than one device model:

$(printf '%s\n' "$changed" | sed 's/^/- /')

A pull request changes at most one, with the components, quirks and evidence it needs. Split it, one device each. See $rules"
  exit 1
fi

# A model change is proven on verify/<model>, branched from staging, before
# it reaches staging; the branch merges into staging once oddc status says
# verified. A change to no model, such as a shared quirk, may also target
# the verify branch of the model it is for; anything else targets staging.
target=staging
if [ -n "$changed" ]; then
  target="verify/$changed"
elif [[ $BASE == verify/* ]]; then
  target=$BASE
fi
if [ "$BASE" = "$target" ] || { [ "$BASE" = staging ] && [ "$HEAD_REPO/$HEAD_REF" = "$REPO/$target" ]; }; then
  :
else
  # The branch is named from a path in the pull request: only an ID's form.
  if [ "$target" != staging ] && ! [[ $target =~ $verify ]]; then
    echo "not a model ID: $changed" >&2
    exit 1
  fi
  if [ "$target" != staging ] && ! gh api "repos/$REPO/branches/$target" --silent 2>/dev/null; then
    # Anyone else opens one new verify branch at a time: not while a verify
    # branch one of their earlier pull requests went to holds commits that
    # are not merged into staging yet.
    if [ "$member" = false ]; then
      pending=$(gh pr list --repo "$REPO" --author "$AUTHOR" --state all --limit 1000 \
        --json number,baseRefName --jq ".[] | select(.number != $PR) | .baseRefName" |
        sort -u | while read -r branch; do
          if [[ $branch =~ $verify ]] && [ "$(ahead "$branch")" -gt 0 ] 2>/dev/null; then
            printf '%s\n' "$branch"
          fi
        done)
      if [ -n "$pending" ]; then
        gh pr comment "$PR" --repo "$REPO" --body "This pull request needs a new branch, \`$target\`, and a model you sent earlier is still waiting on its own:

$(printf '%s\n' "$pending" | sed 's/^/- /')

Contributors have one model in verification at a time. Once that branch is merged into \`staging\`, push again or edit this pull request and it moves on. See $rules"
        exit 1
      fi
    fi
    gh api "repos/$REPO/git/refs" --silent -f "ref=refs/heads/$target" \
      -f "sha=$(gh api "repos/$REPO/branches/staging" --jq .commit.sha)"
  fi
  gh pr edit "$PR" --repo "$REPO" --base "$target"
  gh pr comment "$PR" --repo "$REPO" --body "This pull request now targets \`$target\`. A device model is proven on its own \`verify/<model>\` branch, which merges into \`staging\` once the model is verified; anything else targets \`staging\`. See $rules"
fi

# Only maintainers and collaborators verify: anyone else's evidence may
# not claim a passing status. Each file is read as data, never run.
if [ "$member" = false ]; then
  passing=$(gh api --paginate "repos/$REPO/pulls/$PR/files" | records |
    while read -r file; do
      case "$file" in
        *" (not a record name)")
          printf '%s\n' "$file"
          continue
          ;;
      esac
      status=$(gh api -H "Accept: application/vnd.github.raw" \
        "repos/$REPO/contents/$file?ref=$HEAD_SHA" --jq '.status' 2>/dev/null || true)
      case "$status" in
        detected | documented) ;;
        *) printf '%s (%s)\n' "$file" "${status:-unreadable}" ;;
      esac
    done)
  if [ -n "$passing" ]; then
    gh pr comment "$PR" --repo "$REPO" --body "Only maintainers and collaborators verify models, so evidence from this pull request may only be \`documented\` or \`detected\`:

$(printf '%s\n' "$passing" | sed 's/^/- /')

Record it with \`--status detected\`; a maintainer verifies the model. See $rules"
    exit 1
  fi
fi
