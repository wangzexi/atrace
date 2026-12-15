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

// The V2 records for this account's stars. The page gives no time for a star, so none is written.
export function recordsFor(source, login) {
  const entry = (kind, native_id, actor, ref, attrs) => ({ type: "entry", source, native_id, container_native_id: "public", actor_native_id: actor,
    kind, ...(ref ? { ref_native_id: ref } : {}), ts: 0, observed_at: Date.now(), state: "live", ...(attrs ? { text: "", attrs } : {}) });
  const repo = card => ({ records: [
    { type: "account", source, native_id: card.owner, name: card.owner, is_self: card.owner === login },
    entry("post", card.fullName, card.owner, null, { name: card.fullName, ...(card.description ? { summary: card.description } : {}), type: "Article", url: `https://github.com/${card.fullName}` }),
  ] });
  return {
    start: { records: [{ type: "account", source, native_id: login, name: login, is_self: true }, { type: "container", source, native_id: "public", kind: "feed" }] },
    repo,
    star: card => ({ records: [...repo(card).records, entry("bookmark", `bookmark:${login}:${card.fullName}`, login, card.fullName)] }),
  };
}
