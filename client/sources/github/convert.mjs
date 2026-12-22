// github.com paths that look like owner/name but are not a repository.
const NOT_OWNERS = new Set(["topics", "orgs", "sponsors", "settings", "marketplace", "features", "search", "stars",
  "collections", "trending", "login", "logout", "notifications", "explore", "issues", "pulls", "codespaces", "users"]);

// The repository a github.com path names, or null.
export function repoOfHref(href) {
  const found = /^\/([A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)\/([A-Za-z0-9._-]+)$/.exec(String(href || "").split(/[?#]/)[0]);
  if (!found || NOT_OWNERS.has(found[1].toLowerCase())) return null;
  return { owner: found[1], name: found[2], fullName: `${found[1]}/${found[2]}` };
}

// A card from what the page shows for one starred repository; null when it is not a repository.
// What changes from visit to visit (stars, forks, update time, language, topics) is left out: it would make
// every run write a new version of every repository.
export function cardOf(item) {
  const repo = repoOfHref(item?.href);
  if (!repo) return null;
  return { ...repo, description: String(item.description || "").replace(/\s+/g, " ").trim() };
}

// A target is a repository's native id, owner/name.
export function targetRepoOf(target) {
  return /^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?\/[A-Za-z0-9._-]+$/.test(target) ? target : "";
}

// The records for this account's stars. The page gives no time for a star, so none is written.
export function recordsFor(source, login) {
  const account = id => ({ type: "account", source, id, name: id, raw: null });
  const repo = card => ({ records: [
    account(card.owner),
    { type: "post", source, id: card.fullName, author: card.owner, text: card.description || null, title: card.fullName, url: `https://github.com/${card.fullName}`, files: [], ts: null, raw: null },
  ] });
  return {
    start: { records: [account(login)] },
    repo,
    star: card => ({ records: [...repo(card).records, { type: "bookmark", source, id: `bookmark:${login}:${card.fullName}`, author: login, ref: card.fullName, ts: null, raw: null }] }),
  };
}
