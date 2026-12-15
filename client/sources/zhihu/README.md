# Zhihu data source

Select the signed-in Ego `profileId` in `config.json`. Bun launches `ego-browser nodejs`; set `ATRACE_EGO` to use another executable. The source name defaults to `zhihu` and can be set with `ATRACE_SOURCE`.

From this directory, preview a small sample with a synthetic native ID replaced by your own:

```sh
ATRACE_TARGET=answer:123 bun index.mjs --dry-run
```

`ATRACE_TARGET` accepts comma-separated answer, article and pin native IDs, including the `zhihu:` prefix. `ATRACE_DRY_RUN=1` also prints NDJSON without writing to the core or advancing state. Media is still downloaded and hashed. Set `ATRACE_SERVER` and, if required, `ATRACE_TOKEN` for a write.

Without targets the source reads favorites, own answers, articles and pins, upvotes and highlights. It saves list checkpoints in `state.json` after successful writes. Normal runs read at most ten pages per list; `ATRACE_FULL=1` bypasses checkpoints and limits. Keep development runs small. Refresh reads only requested content and does not change checkpoints. The V1 source did not read comments.

Favorites and highlights become bookmarks. Reactions use stable IDs based on actor and target (and favorite folder for bookmarks); migrated V1 reactions use historical database row IDs and can overlap. Only the first nine images of each item are archived, matching V1.

Exit 0 means success, 10 means sign-in is required, and 11 means blocked; do not retry after 11. Other failures exit 1. Run `bun test` offline; `UPDATE_GOLDEN=1 bun test` updates the synthetic contract fixture.
