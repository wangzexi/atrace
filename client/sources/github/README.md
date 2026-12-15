# GitHub data source

Reads the repositories the signed-in account has starred, through an Ego profile that is signed in to GitHub: it opens `github.com/<you>?tab=stars` like a browser and reads the cards, and calls no API. Select the Ego `profileId` in `config.json`. From this directory, preview one repository with `ATRACE_TARGET=owner/name bun index.mjs --dry-run`. Set `ATRACE_SERVER` for writes, and `ATRACE_TOKEN` if the server requires authentication. `ATRACE_SOURCE` defaults to `github`; `ATRACE_EGO` overrides `ego-browser`.

A starred repository is an Article of its owner (`owner/name` is its native id, its name and summary are the repository's), and the star is a bookmark `bookmark:<you>:owner/name`; GitHub gives no time for a star, so none is written. Stars are read newest first until the one saved in `state.json`, at most ten pages, then stored oldest first. A refresh target is a repository's native id and stores the repository without the star. Likes, forks and update times are left out: they would write a new version of every repository on every run. Exit 0 means success, 10 means sign-in required, 11 means blocked; do not retry after 11.

Run `bun test` offline. `UPDATE_GOLDEN=1 bun test` regenerates the synthetic contract. A live check is needed for GitHub's current page markup.
