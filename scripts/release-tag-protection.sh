#!/usr/bin/env bash
# Sets up the protection of agentflow's v* tags described in docs/operations.md#releases.
# A repository admin runs it from their own terminal.
#
#   release-tag-protection.sh key       environment, secret and deploy key
#   release-tag-protection.sh ruleset   the "Protect release tags" ruleset
#   release-tag-protection.sh check     read-only: what GitHub has now
#
# `ruleset` refuses while the release workflow on main doesn't push with the deploy key,
# because such a release can't push its tag past the ruleset. `ruleset --before-workflow`
# creates it anyway.
set -euo pipefail

repo="Helms-AI/agentflow"
environment="release-tags"
secret="RELEASE_DEPLOY_KEY"
key_title="release workflow: tags (ruleset bypass)"
ruleset_name="Protect release tags"

die() {
  printf 'error: %s\n' "$*" >&2
  exit 1
}

confirm() {
  local answer=""
  printf '%s [y/N] ' "$1"
  read -r answer || true
  [[ "$answer" == y || "$answer" == Y ]] || die "stopped; nothing more was changed"
}

# Each reader assigns before it prints, so a failed request stops the script instead of
# looking like an empty list.
repo_secret_names() {
  gh api "repos/$repo/actions/secrets" --jq '.secrets[].name'
}

environment_names() {
  gh api "repos/$repo/environments" --jq '.environments[].name'
}

environment_secret_names() {
  gh api "repos/$repo/environments/$environment/secrets" --jq '.secrets[].name'
}

branch_rules() {
  gh api "repos/$repo/environments/$environment/deployment-branch-policies" \
    --jq '.branch_policies[] | .type + " " + .name'
}

deploy_keys() {
  gh api "repos/$repo/keys" --jq '.[] | "\(.id) read_only=\(.read_only) \(.title)"'
}

ruleset_id() {
  gh api "repos/$repo/rulesets" --jq ".[] | select(.name == \"$ruleset_name\") | .id"
}

show_ruleset() {
  gh api "repos/$repo/rulesets/$1" --jq '{name, target, enforcement,
    tags: .conditions.ref_name, rules: [.rules[].type], bypass: .bypass_actors,
    current_user_can_bypass}'
}

release_workflow_on_main() {
  gh api -H 'Accept: application/vnd.github.raw+json' \
    "repos/$repo/contents/.github/workflows/release.yml?ref=main"
}

uses_key() {
  [[ "$1" == *"environment: $environment"* && "$1" == *"secrets.$secret"* ]]
}

check() {
  local environments workflow secrets rules keys id
  environments=$(environment_names)
  workflow=$(release_workflow_on_main)
  printf 'Release workflow on main uses the key: '
  if uses_key "$workflow"; then echo yes; else echo no; fi
  secrets=$(repo_secret_names)
  printf 'Repository secrets: %s\n' "${secrets:-none}"
  if grep -qx "$environment" <<<"$environments"; then
    rules=$(branch_rules)
    printf 'Environment %s branch rules:\n%s\n' "$environment" "${rules:-none}"
    secrets=$(environment_secret_names)
    printf 'Environment secrets: %s\n' "${secrets:-none}"
  else
    printf 'Environment %s: not created\n' "$environment"
  fi
  keys=$(deploy_keys)
  printf 'Deploy keys:\n%s\n' "${keys:-none}"
  id=$(ruleset_id)
  if [[ -n "$id" ]]; then
    show_ruleset "$id"
  else
    printf 'Ruleset "%s": not created\n' "$ruleset_name"
  fi
}

# A repository secret of this name would be readable by a workflow on any branch.
refuse_repository_secret() {
  local secrets
  secrets=$(repo_secret_names)
  if grep -qx "$secret" <<<"$secrets"; then
    die "a repository secret named $secret exists; delete it first"
  fi
}

