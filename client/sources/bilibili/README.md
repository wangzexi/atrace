# Bilibili data source

Select the signed-in Ego `profileId` in `config.json`. Bun launches `ego-browser nodejs` (override the executable with `ATRACE_EGO`).

From this directory, preview a small sample by native ID:

```sh
ATRACE_TARGET=dynamic:101,video:BV1234567890 bun index.mjs --dry-run
```

Dry runs still read Bilibili and hash media. They print NDJSON without contacting the core or advancing local state. `ATRACE_DRY_RUN=1` has the same effect. For a write, set `ATRACE_SERVER` to the core base URL and supply `ATRACE_TOKEN` if authentication is enabled. `ATRACE_SOURCE` defaults to `bilibili`.

Refresh reads only the requested videos or own dynamics. Plain reposts can also be requested by `announce/bilibili:dynamic:101`. As in the previous source, comments and other people's dynamic targets are not read.

Without targets, the source reads the signed-in account's coins, likes, favorite folders, and own dynamics. Coins and favorites become bookmarks; folders do not become containers. It reads the first page of coins and likes and up to ten pages per folder and dynamics. After successful writes it saves list checkpoints in `state.json` beside the script. Keep the file with its destination archive. `ATRACE_FULL=1` bypasses checkpoints and page limits for folders and dynamics. Keep targets small during development.

Video and dynamic IDs retain their migrated prefixes; plain forwards retain their migrated announce IDs. Likes and bookmarks use stable IDs derived from the actor, target, and, for bookmarks, folder. Migrated reactions keyed by historical database row numbers can overlap with the first scan.

Exit 0 means success, 10 means sign-in is required, and 11 means blocked. Stop scheduling on 11. Other failures exit 1.

Run `bun test` offline. To regenerate the synthetic contract after reviewing a mapping change, run `UPDATE_GOLDEN=1 bun test`. The Go API test uses the same NDJSON and PNG.
