// These come from config.json.
const REPO = typeof ATRACE_CONFIG === "object" ? ATRACE_CONFIG.repository : "";
const BRANCH = typeof ATRACE_CONFIG === "object" ? ATRACE_CONFIG.branch : "";
const AUTHOR = typeof ATRACE_CONFIG === "object" ? ATRACE_CONFIG.authorId : "";
const AUTHOR_NAME = typeof ATRACE_CONFIG === "object" ? ATRACE_CONFIG.authorName : "";
const AUTHOR_URL = typeof ATRACE_CONFIG === "object" ? ATRACE_CONFIG.authorUrl : "";
const OBSERVED_BY = "github";
const RAW = `https://raw.githubusercontent.com/${REPO}/${BRANCH}`;
const IMAGE_TYPES = { png: "image/png", jpg: "image/jpeg", jpeg: "image/jpeg", gif: "image/gif", webp: "image/webp", svg: "image/svg+xml" };

function encodePath(path) {
  return path.split("/").map(encodeURIComponent).join("/");
}

// The front matter is a few `key: "value"` lines between two `---` lines.
function parseArticle(source) {
  const match = source.match(/^---\r?\n([\s\S]*?)\r?\n---\r?\n?([\s\S]*)$/);
  const meta = {};
  if (match) {
    for (const line of match[1].split(/\r?\n/)) {
      const pair = line.match(/^([A-Za-z_][\w-]*):\s*"?(.*?)"?\s*$/);
      if (pair) meta[pair[1]] = pair[2];
    }
  }
  return { meta, body: (match ? match[2] : source).trim() };
}

// "2026-06-17 01:54:00 +0800" → ISO time.
function timeOf(value) {
  const match = String(value || "").match(/^(\d{4}-\d{2}-\d{2}) (\d{2}:\d{2}:\d{2}) ([+-]\d{2})(\d{2})$/);
  const parsed = match ? Date.parse(`${match[1]}T${match[2]}${match[3]}:${match[4]}`) : Date.parse(value || "");
  return Number.isFinite(parsed) ? new Date(parsed).toISOString() : undefined;
}

async function sha256Hex(text) {
  const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(text));
  return Array.from(new Uint8Array(digest), byte => byte.toString(16).padStart(2, "0")).join("");
}

// The files of an uncompressed tar archive as a map of path → bytes, with the
// archive's top-level directory removed. Long names come from pax headers or
// the ustar prefix field.
function parseTar(bytes) {
  const decoder = new TextDecoder();
  const field = (start, end) => decoder.decode(bytes.subarray(start, end)).replace(/\0.*$/s, "");
  const files = new Map();
  let offset = 0;
  let paxPath = "";
  while (offset + 512 <= bytes.length && bytes[offset] !== 0) {
    const size = parseInt(field(offset + 124, offset + 136).trim() || "0", 8);
    const type = String.fromCharCode(bytes[offset + 156]);
    const body = bytes.subarray(offset + 512, offset + 512 + size);
    if (type === "x") {
      const record = decoder.decode(body).match(/\d+ path=([^\n]*)\n/);
      paxPath = record ? record[1] : "";
    } else if (type === "0") {
      const prefix = field(offset + 345, offset + 500);
      const path = paxPath || (prefix ? `${prefix}/` : "") + field(offset, offset + 100);
      files.set(path.slice(path.indexOf("/") + 1), body);
      paxPath = "";
    }
    offset += 512 + Math.ceil(size / 512) * 512;
  }
  return files;
}

// The article directories: every top-level directory with a README.md.
function readmePaths(files) {
  return [...files.keys()].filter(path => /^[^/.][^/]*\/README\.md$/.test(path));
}

function authorDocument() {
  return { type: "Person", id: AUTHOR, name: AUTHOR_NAME, url: AUTHOR_URL };
}

// One article: an Article and a Create, and the images it uses from its own
// assets/ directory (the URL they are registered under, the type and the path in
// the archive). Formats outside IMAGE_TYPES keep their GitHub URL only and are not
// attached.
async function articleDocuments(directory, source) {
  const { meta, body } = parseArticle(source);
  const title = (body.match(/^#\s+(.+)$/m) || [])[1]?.trim() || directory;
  // The title is the document's own field: the text does not open with it again.
  const heading = `# ${title}`;
  const text = body.trimStart().startsWith(heading) ? body.trimStart().slice(heading.length).trim() : body;
  const images = [];
  const seen = new Set();
  for (const link of body.matchAll(/!\[[^\]]*\]\((assets\/[^)\s]+)\)|<img[^>]+src="(assets\/[^"]+)"/g)) {
    const relative = decodeURIComponent(link[1] || link[2]);
    if (seen.has(relative)) continue;
    seen.add(relative);
    const mime = IMAGE_TYPES[relative.split(".").pop().toLowerCase()];
    if (!mime) continue;
    images.push({ relative, mime, url: `${RAW}/${encodePath(`${directory}/${relative}`)}`, path: `${directory}/${relative}` });
  }
  const attachment = images.map(image => ({ type: "Image", url: image.url }));
  const id = `github:article:${meta.id || (await sha256Hex(directory)).slice(0, 12)}`;
  const published = timeOf(meta.created_at);
  const updated = timeOf(meta.updated_at);
  return {
    images,
    entries: [
      {
        role: "post",
        document: {
          type: "Article",
          id,
          name: title,
          attributedTo: AUTHOR,
          mediaType: "text/markdown",
          content: text,
          url: `https://github.com/${REPO}/tree/${BRANCH}/${encodePath(directory)}`,
          ...(published ? { published } : {}),
          ...(updated ? { updated } : {}),
          ...(attachment.length ? { attachment } : {}),
        },
      },
      { role: "create", document: { type: "Create", actor: AUTHOR, object: id, ...(published ? { published } : {}) } },
    ],
  };
}

// ==== side effects below