key() {
  refuse_repository_secret
  printf 'This will, in %s:\n' "$repo"
  printf '  1. create or update the environment %s, admitting the branch main only\n' "$environment"
  printf '  2. add a new write deploy key: %s\n' "$key_title"
  printf '  3. store its private half as the environment secret %s\n' "$secret"
  confirm "Continue?"

  printf '%s' '{"deployment_branch_policy":{"protected_branches":false,"custom_branch_policies":true}}' |
    gh api -X PUT "repos/$repo/environments/$environment" --input - >/dev/null
  local rules
  rules=$(branch_rules)
  if [[ -z "$rules" ]]; then
    gh api -X POST "repos/$repo/environments/$environment/deployment-branch-policies" \
      -f name=main -f type=branch >/dev/null
    rules=$(branch_rules)
  fi
  [[ "$rules" == "branch main" ]] ||
    die "$environment admits more than the branch main; remove the other rules first:
$rules"

  # Global, so the EXIT trap still sees it after this function returns.
  work=$(mktemp -d)
  trap 'rm -rf "$work"' EXIT
  (umask 077 && ssh-keygen -q -t ed25519 -N '' -C "$key_title" -f "$work/key")

  local public_key
  public_key=$(cat "$work/key.pub")
  gh api -X POST "repos/$repo/keys" -f title="$key_title" -f key="$public_key" -F read_only=false >/dev/null
  gh secret set "$secret" --env "$environment" --repo "$repo" <"$work/key"
  rm -rf "$work"

  local keys
  keys=$(deploy_keys)
  printf '\nDone. Deploy keys now:\n%s\n' "$keys"
  echo "Delete any older release key in Settings, Deploy keys: the ruleset lets every deploy key through."
}

ruleset() {
  local before_workflow="$1" id keys secrets workflow
  id=$(ruleset_id)
  if [[ -n "$id" ]]; then
    show_ruleset "$id"
    die "the ruleset \"$ruleset_name\" already exists; nothing was changed"
  fi
  refuse_repository_secret
  secrets=$(environment_secret_names) || die "$environment is not set up; run: $0 key"
  grep -qx "$secret" <<<"$secrets" || die "$environment has no $secret secret; run: $0 key"
  keys=$(deploy_keys)
  [[ "$(grep -c . <<<"$keys")" -eq 1 && "$keys" == *"read_only=false $key_title" ]] ||
    die "expected one write deploy key titled \"$key_title\"; found:
${keys:-none}"

  workflow=$(release_workflow_on_main)
  if ! uses_key "$workflow"; then
    [[ "$before_workflow" == yes ]] ||
      die "the release workflow on main doesn't push with the deploy key yet; merge that change first"
    echo "WARNING: until the new release workflow is on main, a release commits its changelog to"
    echo "main and then fails to push the tag."
  fi

  printf 'This will create the active ruleset "%s" on %s:\n' "$ruleset_name" "$repo"
  echo "  tags v*: only repository admins and deploy keys may create, move or delete them"
  confirm "Continue?"

  # actor_id 5 is the built-in repository admin role.
  id=$(gh api -X POST "repos/$repo/rulesets" --input - --jq .id <<JSON
{
  "name": "$ruleset_name",
  "target": "tag",
  "enforcement": "active",
  "conditions": {"ref_name": {"include": ["refs/tags/v*"], "exclude": []}},
  "rules": [{"type": "creation"}, {"type": "update"}, {"type": "deletion"}],
  "bypass_actors": [
    {"actor_id": 5, "actor_type": "RepositoryRole", "bypass_mode": "always"},
    {"actor_id": null, "actor_type": "DeployKey", "bypass_mode": "always"}
  ]
}
JSON
  )
  printf '\nCreated. GitHub returns:\n'
  show_ruleset "$id"
  local mine
  mine=$(gh api "repos/$repo/rulesets/$id" --jq .current_user_can_bypass)
  [[ "$mine" == always ]] ||
    die "you can't bypass this ruleset (current_user_can_bypass=$mine); check its bypass list in Settings, Rules"
}

command -v gh >/dev/null || die "gh is not installed"

case "${1:-}" in
  check) check ;;
  key) key ;;
  ruleset)
    case "${2:-}" in
      "") ruleset no ;;
      --before-workflow) ruleset yes ;;
      *) die "unknown option: $2" ;;
    esac
    ;;
  *) die "usage: $0 check | key | ruleset [--before-workflow]" ;;
esac
