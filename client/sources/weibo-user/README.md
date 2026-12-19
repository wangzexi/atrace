# Weibo data source: another account

Reads the public posts and comments of ONE other Weibo account, the numeric `accountId` in `config.json`. The signed-in Ego `profileId` only supplies a Weibo session; it need not be that account. It reads no likes and no favorites, which are the signed-in user's own (see the `weibo` data source). It refuses a post or profile that is not by the configured account. Copy this folder under a name of your own (for example `weibo-alice`) to read another account; each copy is its own data source and its folder name is its `source`.

From this directory, preview one post with `ATRACE_TARGET=<post id> bun index.mjs --dry-run`. Set `ATRACE_SERVER` for writes, and `ATRACE_TOKEN` if the server requires authentication. `ATRACE_EGO` overrides `ego-browser`. Posts and comments use the same native ids as the `weibo` source. Exit 0 means success, 10 means sign-in required, 11 means blocked; do not retry after 11.

Posts are read in passes that are saved after every page (`pass` in `state.json`). A run stops starting pages after `budgetMinutes` (default 40, optional in `config.json`), so a long backfill, or a run that fails or is killed, continues from its last page in the next run. `ATRACE_FULL=1` starts a pass that ignores the newest saved post.

Run `bun test` offline. `UPDATE_GOLDEN=1 bun test` regenerates the synthetic contract.
