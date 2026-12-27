# 0004. Protect main with a ruleset and squash-merge pull requests

Status: accepted

## Context

`main` is the source of truth and also the branch that deploys to production.
Nothing broken should reach it, even though there is only one developer.

## Decision

- A GitHub **ruleset** on the default branch with no bypass actors:
  changes only arrive through a pull request.
- Four required status checks: `test`, `lint`, `vulncheck` and `image`. The
  front end later added `web` and `e2e`.
- Pull requests are **squash-merged**, and the PR title is the commit message
  in Conventional Commits format (`feat:`, `fix:`, `ci:`...).
- Feature branches are deleted after the merge.

## Alternatives considered

- **Push directly to main:** fastest, but a failing change goes straight to
  production.
- **Merge commits or rebase merges:** keep every small commit, which makes the
  history on `main` long and noisy.
- **Classic branch protection:** works too, but rulesets are the newer,
  recommended feature.

## Consequences

- One commit per change on `main`, easy to read and to revert.
- Every change runs the full CI before the deploy.
- Small extra work for each change (branch, PR, wait for checks).
