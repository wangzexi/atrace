# X data source

Select a signed-in Ego `profileId` in `config.json`. From this directory, preview a small sample with `ATRACE_TARGET=123 bun index.mjs --dry-run`. Set `ATRACE_SERVER` for writes, and `ATRACE_TOKEN` if the server requires authentication. `ATRACE_SOURCE` defaults to `x`; `ATRACE_EGO` overrides `ego-browser`. `ATRACE_DRY_RUN=1` also prints NDJSON without writes or checkpoints. Media is still downloaded and hashed.

Refresh accepts comma-separated numeric post IDs or repost IDs such as `announce/x:post:123`; it reads each post and up to 100 replies from its detail page. Normal runs read the signed-in account's posts, reposts, replies, likes and bookmarks. The source saves list checkpoints in `state.json` after successful writes. Keep it with its destination archive. Normal runs read at most ten pages of each post list and three pages of each reaction list. `ATRACE_FULL=1` bypasses checkpoints and limits; leave it unset in development.

Posts, comments, accounts and reposts use the migration's native IDs. Likes and bookmarks use stable `kind:actor:target` IDs because X supplies no action ID; migrated reactions keyed by historical database rows can overlap. Attachment URLs have query strings removed; downloads use the original URL. Exit 0 means success, 10 means sign-in required, and 11 means blocked; do not retry after 11.

Run `bun test` offline. `UPDATE_GOLDEN=1 bun test` regenerates the synthetic contract. A live check is needed for X's current page and GraphQL response shapes.
