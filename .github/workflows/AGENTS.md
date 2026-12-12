# GitHub Actions

- The branch ruleset requires the `go-ci` check. Preserve its name and
  coverage of PRs and pushes to `master`. Keep action references pinned
  to full commit SHAs.
- A tag can trigger publication independently of PR checks. Keep the release
  checks aligned with normal CI. Dependency upgrades in `latest-deps-ci.yml`
  are disposable compatibility experiments. Its Go-only diff check allows
  intentional module drift and should stay isolated from release checks.
- A Linux runner alone can miss Windows-only dependencies. Keep the release
  OS lists in `.goreleaser.yaml` and `scripts/gen-third-party-notices.sh`
  aligned. Check both the notice entry and saved license for `mousetrap`
  when changing packaging.
