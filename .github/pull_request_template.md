## Pre-Merge Checklist
If any of these checks are missing, please provide an explanation.

- [ ] I have updated README files, if applicable.
- [ ] I have updated workflows, if applicable.
- [ ] Dependencies in `go.mod` only reference tagged or `main` branch commits.
- [ ] GitHub Actions are pinned to full commit SHAs.
- [ ] No secrets, tokens, or real tenant data appear in code, tests, or logs.
- [ ] New dependencies are named in the PR with the reason each is needed, or there are none.
- [ ] I have run `make pre-pr` and all checks have passed.
