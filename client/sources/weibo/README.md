# Weibo data source

Set `uid` in `config.json` to your own numeric Weibo ID and select the signed-in Ego `profileId`. The profile request uses that ID to discover the actual signed-in account via `x-log-uid`. Bun launches `ego-browser nodejs` (override the executable with `ATRACE_EGO`).

From this directory, preview one post using its numeric native ID. Replace the synthetic ID below.

```sh
ATRACE_TARGET=123 bun index.mjs --dry-run
```

Dry runs still read Weibo and hash media. They print NDJSON without contacting the core or advancing local state. `ATRACE_DRY_RUN=1` has the same effect.

For a write, set `ATRACE_SERVER` to the core base URL and supply `ATRACE_TOKEN` if authentication is enabled. The source defaults to `weibo`. Keep the target small for development.

```sh
ATRACE_SOURCE=weibo ATRACE_TARGET=123,456 bun index.mjs
```

Refresh accepts post IDs and plain repost IDs (`announce/weibo:post:123`). It reads the requested posts, embedded originals, up to 20 top-level comments per post and their reply threads. It leaves list checkpoints unchanged.

Without a target, the source scans the signed-in timeline, likes and favorites newest first. After successful writes it saves the newest non-pinned post and each reaction list's newest post ID in `state.json` beside the script. Keep the file with its destination archive. Normal scans stop at those IDs or the page limit of three per reaction list. `ATRACE_FULL=1` bypasses the IDs and the reaction limit. Leave it unset in development.

The timeline is read in passes that are saved after every page (`pass` in `state.json`) and a run stops starting pages after `budgetMinutes` (default 40, optional in `config.json`). A long backfill, or a run that fails or is killed, therefore continues from its last page in the next run instead of starting over. Likes and favorites are read once a timeline pass is complete.

Posts and comments use numeric strings. A quoted post remains a post with a reference. Likes and bookmarks use `kind:actor:target` because Weibo supplies no action ID.

Exit 0 means success, 10 means sign-in is required, and 11 means blocked. Stop scheduling on 11. Other failures exit 1.

Run `bun test` offline. To regenerate the synthetic contract after reviewing a mapping change, run `UPDATE_GOLDEN=1 bun test`. The Go API test uses the same NDJSON and PNG.
