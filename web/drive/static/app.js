// Loft drive: browse, search, preview and manage the files in your R2 bucket.
// Plain JavaScript, no build step. The server sends the whole bucket listing once;
// folders, search and sorting are all worked out here.

// MARK: - Helpers

const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => [...root.querySelectorAll(sel)];

function h(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(props)) {
    if (v == null || v === false) continue;
    if (k === "class") node.className = v;
    else if (k === "text") node.textContent = v;
    else if (k.startsWith("on")) node.addEventListener(k.slice(2), v);
    else if (k in node && typeof v !== "string") node[k] = v;
    else node.setAttribute(k, v === true ? "" : v);
  }
  for (const c of children.flat()) {
    if (c == null || c === false) continue;
    node.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return node;
}

function icon(name, cls = "") {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("class", ("i " + cls).trim());
  svg.setAttribute("aria-hidden", "true");
  const use = document.createElementNS("http://www.w3.org/2000/svg", "use");
  use.setAttribute("href", "#i-" + name);
  svg.append(use);
  return svg;
}

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" });
const numberFmt = new Intl.NumberFormat();

function formatSize(bytes) {
  if (bytes < 1000) return bytes + " B";
  const units = ["KB", "MB", "GB", "TB"];
  let v = bytes, i = -1;
  do { v /= 1000; i++; } while (v >= 1000 && i < units.length - 1);
  return (v >= 100 ? v.toFixed(0) : v.toFixed(1)).replace(/\.0$/, "") + " " + units[i];
}

const timeFmt = new Intl.DateTimeFormat(undefined, { hour: "numeric", minute: "2-digit" });
const dateFmt = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short", year: "numeric" });
const fullFmt = new Intl.DateTimeFormat(undefined, { dateStyle: "full", timeStyle: "short" });

function formatDate(ms) {
  if (!ms) return "—";
  const d = new Date(ms), now = new Date();
  const diff = (now - d) / 1000;
  if (diff < 60) return "Just now";
  if (diff < 3600) return Math.floor(diff / 60) + " min ago";
  const startOfDay = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  if (ms >= startOfDay) return "Today, " + timeFmt.format(d);
  if (ms >= startOfDay - 86400000) return "Yesterday, " + timeFmt.format(d);
  return dateFmt.format(d);
}

function plural(n, word) { return numberFmt.format(n) + " " + word + (n === 1 ? "" : "s"); }

function encodePath(key) { return key.split("/").map(encodeURIComponent).join("/"); }
const fileQuery = (f) => "key=" + encodeURIComponent(f.key) + (f.private ? "&p=1" : "");
const rawURL = (f, download) => "/_loft/api/raw?" + fileQuery(f) + (download ? "&dl=1" : "");
// Private files have no public link: the public domain blocks them.
const publicLink = (f) => S.publicURL && !f.private ? S.publicURL + "/" + encodePath(f.key) : "";
const folderHref = (prefix) => prefix ? "#/f/" + encodePath(prefix) : "#/";

function splitName(name) {
  const dot = name.lastIndexOf(".");
  return dot > 0 ? [name.slice(0, dot), name.slice(dot)] : [name, ""];
}

async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    const ta = h("textarea");
    ta.value = text;
    document.body.append(ta);
    ta.select();
    document.execCommand("copy");
    ta.remove();
  }
}

function download(url) {
  const a = h("a", { href: url, download: "" });
  document.body.append(a);
  a.click();
  a.remove();
}

const debounce = (fn, ms) => {
  let t;
  return (...args) => { clearTimeout(t); t = setTimeout(() => fn(...args), ms); };
};

// MARK: - File kinds

const EXT = {};
const addKind = (kind, list) => list.split(" ").forEach((e) => (EXT[e] = kind));
addKind("image", "png jpg jpeg gif webp avif svg bmp ico heic heif tif tiff jfif");
addKind("video", "mp4 mov webm m4v mkv avi ogv 3gp");
addKind("audio", "mp3 wav m4a aac flac ogg oga opus aiff aif mid");
addKind("pdf", "pdf");
addKind("code", "js mjs cjs ts tsx jsx go rs swift py rb java kt kts c h cc cpp hpp m cs php sh zsh bash fish sql html htm css scss sass less vue svelte lua pl r dart toml yaml yml json jsonc xml plist ini conf cfg env gradle tf proto graphql");
addKind("text", "txt md markdown log csv tsv srt vtt");
addKind("doc", "doc docx odt rtf pages xls xlsx ods numbers ppt pptx odp key epub");
addKind("archive", "zip tar gz tgz bz2 xz 7z rar dmg iso pkg zst jar apk");

const KIND = {
  image: { icon: "image", label: "Image" },
  video: { icon: "video", label: "Video" },
  audio: { icon: "music", label: "Audio" },
  pdf: { icon: "pdf", label: "PDF document" },
  code: { icon: "code", label: "Code" },
  text: { icon: "file-text", label: "Text" },
  doc: { icon: "file-text", label: "Document" },
  archive: { icon: "archive", label: "Archive" },
  other: { icon: "file", label: "File" },
};

const SECTIONS = {
  files: { title: "My files" },
  recent: { title: "Recent" },
  images: { title: "Images", kinds: ["image"], color: "image" },
  videos: { title: "Videos", kinds: ["video"], color: "video" },
  audio: { title: "Audio", kinds: ["audio"], color: "audio" },
  documents: { title: "Documents", kinds: ["pdf", "text", "code", "doc"], color: "doc" },
  archives: { title: "Archives", kinds: ["archive"], color: "archive" },
  private: { title: "Private", test: (f) => f.private },
};
const inSection = (sec, f) => sec.test ? sec.test(f) : sec.kinds.includes(f.kind);

// Upload visibility is set per sidebar type, with everything else under "other".
const UPLOAD_CATEGORIES = [
  { id: "images", label: "Images", icon: "image", cls: "k-image" },
  { id: "videos", label: "Videos", icon: "video", cls: "k-video" },
  { id: "audio", label: "Audio", icon: "music", cls: "k-audio" },
  { id: "documents", label: "Documents", icon: "file-text", cls: "k-doc" },
  { id: "archives", label: "Archives", icon: "archive", cls: "k-archive" },
  { id: "other", label: "Everything else", icon: "file", cls: "k-other" },
];
const uploadCategory = (kind) => UPLOAD_CATEGORIES.find((c) => SECTIONS[c.id]?.kinds?.includes(kind))?.id || "other";
// Without settings (they failed to load), uploads stay private.
const privateByDefault = (name) => S.settings?.privateByDefault[uploadCategory(kindOf(extOf(name)))] ?? true;

const extOf = (name) => { const d = name.lastIndexOf("."); return d > 0 ? name.slice(d + 1).toLowerCase() : ""; };
const kindOf = (ext) => EXT[ext] || "other";

// MARK: - State

const store = {
  get(k, fallback) { try { return JSON.parse(localStorage.getItem("loft:" + k)) ?? fallback; } catch { return fallback; } },
  set(k, v) { try { localStorage.setItem("loft:" + k, JSON.stringify(v)); } catch {} },
  remove(k) { try { localStorage.removeItem("loft:" + k); } catch {} },
};

const S = {
  bucket: "",
  publicURL: "",
  authRequired: false,
  objects: [],
  version: null, // of the server's listing; null once changed here
  changes: 0, // bumped by every local change, so older listings can be told apart
  saving: 0, // changes the server hasn't confirmed
  stale: false,
  files: [],
  folders: new Map(), // key ("a/b/") -> folder
  items: new Map(), // key -> file or folder
  filesIn: new Map(), // folder key ("" for root) -> files
  foldersIn: new Map(), // folder key -> child folders
  loaded: false,
  loadedAt: 0,
  settings: null,
  route: { section: "files", path: "" },
  query: "",
  layout: store.get("layout", "grid"),
  sorts: store.get("sorts", { folder: { by: "modified", dir: -1 }, other: { by: "modified", dir: -1 } }),
  current: { mode: "folder", folders: [], files: [] },
  visible: [],
  selected: new Set(),
  anchor: null,
  focus: null,
  pendingSelect: null,
};

// MARK: - Model

function buildModel(objects) {
  const folders = new Map();
  const files = [];
  const ensure = (key) => {
    let f = folders.get(key);
    if (!f) {
      const trimmed = key.slice(0, -1);
      const cut = trimmed.lastIndexOf("/");
      f = { type: "folder", key, name: trimmed.slice(cut + 1) || "/", parent: trimmed.slice(0, cut + 1), size: 0, count: 0, modified: 0 };
      folders.set(key, f);
      if (f.parent) ensure(f.parent);
    }
    return f;
  };
  for (const o of objects) {
    if (o.k.endsWith("/")) {
      const f = ensure(o.k);
      f.modified = Math.max(f.modified, o.m);
      continue;
    }
    const cut = o.k.lastIndexOf("/");
    const name = o.k.slice(cut + 1);
    const ext = extOf(name);
    files.push({ type: "file", key: o.k, name, dir: o.k.slice(0, cut + 1), ext, kind: kindOf(ext), size: o.s, modified: o.m, private: !!o.p, thumb: o.t });
    for (let p = o.k.slice(0, cut + 1); p; p = folders.get(p).parent) {
      const f = ensure(p);
      f.size += o.s;
      f.count++;
      f.modified = Math.max(f.modified, o.m);
    }
  }
  const filesIn = new Map(), foldersIn = new Map(), items = new Map();
  const push = (map, k, v) => { const a = map.get(k); a ? a.push(v) : map.set(k, [v]); };
  for (const f of files) { push(filesIn, f.dir, f); items.set(f.key, f); }
  for (const f of folders.values()) { push(foldersIn, f.parent, f); items.set(f.key, f); }
  Object.assign(S, { objects, files, folders, filesIn, foldersIn, items });
}

function stats() {
  const by = { images: 0, videos: 0, audio: 0, documents: 0, archives: 0, other: 0 };
  const counts = { images: 0, videos: 0, audio: 0, documents: 0, archives: 0 };
  let total = 0;
  for (const f of S.files) {
    total += f.size;
    const sec = Object.keys(counts).find((s) => SECTIONS[s].kinds.includes(f.kind));
    if (sec) { by[sec] += f.size; counts[sec]++; } else by.other += f.size;
  }
  return { total, by, counts };
}

// MARK: - Data

async function api(path, { method = "GET", body } = {}) {
  const headers = {};
  if (method !== "GET") headers["X-Loft"] = "1";
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const res = await fetch(path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  const data = await res.json().catch(() => ({}));
  if (res.status === 401 && path !== "/_loft/api/login") {
    showLogin();
    throw new Error("Signed out");
  }
  if (!res.ok) throw new Error(data.error || res.statusText || "Request failed");
  return data;
}

let loading = null;
async function load({ quiet = false } = {}) {
  if (loading) return loading;
  const btn = $("#refresh-button");
  btn.classList.add("on");
  const before = S.changes;
  loading = (async () => {
    try {
      const data = await api("/_loft/api/objects" + (S.version ? "?v=" + S.version : ""));
      if (S.changes !== before || S.saving) {
        S.stale = true; // listed before a change made here, which it would undo
        return;
      }
      S.loadedAt = Date.now();
      if (data.unchanged) return;
      S.version = data.version;
      buildModel(data.objects);
      S.loaded = true;
      render({ keepScroll: true });
      saveCopy();
    } catch (err) {
      if (!quiet && err.message !== "Signed out") toast(err.message, { error: true });
      if (!S.loaded) renderError(err);
    } finally {
      btn.classList.remove("on");
      loading = null;
      reloadIfStale();
    }
  })();
  return loading;
}

function reloadIfStale() {
  if (!S.stale || S.saving || loading || $("#app").hidden) return;
  S.stale = false;
  load({ quiet: true });
}

// The listing is kept in this browser so the drive opens instantly, then catches
// up with the bucket. Signing out removes it.
const saveCopy = debounce(() => {
  if (!S.loaded) return;
  const { bucket, publicURL, authRequired, version, objects } = S;
  store.set("drive", { bucket, publicURL, authRequired, version, objects });
}, 300);

function openCopy() {
  const copy = store.get("drive", null);
  if (!copy) return;
  const { objects, ...rest } = copy;
  Object.assign(S, rest, { loaded: true });
  buildModel(objects);
}

function forget() {
  store.remove("drive");
  Object.assign(S, { loaded: false, version: null, stale: false });
  S.changes++;
  buildModel([]);
  lists = [];
  onScreen.clear();
  content().replaceChildren();
}

function setObjects(objects) {
  S.changes++;
  S.version = null;
  buildModel(objects);
  render({ keepScroll: true });
  saveCopy();
}

// Shows a change straight away and saves it in the background, in order. If
// saving fails, the real listing is loaded back. Resolves to whether it worked.
let saves = Promise.resolve();
function change(objects, path, body) {
  S.saving++;
  setObjects(objects);
  const save = saves.then(async () => {
    try {
      await api(path, { method: "POST", body });
      return true;
    } catch (err) {
      S.stale = true;
      if (err.message !== "Signed out") toast(err.message, { error: true });
      return false;
    } finally {
      S.saving--;
      S.loadedAt = Date.now();
      reloadIfStale();
    }
  });
  saves = save;
  return save;
}

function covers(keys) {
  const exact = new Set(keys), folders = keys.filter((k) => k.endsWith("/"));
  return (key) => exact.has(key) || folders.some((f) => key.startsWith(f));
}

// Like the server, keeps a folder when the last thing in it goes.
function keepParents(objects, removed) {
  const parents = new Set(removed.map((k) => k.slice(0, k.replace(/\/$/, "").lastIndexOf("/") + 1)));
  for (const p of parents) {
    if (p && !objects.some((o) => o.k.startsWith(p))) objects.push({ k: p, s: 0, m: Date.now() });
  }
  return objects;
}

function removeItems(items) {
  const keys = items.map((i) => i.key), gone = covers(keys);
  return change(keepParents(S.objects.filter((o) => !gone(o.k)), keys), "/_loft/api/delete", { keys });
}

// A moved file keeps its old thumbnail address, which this browser already has.
const keepThumb = (o) => thumbURL({ key: o.k, private: o.p, modified: o.m, thumb: o.t });

function moveItems(moves) {
  const objects = S.objects.map((o) => {
    const m = moves.find(({ from }) => o.k === from || (from.endsWith("/") && o.k.startsWith(from)));
    return m ? { ...o, k: m.to + o.k.slice(m.from.length), t: keepThumb(o) } : o;
  });
  return change(keepParents(objects, moves.map((m) => m.from)), "/_loft/api/move", { moves });
}

// MARK: - Routing

function parseRoute() {
  const hash = decodeURI(location.hash.slice(1) || "/");
  if (hash.startsWith("/f/")) {
    let path = location.hash.slice(4).split("/").map((s) => { try { return decodeURIComponent(s); } catch { return s; } }).join("/");
    if (path && !path.endsWith("/")) path += "/";
    return { section: "files", path };
  }
  const name = hash.slice(1);
  if (SECTIONS[name] && name !== "files") return { section: name, path: "" };
  return { section: "files", path: "" };
}

function onRoute() {
  S.route = parseRoute();
  S.selected.clear();
  S.anchor = S.focus = null;
  if (S.query) {
    S.query = "";
    $("#search").value = "";
  }
  $("#app").classList.remove("nav-open");
  content().scrollTop = 0;
  render();
}

function navigate(href) {
  if (location.hash === href || (href === "#/" && !location.hash)) onRoute();
  else location.hash = href;
}

// MARK: - View

function sortFor(mode) { return mode === "folder" ? S.sorts.folder : S.sorts.other; }

function compareBy({ by, dir }) {
  return (a, b) => {
    let r = 0;
    if (by === "modified") r = a.modified - b.modified;
    else if (by === "size") r = a.size - b.size;
    return (r || collator.compare(a.name, b.name)) * (by === "name" ? dir : r ? dir : 1);
  };
}

function computeView() {
  const { section, path } = S.route;
  const sec = SECTIONS[section];
  const filtered = sec.kinds || sec.test;
  const q = S.query.trim().toLowerCase();
  let folders = [], files = [], mode;
  if (q) {
    mode = "search";
    const tokens = q.split(/\s+/);
    const score = (item) => {
      const hay = item.key.toLowerCase();
      if (!tokens.every((t) => hay.includes(t))) return -1;
      const name = item.name.toLowerCase();
      return tokens.every((t) => name.includes(t)) ? (name.startsWith(tokens[0]) ? 2 : 1) : 0;
    };
    const rank = (list) => list.map((i) => [i, score(i)]).filter(([, s]) => s >= 0);
    const cmp = compareBy(sortFor(mode));
    const order = (a, b) => b[1] - a[1] || cmp(a[0], b[0]);
    if (!filtered) folders = rank([...S.folders.values()]).sort(order).map(([i]) => i).slice(0, 200);
    files = rank(filtered ? S.files.filter((f) => inSection(sec, f)) : S.files).sort(order).map(([i]) => i).slice(0, 1000);
  } else if (section === "files") {
    mode = "folder";
    folders = [...(S.foldersIn.get(path) || [])];
    files = [...(S.filesIn.get(path) || [])];
    const s = sortFor(mode);
    folders.sort(compareBy(s));
    files.sort(compareBy(s));
  } else if (section === "recent") {
    mode = "recent";
    files = [...S.files].sort((a, b) => b.modified - a.modified).slice(0, 300);
  } else {
    mode = "type";
    files = S.files.filter((f) => inSection(sec, f)).sort(compareBy(sortFor(mode)));
  }
  return { mode, folders, files };
}

// MARK: - Rendering

const content = () => $("#content");

function render({ keepScroll = false } = {}) {
  const scroll = content().scrollTop;
  S.current = computeView();
  S.visible = [...S.current.folders, ...S.current.files];
  const keys = new Set(S.visible.map((i) => i.key));
  for (const k of S.selected) if (!keys.has(k)) S.selected.delete(k);
  if (S.pendingSelect && keys.has(S.pendingSelect)) {
    S.selected = new Set([S.pendingSelect]);
    S.anchor = S.focus = S.pendingSelect;
  }

  renderSidebar();
  renderTitle();
  renderSortButton();
  $$("#view-toggle button").forEach((b) => b.classList.toggle("on", b.dataset.view === S.layout));

  const root = content();
  lists = [];
  if (!S.loaded) {
    root.replaceChildren(h("div", { class: "skeleton-grid" }, Array.from({ length: 12 }, () => h("div", { class: "skeleton" }))));
  } else if (!S.visible.length) {
    root.replaceChildren(emptyState());
  } else {
    root.replaceChildren(S.layout === "list" ? listView() : gridView());
    drawLists();
  }
  if (keepScroll) {
    root.scrollTop = scroll;
    drawLists();
  }
  paintSelection();
  if (S.pendingSelect) {
    scrollToKey(S.pendingSelect, "center");
    S.pendingSelect = null;
  }
}

function renderError(err) {
  content().replaceChildren(h("div", { class: "empty" },
    h("div", { class: "empty-art" }, icon("alert")),
    h("h2", { text: "Couldn't reach your bucket" }),
    h("p", { text: err.message }),
    h("button", { class: "btn", onclick: () => load() }, icon("refresh"), "Try again")));
}

function renderSidebar() {
  $("#bucket-name").textContent = S.bucket;
  const section = S.route.section;
  $$("#nav a").forEach((a) => a.classList.toggle("on", !S.query && a.dataset.section === section));
  if (!S.loaded) return;
  const st = stats();
  st.counts.private = S.files.filter((f) => f.private).length;
  for (const [sec, n] of Object.entries(st.counts)) {
    const span = $(`[data-count="${sec}"]`);
    if (span) span.textContent = n ? numberFmt.format(n) : "";
  }
  $("#storage-used").textContent = formatSize(st.total) + " used";
  $("#storage-count").textContent = "· " + plural(S.files.length, "file");
  const colors = { images: "image", videos: "video", audio: "audio", documents: "doc", archives: "archive", other: "other" };
  const labels = { images: "Images", videos: "Videos", audio: "Audio", documents: "Docs", archives: "Archives", other: "Other" };
  const parts = Object.entries(st.by).filter(([, v]) => v > 0).sort((a, b) => b[1] - a[1]);
  $("#storage-bar").replaceChildren(...parts.map(([k, v]) => {
    const seg = h("span", { title: `${labels[k]}: ${formatSize(v)}` });
    seg.style.flex = String(v);
    seg.style.background = `var(--k-${colors[k]})`;
    return seg;
  }));
  $("#storage-legend").replaceChildren(...parts.slice(0, 4).map(([k, v]) => {
    const dot = h("i");
    dot.style.background = `var(--k-${colors[k]})`;
    return h("span", {}, dot, `${labels[k]} ${formatSize(v)}`);
  }));
}

function renderTitle() {
  const title = $("#title");
  const { mode, folders, files } = S.current;
  const count = folders.length + files.length;
  if (mode === "search") {
    const scope = S.route.section !== "files" && S.route.section !== "recent" ? " in " + SECTIONS[S.route.section].title : "";
    title.replaceChildren(h("span", { class: "crumb", text: `Results for “${S.query.trim()}”` }),
      h("span", { class: "sub", text: (count >= 1000 ? "1,000+ items" : plural(count, "item")) + scope }));
    document.title = `Search · Loft`;
    return;
  }
  if (mode === "folder") {
    const path = S.route.path;
    const crumbs = [h(path ? "a" : "span", { class: "crumb", href: path ? "#/" : null, "data-drop": "" }, "My files")];
    const parts = path.split("/").filter(Boolean);
    parts.forEach((p, i) => {
      const prefix = parts.slice(0, i + 1).join("/") + "/";
      crumbs.push(icon("chevron-right", "crumb-sep"));
      const last = i === parts.length - 1;
      crumbs.push(h(last ? "span" : "a", { class: "crumb", href: last ? null : folderHref(prefix), "data-drop": prefix }, p));
    });
    title.replaceChildren(...crumbs);
    document.title = (parts.at(-1) || "My files") + " · Loft";
    return;
  }
  const sec = SECTIONS[S.route.section];
  const size = files.reduce((n, f) => n + f.size, 0);
  title.replaceChildren(h("span", { class: "crumb", text: sec.title }),
    S.loaded ? h("span", { class: "sub", text: mode === "recent" ? "Latest changes" : `${plural(files.length, "file")} · ${formatSize(size)}` }) : null);
  document.title = sec.title + " · Loft";
}

function renderSortButton() {
  const s = sortFor(S.current.mode);
  const sortable = S.current.mode !== "recent";
  $("#sort").hidden = !sortable;
  $("#sort-label").textContent = { name: "Name", modified: "Last modified", size: "Size" }[s.by];
  $("#sort-dir use").setAttribute("href", s.dir > 0 ? "#i-arrow-up" : "#i-arrow-down");
}

function emptyState() {
  const { mode } = S.current;
  if (mode === "search") {
    return h("div", { class: "empty" }, h("div", { class: "empty-art" }, icon("search")),
      h("h2", { text: "No matches" }), h("p", { text: "Nothing matched “" + S.query.trim() + "”. Try part of a name or a folder." }));
  }
  if (mode === "folder") {
    const root = !S.route.path;
    return h("div", { class: "empty" }, h("div", { class: "empty-art" }, icon(root ? "cloud" : "folder")),
      h("h2", { text: root ? "Your bucket is empty" : "This folder is empty" }),
      h("p", { text: "Drop files anywhere on this page, or use the button below." }),
      h("button", { class: "btn btn-primary", onclick: () => $("#file-input").click() }, icon("upload"), "Upload files"));
  }
  const sec = SECTIONS[S.route.section];
  if (S.route.section === "private") {
    return h("div", { class: "empty" }, h("div", { class: "empty-art" }, icon("lock")),
      h("h2", { text: "No private files" }),
      h("p", { text: "Only you can open private files, through this drive. Choose which kinds of upload are private in Settings." }),
      h("button", { class: "btn", onclick: settingsDialog }, icon("sliders"), "Settings"));
  }
  return h("div", { class: "empty" }, h("div", { class: "empty-art" }, icon(mode === "recent" ? "clock" : KIND[sec.kinds[0]].icon)),
    h("h2", { text: mode === "recent" ? "Nothing yet" : "No " + sec.title.toLowerCase() }),
    h("p", { text: "Files you upload will show up here." }));
}

// Only the rows near the screen exist. Each list pads itself for the rest, so the
// scrollbar is right and a folder of thousands scrolls like a small one.
const OVERSCAN = 600;
let lists = [];

function addList(container, items, make) {
  lists.push({ container, items, make, nodes: new Map(), columns: 0, rowHeight: 0 });
}

function measureList(list) {
  const { container, items } = list;
  if (!list.nodes.size) container.append(nodeFor(list, 0));
  const style = getComputedStyle(container);
  list.columns = style.display === "grid" ? style.gridTemplateColumns.split(" ").length : 1;
  list.rowHeight = container.firstElementChild.getBoundingClientRect().height + (parseFloat(style.rowGap) || 0);
  list.rows = Math.ceil(items.length / list.columns);
}

function nodeFor(list, i) {
  let node = list.nodes.get(i);
  if (!node) {
    const item = list.items[i];
    node = reusable(item, list.make);
    list.nodes.set(i, node);
    paintNode(node);
  }
  return node;
}

function drawLists() {
  const view = content().getBoundingClientRect();
  if (!view.height) return;
  for (const list of lists) {
    if (!list.columns) measureList(list);
    const { container, items, nodes, columns, rowHeight, rows } = list;
    const top = view.top - container.getBoundingClientRect().top;
    const from = Math.max(0, Math.min(rows - 1, Math.floor((top - OVERSCAN) / rowHeight)));
    const to = Math.max(from + 1, Math.min(rows, Math.ceil((top + view.height + OVERSCAN) / rowHeight)));
    if (list.from === from && list.to === to) continue;
    Object.assign(list, { from, to });
    const first = from * columns, end = Math.min(items.length, to * columns);
    for (const [i, node] of nodes) {
      if (i < first || i >= end) { node.remove(); nodes.delete(i); }
    }
    let at = container.firstChild;
    for (let i = first; i < end; i++) {
      const node = nodeFor(list, i);
      if (node === at) at = at.nextSibling;
      else container.insertBefore(node, at);
    }
    container.style.paddingTop = from * rowHeight + "px";
    container.style.paddingBottom = (rows - to) * rowHeight + "px";
  }
}

// A redraw takes over the nodes already on screen if they'd come out the same, so
// thumbnails don't flash.
function reusable(item, make) {
  const look = JSON.stringify([S.layout, S.current.mode, S.query, item.name, item.modified, item.size, item.count, item.private,
    item.type === "file" && thumbURL(item)]);
  const old = onScreen.get(item.key);
  if (old?.look === look) return old.node;
  const node = make(item);
  onScreen.set(item.key, { look, node });
  return node;
}
const onScreen = new Map();

const drawSoon = (() => {
  let frame = 0;
  return () => { frame ||= requestAnimationFrame(() => { frame = 0; drawLists(); forgetOffScreen(); }); };
})();

const forgetOffScreen = debounce(() => {
  for (const [key, { node }] of onScreen) if (!node.isConnected) onScreen.delete(key);
}, 500);

function resizeLists() {
  for (const list of lists) Object.assign(list, { columns: 0, from: -1 });
  drawSoon();
}

function scrollToKey(key, block = "nearest") {
  for (const list of lists) {
    const i = list.items.findIndex((item) => item.key === key);
    if (i < 0) continue;
    const root = content(), view = root.getBoundingClientRect();
    const head = $(".list-head", root)?.offsetHeight || 0;
    const top = list.container.getBoundingClientRect().top - view.top + Math.floor(i / list.columns) * list.rowHeight;
    const bottom = top + list.rowHeight;
    if (block === "center") root.scrollTop += top - (view.height - list.rowHeight) / 2;
    else if (top < head + 8) root.scrollTop += top - head - 8;
    else if (bottom > view.height - 8) root.scrollTop += bottom - view.height + 8;
    return drawLists();
  }
}

// MARK: - Thumbnails

// The server keeps a small copy of each image and video. The first time one is
// needed it answers 404, and this browser makes it and sends it back.
const SMALL_IMAGE = 64 * 1024; // the server sends images up to this size as they are
const thumbURL = (f) => f.thumb || `/_loft/api/thumb?${fileQuery(f)}&v=${f.modified.toString(36)}`;

const madeThumbs = new Map(); // thumbnail address -> promise of a blob: URL
const seenThumbs = new Set(); // addresses this browser has already loaded

// Waits a moment before loading so a fast scroll doesn't fetch what it passes.
let waitingThumbs = [];
function showThumb(f, img, onFail) {
  if (seenThumbs.has(thumbURL(f))) {
    img.classList.add("loaded");
    return loadThumb({ f, img, onFail });
  }
  if (!waitingThumbs.length) {
    setTimeout(() => {
      const batch = waitingThumbs;
      waitingThumbs = [];
      for (const t of batch) if (t.img.isConnected) loadThumb(t); else onScreen.delete(t.f.key);
    }, 40);
  }
  waitingThumbs.push({ f, img, onFail });
}

function loadThumb({ f, img, onFail }) {
  const address = thumbURL(f);
  const make = () => {
    makeThumb(f, rawURL(f), () => img.isConnected).then((url) => {
      img.onerror = onFail;
      img.src = url;
    }, (err) => {
      if (!img.isConnected) return onScreen.delete(f.key);
      if (err === scrolledPast) return make();
      if (f.kind !== "image") return onFail();
      img.onerror = onFail;
      img.src = rawURL(f);
    });
  };
  img.onload = () => { img.classList.add("loaded"); seenThumbs.add(address); };
  if (madeThumbs.has(address)) return make();
  img.onerror = make;
  img.src = address;
}

function makeThumb(f, source, wanted = () => true) {
  const address = thumbURL(f);
  if (!madeThumbs.has(address)) {
    const shrink = f.kind === "video" ? videoQueue : imageQueue;
    const made = shrink(source, wanted).then((blob) => {
      fetch("/_loft/api/thumb?" + fileQuery(f), { method: "POST", headers: { "X-Loft": "1" }, body: blob }).catch(() => {});
      return URL.createObjectURL(blob);
    });
    made.catch(() => madeThumbs.delete(address));
    madeThumbs.set(address, made);
  }
  return madeThumbs.get(address);
}

const scrolledPast = new Error("Scrolled past");

// Runs a few at a time, newest first since that's what's on screen, and skips
// those no longer wanted.
function thumbQueue(limit, run) {
  const waiting = [];
  let active = 0;
  const next = () => {
    while (active < limit && waiting.length) {
      const { source, wanted, resolve, reject } = waiting.pop();
      if (!wanted()) { reject(scrolledPast); continue; }
      active++;
      run(source).then(resolve, reject).finally(() => { active--; next(); });
    }
  };
  return (source, wanted) => new Promise((resolve, reject) => {
    waiting.push({ source, wanted, resolve, reject });
    next();
  });
}

let shrinker = null;
const shrinking = new Map();
const imageQueue = thumbQueue(4, (source) => new Promise((resolve, reject) => {
  if (!shrinker) {
    shrinker = new Worker(new URL("thumb.js", import.meta.url));
    shrinker.onmessage = ({ data: { id, thumb, error } }) => {
      const job = shrinking.get(id);
      shrinking.delete(id);
      thumb ? job.resolve(thumb) : job.reject(new Error(error));
    };
  }
  const id = crypto.randomUUID();
  shrinking.set(id, { resolve, reject });
  shrinker.postMessage({ id, source });
}));

const videoQueue = thumbQueue(2, async (source) => {
  const url = typeof source === "string" ? source : URL.createObjectURL(source);
  const video = h("video", { muted: true, playsInline: true, preload: "auto", crossOrigin: "anonymous" });
  try {
    await new Promise((resolve, reject) => {
      video.onloadedmetadata = () => { video.currentTime = Math.min(0.5, video.duration / 2 || 0); };
      video.onseeked = resolve;
      video.onerror = () => reject(new Error("Can't read this video"));
      setTimeout(() => reject(new Error("Timed out")), 20000);
      video.src = url;
    });
    const scale = Math.min(1, Math.max(480 / video.videoWidth, 360 / video.videoHeight));
    const canvas = h("canvas", { width: Math.round(video.videoWidth * scale), height: Math.round(video.videoHeight * scale) });
    canvas.getContext("2d").drawImage(video, 0, 0, canvas.width, canvas.height);
    return await new Promise((resolve, reject) =>
      canvas.toBlob((blob) => (blob ? resolve(blob) : reject(new Error("Can't draw this video"))), "image/webp", 0.8));
  } finally {
    video.removeAttribute("src");
    video.load();
    if (url !== source) URL.revokeObjectURL(url);
  }
});

function itemMenuButton() {
  return h("button", { class: "icon-btn small item-menu", "aria-label": "More actions", "data-menu": "" }, icon("more"));
}

function highlight(name) {
  const q = S.query.trim().toLowerCase();
  if (!q) return name;
  const tokens = q.split(/\s+/).filter(Boolean);
  const lower = name.toLowerCase();
  const marks = new Array(name.length).fill(false);
  for (const t of tokens) {
    for (let at = lower.indexOf(t); at >= 0; at = lower.indexOf(t, at + 1)) marks.fill(true, at, at + t.length);
  }
  const out = [];
  let i = 0;
  while (i < name.length) {
    let j = i;
    while (j < name.length && marks[j] === marks[i]) j++;
    const text = name.slice(i, j);
    out.push(marks[i] ? h("mark", { text }) : text);
    i = j;
  }
  return out;
}

function folderLocation(dir) {
  return dir ? "My files / " + dir.slice(0, -1).split("/").join(" / ") : "My files";
}

function gridView() {
  const { folders, files, mode } = S.current;
  const frag = document.createDocumentFragment();
  if (folders.length) {
    if (files.length || mode === "search") frag.append(h("div", { class: "section-title", text: "Folders" }));
    const grid = h("div", { class: "folder-grid" });
    frag.append(grid);
    addList(grid, folders, folderTile);
  }
  if (files.length) {
    if (folders.length) frag.append(h("div", { class: "section-title", text: "Files" }));
    const grid = h("div", { class: "file-grid" });
    frag.append(grid);
    addList(grid, files, fileCard);
  }
  return frag;
}

function lockBadge(item) {
  if (!item.private) return null;
  const b = icon("lock", "lock-badge");
  b.setAttribute("aria-label", "Private");
  b.append(Object.assign(document.createElementNS("http://www.w3.org/2000/svg", "title"), { textContent: "Private: only you can open this" }));
  return b;
}

function folderTile(f) {
  const meta = S.current.mode === "search" ? folderLocation(f.parent) : (f.count ? plural(f.count, "file") : "Empty");
  return h("div", { class: "folder-tile", "data-key": f.key, draggable: "true", tabindex: "-1" },
    icon("folder", "k-folder"),
    h("div", { class: "name", title: f.name }, highlight(f.name), h("span", { class: "meta", text: meta })),
    itemMenuButton());
}

function thumbFor(f) {
  if (f.kind === "image" || f.kind === "video") {
    const img = h("img", { alt: "", decoding: "async", draggable: "false" });
    showThumb(f, img, () => img.replaceWith(icon(KIND[f.kind].icon, "big-icon k-" + f.kind)));
    return [img, f.kind === "video" ? h("span", { class: "play" }) : null];
  }
  return [icon(KIND[f.kind].icon, "big-icon k-" + f.kind), f.ext ? h("span", { class: "ext", text: f.ext }) : null];
}

function fileCard(f) {
  return h("div", { class: "card", "data-key": f.key, draggable: "true", tabindex: "-1", title: S.current.mode === "folder" ? f.name : f.key },
    h("div", { class: "card-head" }, icon(KIND[f.kind].icon, "k-" + f.kind), h("div", { class: "name" }, highlight(f.name)), lockBadge(f), itemMenuButton()),
    h("div", { class: "thumb" }, thumbFor(f)));
}

function listView() {
  const { folders, files, mode } = S.current;
  const withPath = mode !== "folder";
  const s = sortFor(mode);
  const head = (label, by, cls = "") => {
    if (mode === "recent") return h("span", { class: cls, text: label });
    const active = s.by === by;
    return h("button", { class: cls, onclick: () => setSort(by, active ? -s.dir : by === "name" ? 1 : -1) },
      label, active ? icon(s.dir > 0 ? "arrow-up" : "arrow-down") : null);
  };
  const list = h("div", { class: "list" + (withPath ? " with-path" : "") },
    h("div", { class: "list-head" }, head("Name", "name"), withPath ? h("span", { text: "Location" }) : null,
      head("Modified", "modified"), head("Size", "size", "r"), h("span")));
  const body = h("div");
  list.append(body);
  addList(body, [...folders, ...files], (item) => listRow(item, withPath));
  return list;
}

function listRow(item, withPath) {
  const isFolder = item.type === "folder";
  let lead;
  if (isFolder) lead = icon("folder", "k-folder");
  else if (item.kind === "image") {
    lead = h("img", { class: "mini", alt: "", decoding: "async", draggable: "false" });
    showThumb(item, lead, () => lead.replaceWith(icon("image", "k-image")));
  } else lead = icon(KIND[item.kind].icon, "k-" + item.kind);
  const dir = isFolder ? item.parent : item.dir;
  return h("div", { class: "row", "data-key": item.key, draggable: "true", tabindex: "-1" },
    h("div", { class: "cell-name", title: item.name }, lead, h("span", { class: "name" }, highlight(item.name)), lockBadge(item)),
    withPath ? h("div", { class: "cell" }, h("a", { href: folderHref(dir), text: folderLocation(dir), "data-reveal": item.key })) : null,
    h("div", { class: "cell", text: formatDate(item.modified), title: item.modified ? fullFmt.format(item.modified) : "" }),
    h("div", { class: "cell r", text: isFolder ? (item.count ? plural(item.count, "file") : "—") : formatSize(item.size) }),
    itemMenuButton());
}

// MARK: - Selection

function paintNode(node) {
  node.classList.toggle("sel", S.selected.has(node.dataset.key));
  node.classList.toggle("focus", S.focus === node.dataset.key && S.selected.size > 0 && keyboardNav);
}

function paintSelection() {
  for (const list of lists) list.nodes.forEach((node) => paintNode(node));
  const n = S.selected.size;
  const bar = $("#selection-bar");
  bar.hidden = n === 0;
  $("#toolbar").classList.toggle("selecting", n > 0);
  if (!n) return;
  const items = selectedItems();
  $("#selection-count").textContent = n + " selected";
  const single = n === 1 ? items[0] : null;
  $('[data-act="share"]', bar).hidden = !(single && single.type === "file");
  $('[data-act="rename"]', bar).hidden = !single;
  const files = filesIn(items);
  const toPrivate = files.some((f) => !f.private);
  const vis = $('[data-act="visibility"]', bar);
  vis.hidden = !files.length;
  vis.title = toPrivate ? "Make private" : "Make public";
  $("use", vis).setAttribute("href", toPrivate ? "#i-lock" : "#i-unlock");
}

function selectedItems() {
  return S.visible.filter((i) => S.selected.has(i.key));
}

let keyboardNav = false;

function select(key, { toggle = false, range = false } = {}) {
  if (range && S.anchor) {
    const keys = S.visible.map((i) => i.key);
    const a = keys.indexOf(S.anchor), b = keys.indexOf(key);
    if (a >= 0 && b >= 0) {
      if (!toggle) S.selected.clear();
      for (let i = Math.min(a, b); i <= Math.max(a, b); i++) S.selected.add(keys[i]);
    }
  } else if (toggle) {
    S.selected.has(key) ? S.selected.delete(key) : S.selected.add(key);
    S.anchor = key;
  } else {
    S.selected = new Set([key]);
    S.anchor = key;
  }
  S.focus = key;
  paintSelection();
  preloadFocused();
}

// Fetches a picture before it's opened.
function preload(f) {
  if (f?.kind === "image" && f.size < 10e6) new Image().src = rawURL(f);
}
const preloadFocused = debounce(() => preload(S.items.get(S.focus)), 80);

function clearSelection() {
  S.selected.clear();
  S.anchor = S.focus = null;
  paintSelection();
}

// MARK: - Opening

function openItem(item) {
  if (!item) return;
  if (item.type === "folder") navigate(folderHref(item.key));
  else openViewer(item, S.current.files);
}

function reveal(key) {
  const item = S.items.get(key);
  if (!item) return;
  S.pendingSelect = key;
  const dir = item.type === "folder" ? item.parent : item.dir;
  navigate(folderHref(dir));
}

// MARK: - Menus

let menuState = null;

function showMenu(x, y, entries, { anchor } = {}) {
  closeMenu();
  const menu = $("#menu");
  const buttons = [];
  menu.replaceChildren(...entries.filter(Boolean).map((e) => {
    if (e === "-") return h("hr");
    const b = h("button", { class: e.danger ? "danger" : "", role: "menuitem" },
      icon(e.icon), h("span", { text: e.label }),
      e.checked ? icon("check", "check") : null,
      e.hint ? h("span", { class: "hint", text: e.hint }) : null);
    b.addEventListener("click", () => { closeMenu(); e.run(); });
    buttons.push(b);
    return b;
  }));
  menu.hidden = false;
  const r = menu.getBoundingClientRect();
  if (anchor) {
    const a = anchor.getBoundingClientRect();
    x = a.left; y = a.bottom + 6;
    if (x + r.width > innerWidth - 8) x = a.right - r.width;
  }
  menu.style.left = Math.max(8, Math.min(x, innerWidth - r.width - 8)) + "px";
  menu.style.top = (y + r.height > innerHeight - 8 ? Math.max(8, y - r.height - (anchor ? anchor.offsetHeight + 12 : 0)) : y) + "px";
  menuState = { buttons, index: -1 };
}

function closeMenu() {
  $("#menu").hidden = true;
  menuState = null;
}

function itemMenu(items) {
  const single = items.length === 1 ? items[0] : null;
  const file = single && single.type === "file" ? single : null;
  const folder = single && single.type === "folder" ? single : null;
  const elsewhere = S.current.mode !== "folder";
  return [
    file && { icon: "eye", label: "Preview", hint: "Space", run: () => openItem(file) },
    folder && { icon: "folder", label: "Open", run: () => openItem(folder) },
    single && elsewhere && { icon: "folder-up", label: "Show in folder", run: () => reveal(single.key) },
    "-",
    { icon: "download", label: file ? "Download" : "Download as zip", run: () => downloadItems(items) },
    file && { icon: "link", label: "Share link…", run: () => shareDialog(file) },
    file && publicLink(file) && { icon: "copy", label: "Copy public link", run: () => copyPublic(file) },
    file && { icon: "external", label: "Open in new tab", run: () => window.open(rawURL(file), "_blank", "noopener") },
    "-",
    single && { icon: "pencil", label: "Rename…", hint: "F2", run: () => renameDialog(single) },
    { icon: "move", label: "Move to…", run: () => moveDialog(items) },
    ...visibilityEntries(items),
    "-",
    { icon: "trash", label: items.length > 1 ? `Delete ${items.length} items` : "Delete", danger: true, run: () => deleteDialog(items) },
  ].filter(Boolean).filter((e, i, all) => !(e === "-" && (i === 0 || all[i - 1] === "-" || i === all.length - 1)));
}

// Files a selection covers, counting everything inside selected folders.
function filesIn(items) {
  const out = [];
  for (const i of items) {
    if (i.type === "file") out.push(i);
    else out.push(...S.files.filter((f) => f.key.startsWith(i.key)));
  }
  return out;
}

function visibilityEntries(items) {
  const files = filesIn(items);
  const anyPublic = files.some((f) => !f.private), anyPrivate = files.some((f) => f.private);
  const folder = items.some((i) => i.type === "folder");
  return [
    anyPublic && { icon: "lock", label: folder ? "Make contents private" : "Make private", run: () => setVisibility(items, true) },
    anyPrivate && { icon: "link", label: folder ? "Make contents public" : "Make public", run: () => setVisibility(items, false) },
  ];
}

async function setVisibility(items, makePrivate) {
  const files = filesIn(items).filter((f) => f.private !== makePrivate);
  if (!files.length) return;
  const changed = new Set(files.map((f) => f.key));
  const objects = S.objects.map((o) => changed.has(o.k) ? { ...o, p: makePrivate, t: keepThumb(o) } : o);
  const saved = await change(objects, "/_loft/api/visibility", { keys: items.map((i) => i.key), private: makePrivate });
  if (saved) {
    const what = files.length === 1 ? `“${files[0].name}” is` : `${plural(files.length, "file")} are`;
    toast(`${what} now ${makePrivate ? "private" : "public"}`);
  }
  if (!$("#viewer").hidden) {
    V.list = V.list.map((f) => S.items.get(f.key) || f);
    renderViewer();
  }
}

function newMenu() {
  const where = uploadTarget();
  return [
    { icon: "upload", label: "Upload files", run: () => $("#file-input").click() },
    { icon: "folder-up", label: "Upload folder", run: () => $("#folder-input").click() },
    "-",
    { icon: "folder-plus", label: "New folder", run: () => newFolderDialog(where) },
  ];
}

function setSort(by, dir) {
  const key = S.current.mode === "folder" ? "folder" : "other";
  S.sorts[key] = { by, dir };
  store.set("sorts", S.sorts);
  render({ keepScroll: true });
}

function sortMenu() {
  const s = sortFor(S.current.mode);
  const opt = (by, label, defDir) => ({
    icon: s.by === by ? (s.dir > 0 ? "arrow-up" : "arrow-down") : "list",
    label, checked: s.by === by,
    run: () => setSort(by, s.by === by ? -s.dir : defDir),
  });
  return [opt("name", "Name", 1), opt("modified", "Last modified", -1), opt("size", "Size", -1)];
}

// MARK: - Dialogs

let dialogState = null;

function openDialog({ title, body, actions, wide = false }) {
  const modal = $("#modal"), box = $("#dialog");
  box.className = "dialog" + (wide ? " wide" : "");
  const close = () => {
    modal.hidden = true;
    box.replaceChildren();
    dialogState = null;
  };
  const buttons = actions.map((a) => {
    const b = h("button", { class: "btn " + (a.kind ? "btn-" + a.kind : ""), type: "button" }, a.label);
    b.addEventListener("click", async () => {
      if (!a.run) return close();
      buttons.forEach((x) => (x.disabled = true));
      try {
        if ((await a.run()) !== false) close();
      } finally {
        buttons.forEach((x) => (x.disabled = false));
      }
    });
    return b;
  });
  box.replaceChildren(h("h2", { text: title }), h("div", { class: "body" }, body), h("div", { class: "actions" }, buttons));
  modal.hidden = false;
  const primary = buttons.at(-1);
  dialogState = { close, primary };
  const input = $("input", box);
  (input || primary).focus();
  return { close, box };
}

function nameDialog({ title, value = "", action, selectStem = true, check }) {
  const input = h("input", { type: "text", value, spellcheck: "false", autocomplete: "off" });
  const error = h("p", { class: "field-error" });
  const run = async () => {
    const name = input.value.trim();
    const problem = !name ? "Enter a name" : /[\/\\]/.test(name) ? "Names can't contain slashes" :
      name === "." || name === ".." ? "That name isn't allowed" : check?.(name);
    if (problem) { error.textContent = problem; input.focus(); return false; }
    try { await action(name); } catch (err) { error.textContent = err.message; return false; }
  };
  input.addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); dialogState?.primary.click(); } });
  openDialog({ title, body: [input, error], actions: [{ label: "Cancel" }, { label: title.split(" ")[0] === "New" ? "Create" : "Save", kind: "primary", run }] });
  if (selectStem && value) input.setSelectionRange(0, splitName(value)[0].length);
  else input.select();
}

function siblingNames(dir) {
  return new Set([...(S.filesIn.get(dir) || []), ...(S.foldersIn.get(dir) || [])].map((i) => i.name.toLowerCase()));
}

function newFolderDialog(dir) {
  nameDialog({
    title: "New folder",
    value: "Untitled folder",
    selectStem: false,
    check: (name) => siblingNames(dir).has(name.toLowerCase()) ? "Something with that name is already here" : null,
    action: async (name) => {
      const key = dir + name + "/";
      S.pendingSelect = key;
      change([...S.objects, { k: key, s: 0, m: Date.now() }], "/_loft/api/folder", { key });
    },
  });
}

function renameDialog(item) {
  const dir = item.type === "folder" ? item.parent : item.dir;
  nameDialog({
    title: "Rename",
    value: item.name,
    selectStem: item.type === "file",
    check: (name) => name !== item.name && name.toLowerCase() !== item.name.toLowerCase() && siblingNames(dir).has(name.toLowerCase())
      ? "Something with that name is already here" : null,
    action: async (name) => {
      if (name === item.name) return;
      const to = dir + name + (item.type === "folder" ? "/" : "");
      S.pendingSelect = to;
      moveItems([{ from: item.key, to }]);
    },
  });
}

function deleteDialog(items) {
  const files = items.reduce((n, i) => n + (i.type === "folder" ? i.count : 1), 0);
  const what = items.length === 1 ? `“${items[0].name}”` : plural(items.length, "item");
  const extra = items.some((i) => i.type === "folder") ? ` This includes ${plural(files, "file")} inside folders.` : "";
  openDialog({
    title: items.length === 1 ? "Delete " + (items[0].type === "folder" ? "folder" : "file") + "?" : `Delete ${items.length} items?`,
    body: h("p", { text: `${what} will be permanently deleted from ${S.bucket}.${extra} This can't be undone.` }),
    actions: [{ label: "Cancel" }, {
      label: "Delete", kind: "danger",
      run: async () => {
        clearSelection();
        removeItems(items).then((ok) => ok && toast(items.length === 1 ? "Deleted" : `Deleted ${items.length} items`));
        if (!$("#viewer").hidden) viewerAfterDelete(items);
      },
    }],
  });
}

function moveDialog(items) {
  const moving = new Set(items.filter((i) => i.type === "folder").map((i) => i.key));
  const sourceDirs = new Set(items.map((i) => (i.type === "folder" ? i.parent : i.dir)));
  let at = S.route.section === "files" && !S.query ? S.route.path : "";
  const head = h("div", { class: "picker-head" });
  const list = h("div", { class: "picker-list" });
  const error = h("p", { class: "field-error" });
  const draw = () => {
    const parts = at.split("/").filter(Boolean);
    head.replaceChildren(h("button", { text: "My files", onclick: () => { at = ""; draw(); } }),
      ...parts.flatMap((p, i) => [icon("chevron-right"), h("button", { text: p, onclick: () => { at = parts.slice(0, i + 1).join("/") + "/"; draw(); } })]));
    const children = [...(S.foldersIn.get(at) || [])].sort((a, b) => collator.compare(a.name, b.name));
    list.replaceChildren(...(children.length ? children.map((f) =>
      h("button", { disabled: moving.has(f.key), onclick: () => { at = f.key; draw(); } },
        icon("folder", "k-folder"), h("span", { class: "name", text: f.name }), icon("chevron-right", "chev")))
      : [h("div", { class: "picker-empty", text: "No folders here" })]));
    error.textContent = "";
    if (dialogState) dialogState.primary.textContent = "Move here";
  };
  openDialog({
    title: items.length === 1 ? `Move “${items[0].name}”` : `Move ${items.length} items`,
    wide: true,
    body: [h("div", { class: "picker" }, head, list), error],
    actions: [{ label: "Cancel" }, {
      label: "Move here", kind: "primary",
      run: async () => {
        if (sourceDirs.size === 1 && sourceDirs.has(at)) { error.textContent = "They're already in this folder"; return false; }
        if ([...moving].some((k) => at.startsWith(k))) { error.textContent = "A folder can't be moved into itself"; return false; }
        const names = siblingNames(at);
        const clash = items.find((i) => names.has(i.name.toLowerCase()));
        if (clash) { error.textContent = `“${clash.name}” already exists there`; return false; }
        moveInto(items, at);
      },
    }],
  });
  draw();
}

async function moveInto(items, dest) {
  const moves = items.map((i) => ({ from: i.key, to: dest + i.name + (i.type === "folder" ? "/" : "") }))
    .filter((m) => m.from !== m.to && !(m.from.endsWith("/") && dest.startsWith(m.from)));
  if (!moves.length) return;
  clearSelection();
  if (await moveItems(moves)) toast((moves.length === 1 ? "Moved" : `Moved ${moves.length} items`) + " to " + (dest ? dest.slice(0, -1).split("/").pop() : "My files"));
}

function shareDialog(file) {
  const durations = [["1 hour", 3600], ["1 day", 86400], ["7 days", 604800]];
  let chosen = 86400;
  const input = h("input", { type: "text", readOnly: true, value: "Creating link…" });
  const note = h("p", { class: "share-note" });
  const copyBtn = h("button", { class: "btn", onclick: async () => { await copyText(input.value); toast("Link copied"); } }, icon("copy"), "Copy");
  const make = async () => {
    copyBtn.disabled = true;
    try {
      const r = await api("/_loft/api/share", { method: "POST", body: { key: file.key, private: file.private, seconds: chosen } });
      input.value = r.url;
      note.textContent = "Anyone with this link can open the file until " + fullFmt.format(r.expires) + ".";
      copyBtn.disabled = false;
    } catch (err) { input.value = ""; note.textContent = err.message; }
  };
  const expiry = h("div", { class: "share-expiry" }, durations.map(([label, secs]) =>
    h("button", { text: label, class: secs === chosen ? "on" : "", onclick: (e) => {
      chosen = secs;
      $$("button", expiry).forEach((b) => b.classList.toggle("on", b === e.currentTarget));
      make();
    } })));
  const body = [h("div", { class: "share-label" }, icon("lock"), "Expiring link"), expiry,
    h("div", { class: "share-row" }, input, copyBtn), note];
  if (file.private) {
    body.push(h("p", { class: "share-note", text: "This file is private, so it has no public link. An expiring link is the only way to share it." }));
  } else if (S.publicURL) {
    const pub = h("input", { type: "text", readOnly: true, value: publicLink(file) });
    body.push(h("div", { class: "share-label" }, icon("link"), "Public link"),
      h("div", { class: "share-row" }, pub, h("button", { class: "btn", onclick: () => copyPublic(file) }, icon("copy"), "Copy")),
      h("p", { class: "share-note", text: "Served from your bucket's public domain. Works for as long as the file exists." }));
  }
  openDialog({ title: `Share “${file.name}”`, wide: true, body, actions: [{ label: "Done", kind: "primary" }] });
  input.addEventListener("focus", () => input.select());
  make();
}

async function copyPublic(file) {
  await copyText(publicLink(file));
  toast("Public link copied");
}

async function downloadItems(items) {
  if (items.length === 1 && items[0].type === "file") return download(rawURL(items[0], true));
  const name = items.length === 1 ? items[0].name : "Loft " + new Date().toISOString().slice(0, 10);
  try {
    await downloadZip(items, name);
  } catch (err) { toast(err.message, { error: true }); }
}

// MARK: - Zip

// Zips are built in the browser from files fetched straight from R2, so they
// don't pass through (or time out on) the server. Files are stored, not
// compressed: most are photos and videos, which don't shrink.
const CRC_TABLE = Array.from({ length: 256 }, (_, n) => {
  for (let k = 0; k < 8; k++) n = n & 1 ? 0xedb88320 ^ (n >>> 1) : n >>> 1;
  return n >>> 0;
});

function crc32(crc, bytes) {
  crc = ~crc;
  for (let i = 0; i < bytes.length; i++) crc = CRC_TABLE[(crc ^ bytes[i]) & 0xff] ^ (crc >>> 8);
  return ~crc >>> 0;
}

function dosTime(ms) {
  const d = new Date(ms || Date.now());
  return {
    time: (d.getHours() << 11) | (d.getMinutes() << 5) | (d.getSeconds() >> 1),
    date: ((Math.max(d.getFullYear(), 1980) - 1980) << 9) | ((d.getMonth() + 1) << 5) | d.getDate(),
  };
}

function zipEntries(items) {
  const entries = [], used = new Set();
  for (const item of items) {
    const base = item.type === "folder" ? item.parent : item.dir; // names are relative to the selection's parent
    const files = item.type === "file" ? [item] : S.files.filter((f) => f.key.startsWith(item.key));
    for (const file of files) {
      const rel = file.key.slice(base.length);
      let path = rel;
      for (let n = 2; used.has(path); n++) { const [stem, ext] = splitName(rel); path = `${stem} (${n})${ext}`; }
      used.add(path);
      entries.push({ path, file });
    }
  }
  return entries;
}

async function downloadZip(items, name) {
  const entries = zipEntries(items);
  if (!entries.length) throw new Error("Nothing to download");
  const total = entries.reduce((n, e) => n + e.file.size, 0);
  if (total >= 0xffffffff || entries.length >= 0xffff) throw new Error("That's too much for one zip (the limit is 4 GB). Download fewer files at a time.");
  toast(`Zipping ${plural(entries.length, "file")} (${formatSize(total)})…`);

  const enc = new TextEncoder();
  const parts = [], central = [];
  let offset = 0;
  for (const { path, file } of entries) {
    const res = await fetch(rawURL(file));
    if (!res.ok) throw new Error(`Couldn't fetch “${file.name}” (${res.status})`);
    const nameBytes = enc.encode(path);
    const { time, date } = dosTime(file.modified);
    const local = new DataView(new ArrayBuffer(30));
    local.setUint32(0, 0x04034b50, true);
    local.setUint16(4, 20, true);
    local.setUint16(6, 0x0808, true); // sizes follow the data; names are UTF-8
    local.setUint16(10, time, true);
    local.setUint16(12, date, true);
    local.setUint16(26, nameBytes.length, true);

    let crc = 0, size = 0;
    const chunks = [];
    const reader = res.body.getReader();
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      crc = crc32(crc, value);
      size += value.length;
      chunks.push(value);
    }
    const descriptor = new DataView(new ArrayBuffer(16));
    descriptor.setUint32(0, 0x08074b50, true);
    descriptor.setUint32(4, crc, true);
    descriptor.setUint32(8, size, true);
    descriptor.setUint32(12, size, true);
    // One Blob per file lets the browser move finished files out of memory.
    parts.push(new Blob([local, nameBytes, ...chunks, descriptor]));

    const entry = new DataView(new ArrayBuffer(46));
    entry.setUint32(0, 0x02014b50, true);
    entry.setUint16(4, 20, true);
    entry.setUint16(6, 20, true);
    entry.setUint16(8, 0x0808, true);
    entry.setUint16(12, time, true);
    entry.setUint16(14, date, true);
    entry.setUint32(16, crc, true);
    entry.setUint32(20, size, true);
    entry.setUint32(24, size, true);
    entry.setUint16(28, nameBytes.length, true);
    entry.setUint32(42, offset, true);
    central.push(entry, nameBytes);
    offset += 30 + nameBytes.length + size + 16;
  }
  const centralSize = central.reduce((n, p) => n + p.byteLength, 0);
  const end = new DataView(new ArrayBuffer(22));
  end.setUint32(0, 0x06054b50, true);
  end.setUint16(8, entries.length, true);
  end.setUint16(10, entries.length, true);
  end.setUint32(12, centralSize, true);
  end.setUint32(16, offset, true);

  const url = URL.createObjectURL(new Blob([...parts, ...central, end], { type: "application/zip" }));
  const a = h("a", { href: url, download: name + ".zip" });
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 60000);
}

// MARK: - Settings

async function settingsDialog() {
  let settings;
  try {
    settings = S.settings = await api("/_loft/api/settings");
  } catch (err) {
    return toast(err.message, { error: true });
  }
  const chosen = { ...settings.privateByDefault };
  const rows = UPLOAD_CATEGORIES.map((c) => {
    const toggle = h("div", { class: "segmented text", role: "radiogroup", "aria-label": c.label });
    const draw = () => toggle.replaceChildren(...[["Public", false], ["Private", true]].map(([label, value]) =>
      h("button", { type: "button", role: "radio", "aria-checked": String(chosen[c.id] === value), class: chosen[c.id] === value ? "on" : "",
        onclick: () => { chosen[c.id] = value; draw(); } }, value ? icon("lock") : icon("link"), label)));
    draw();
    return h("div", { class: "setting-row" }, icon(c.icon, c.cls), h("span", { text: c.label }), toggle);
  });
  const error = h("p", { class: "field-error" });
  openDialog({
    title: "Settings",
    wide: true,
    body: [
      h("div", { class: "share-label" }, icon("upload"), "Visibility of new uploads"),
      h("p", { text: "Public files can be opened by anyone with their link. Private files only open through this drive. Use Make public or Make private to change files already uploaded." }),
      h("div", { class: "settings-list" }, rows),
      error,
    ],
    actions: [{ label: "Cancel" }, {
      label: "Save", kind: "primary",
      run: async () => {
        try {
          S.settings = await api("/_loft/api/settings", { method: "PUT", body: { privateByDefault: chosen } });
          toast("Settings saved");
        } catch (err) { error.textContent = err.message; return false; }
      },
    }],
  });
}

// MARK: - Toasts

function toast(message, { error = false } = {}) {
  const t = h("div", { class: "toast" + (error ? " err" : "") }, error ? icon("alert") : icon("check"), message);
  $("#toasts").append(t);
  setTimeout(() => { t.classList.add("leaving"); setTimeout(() => t.remove(), 300); }, error ? 5000 : 2400);
}

// MARK: - Viewer

const V = { list: [], index: 0, info: store.get("viewerInfo", false) };

function openViewer(file, list) {
  V.list = list.filter((f) => f.type === "file");
  V.index = Math.max(0, V.list.findIndex((f) => f.key === file.key));
  $("#viewer").hidden = false;
  renderViewer();
}

function closeViewer() {
  $("#viewer").hidden = true;
  $("#viewer-stage").replaceChildren();
  if (V.list[V.index]) {
    const key = V.list[V.index].key;
    if (S.items.has(key)) { S.selected = new Set([key]); S.anchor = S.focus = key; paintSelection(); }
  }
}

function viewerAfterDelete(items) {
  const gone = new Set(items.map((i) => i.key));
  V.list = V.list.filter((f) => !gone.has(f.key));
  if (!V.list.length) return closeViewer();
  V.index = Math.min(V.index, V.list.length - 1);
  renderViewer();
}

function renderViewer() {
  const f = V.list[V.index];
  if (!f) return closeViewer();
  const viewer = $("#viewer");
  viewer.classList.toggle("info-open", V.info);
  $('[data-v="info"]', viewer).classList.toggle("on", V.info);
  $("#viewer-name").textContent = f.name;
  $("#viewer-icon").replaceWith(Object.assign(icon(KIND[f.kind].icon, "k-" + f.kind), { id: "viewer-icon" }));
  $('[data-v="prev"]', viewer).disabled = V.index === 0;
  $('[data-v="next"]', viewer).disabled = V.index >= V.list.length - 1;

  const stage = $("#viewer-stage");
  const src = rawURL(f);
  let node;
  switch (f.kind) {
    case "image":
      node = h("img", { src, alt: f.name });
      node.addEventListener("error", () => node.replaceWith(noPreview(f, "This image format can't be shown in your browser.")));
      break;
    case "video":
      node = h("video", { src, controls: true, autoplay: true, playsinline: true });
      node.addEventListener("error", () => node.replaceWith(noPreview(f, "This video format can't be played in your browser.")));
      break;
    case "audio":
      node = h("div", { class: "no-preview" }, h("div", { class: "big" }, icon("music", "k-audio")), h("strong", { text: f.name }),
        h("audio", { src, controls: true, autoplay: true }));
      break;
    case "pdf":
      node = h("iframe", { src, title: f.name });
      break;
    case "code":
    case "text":
      node = h("div", { class: "spinner" });
      fetch("/_loft/api/text?" + fileQuery(f)).then(async (res) => {
        if (!res.ok) throw new Error((await res.json().catch(() => ({}))).error || "Couldn't load file");
        const text = await res.text();
        if (V.list[V.index] !== f) return;
        const pre = h("pre", { class: "text" }, text);
        if (res.headers.get("X-Truncated")) pre.append(h("span", { class: "trunc", text: "Showing the first 512 KB. Download the file to see all of it." }));
        stage.replaceChildren(pre);
      }).catch((err) => { if (V.list[V.index] === f) stage.replaceChildren(noPreview(f, err.message)); });
      break;
    default:
      node = noPreview(f);
  }
  stage.replaceChildren(node);

  preload(V.list[V.index + 1]);
  preload(V.list[V.index - 1]);

  const dir = f.dir;
  const rows = [
    ["Type", KIND[f.kind].label + (f.ext ? ` (.${f.ext})` : "")],
    ["Size", `${formatSize(f.size)} (${numberFmt.format(f.size)} bytes)`],
    ["Modified", f.modified ? fullFmt.format(f.modified) : "—"],
    ["Location", h("a", { href: folderHref(dir), text: folderLocation(dir), onclick: (e) => { e.preventDefault(); closeViewer(); reveal(f.key); } })],
    ["Key", f.key],
    ["Visibility", f.private ? "Private: only you can open it, through this drive" : "Public: anyone with the link can open it"],
    publicLink(f) && ["Public link", h("a", { href: publicLink(f), target: "_blank", rel: "noopener", text: publicLink(f) })],
  ].filter(Boolean);
  $("#viewer-info").replaceChildren(h("h3", { text: "Details" }),
    h("dl", {}, rows.map(([k, v]) => h("div", {}, h("dt", { text: k }), h("dd", {}, v)))));
}

function noPreview(f, reason = "There's no preview for this kind of file.") {
  return h("div", { class: "no-preview" },
    h("div", { class: "big" }, icon(KIND[f.kind].icon, "k-" + f.kind)),
    h("strong", { text: f.name }),
    h("span", { text: `${reason} ${formatSize(f.size)}.` }),
    h("button", { class: "btn btn-primary", onclick: () => download(rawURL(f, true)) }, icon("download"), "Download"));
}

function viewerAction(act) {
  const f = V.list[V.index];
  switch (act) {
    case "close": return closeViewer();
    case "prev": if (V.index > 0) { V.index--; renderViewer(); } return;
    case "next": if (V.index < V.list.length - 1) { V.index++; renderViewer(); } return;
    case "info": V.info = !V.info; store.set("viewerInfo", V.info); return renderViewer();
    case "download": return download(rawURL(f, true));
    case "share": return shareDialog(f);
    case "open": return window.open(rawURL(f), "_blank", "noopener");
    case "delete": return deleteDialog([f]);
  }
}

// MARK: - Uploads

const U = { items: [], active: 0, max: 3, seq: 0 };

function uploadTarget() {
  return S.route.section === "files" && !S.query ? S.route.path : "";
}

function uniqueKey(key, taken) {
  if (!taken.has(key)) return key;
  const cut = key.lastIndexOf("/") + 1;
  const [stem, ext] = splitName(key.slice(cut));
  for (let n = 1; ; n++) {
    const k = key.slice(0, cut) + `${stem} (${n})${ext}`;
    if (!taken.has(k)) return k;
  }
}

function enqueue(entries, prefix) {
  entries = entries.filter((e) => !/(^|\/)(\.DS_Store|Thumbs\.db|desktop\.ini)$/.test(e.path));
  if (!entries.length) return;
  const taken = new Set([...S.items.keys(), ...U.items.filter((u) => u.status !== "failed").map((u) => u.key)]);
  for (const { file, path } of entries) {
    const key = uniqueKey(prefix + path, taken);
    taken.add(key);
    const name = key.slice(key.lastIndexOf("/") + 1);
    U.items.push({ id: ++U.seq, file, key, name, private: privateByDefault(name), loaded: 0, status: "queued" });
  }
  $("#uploads").hidden = false;
  $("#uploads").classList.remove("collapsed");
  pump();
  drawUploads();
}

function pump() {
  while (U.active < U.max) {
    const next = U.items.find((u) => u.status === "queued");
    if (!next) break;
    startUpload(next);
  }
}

// Sends one PUT straight to R2 with progress, resolving to the response's ETag.
function putToR2(u, url, body, contentType, onProgress) {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    u.xhr = xhr;
    xhr.open("PUT", url);
    if (contentType) xhr.setRequestHeader("Content-Type", contentType);
    xhr.upload.onprogress = (e) => onProgress(e.loaded);
    xhr.onload = () => xhr.status >= 200 && xhr.status < 300
      ? resolve(xhr.getResponseHeader("ETag"))
      : reject(new Error(`Upload failed (R2 ${xhr.status})`));
    xhr.onerror = () => reject(new Error("Network error"));
    xhr.onabort = () => reject(new Error("Cancelled"));
    xhr.send(body);
  });
}

// The server hands out signed URLs and the file goes straight to R2, in parts
// when it's large.
async function startUpload(u) {
  U.active++;
  Object.assign(u, { status: "uploading", error: null, loaded: 0, cancelled: false });
  drawUploads();
  let plan;
  try {
    plan = await api("/_loft/api/uploads", { method: "POST", body: {
      key: u.key, size: u.file.size, contentType: u.file.type, visibility: u.private ? "private" : "public" } });
    u.private = plan.private;
    if (u.cancelled) throw new Error("Cancelled");
    let parts;
    if (plan.uploadId) {
      parts = [];
      for (let i = 0; i < plan.urls.length; i++) {
        const start = i * plan.partSize;
        const etag = await putToR2(u, plan.urls[i], u.file.slice(start, start + plan.partSize), null,
          (n) => { u.loaded = start + n; drawUploads(); });
        parts.push({ n: i + 1, etag });
      }
    } else {
      await putToR2(u, plan.url, u.file, plan.contentType, (n) => { u.loaded = n; drawUploads(); });
    }
    const obj = await api("/_loft/api/uploads/finish", { method: "POST", body: {
      key: u.key, private: plan.private, uploadId: plan.uploadId, parts } });
    Object.assign(u, { status: "done", loaded: u.file.size });
    const f = { key: obj.k, kind: kindOf(extOf(u.name)), modified: obj.m, private: !!obj.p };
    if (f.kind === "video" || (f.kind === "image" && obj.s > SMALL_IMAGE)) makeThumb(f, u.file).catch(() => {});
    S.objects.push(obj);
    S.changes++;
    refreshSoon();
  } catch (err) {
    Object.assign(u, { status: "failed", error: err.message });
    if (plan?.uploadId) {
      api("/_loft/api/uploads/abort", { method: "POST", body: { key: u.key, private: plan.private, uploadId: plan.uploadId } }).catch(() => {});
    }
  } finally {
    U.active--;
    u.xhr = null;
    pump();
    drawUploads();
  }
}

const refreshSoon = debounce(() => setObjects(S.objects), 250);

let uploadsFrame = 0;
function drawUploads() {
  if (uploadsFrame) return;
  uploadsFrame = requestAnimationFrame(() => {
    uploadsFrame = 0;
    const items = U.items;
    const done = items.filter((u) => u.status === "done").length;
    const failed = items.filter((u) => u.status === "failed").length;
    const pending = items.length - done - failed;
    const total = items.reduce((n, u) => n + u.file.size, 0) || 1;
    const sent = items.reduce((n, u) => n + (u.status === "done" ? u.file.size : u.loaded), 0);
    $("#uploads-title").textContent = pending
      ? `Uploading ${plural(pending, "file")} · ${Math.floor((sent / total) * 100)}%`
      : failed ? `${plural(done, "upload")} done, ${failed} failed` : `${plural(done, "upload")} complete`;
    $("#uploads-bar").style.width = (pending ? (sent / total) * 100 : 100) + "%";
    $("#uploads-list").replaceChildren(...items.slice(-200).reverse().map(uploadRow));
  });
}

function uploadRow(u) {
  const kind = kindOf(extOf(u.name));
  let status, end;
  if (u.status === "done") {
    status = h("small", { text: formatSize(u.file.size) + " · " + (u.private ? "Private" : "Public") + " · " + folderLocation(u.key.slice(0, u.key.lastIndexOf("/") + 1)) });
    end = icon("check", "done");
  } else if (u.status === "failed") {
    status = h("small", { class: "err", text: u.error || "Failed" });
    end = h("button", { class: "icon-btn small", title: "Retry", onclick: () => { u.status = "queued"; pump(); drawUploads(); } }, icon("refresh"));
  } else {
    status = h("small", { text: u.status === "queued" ? "Waiting…" : `${formatSize(u.loaded)} of ${formatSize(u.file.size)}` });
    end = h("button", { class: "icon-btn small", title: "Cancel", onclick: () => {
      u.cancelled = true;
      if (u.xhr) u.xhr.abort();
      else if (u.status === "queued") { u.status = "failed"; u.error = "Cancelled"; drawUploads(); }
    } }, icon("x"));
  }
  const bar = u.status === "uploading" ? h("div", { class: "up-bar" }, h("div")) : null;
  if (bar) bar.firstChild.style.width = (u.file.size ? (u.loaded / u.file.size) * 100 : 100) + "%";
  return h("li", {}, icon(KIND[kind].icon, "k-" + kind), h("div", { class: "up-name" }, h("div", { text: u.name, title: u.key }), status, bar), end);
}

function closeUploads() {
  const active = U.items.some((u) => u.status === "uploading" || u.status === "queued");
  if (active) {
    $("#uploads").classList.add("collapsed");
    return;
  }
  U.items = [];
  $("#uploads").hidden = true;
}

// Reads dropped files, walking into dropped folders.
function filesFromDrop(dt) {
  const entries = [...dt.items].filter((i) => i.kind === "file").map((i) => i.webkitGetAsEntry?.()).filter(Boolean);
  if (!entries.length) return Promise.resolve([...dt.files].map((file) => ({ file, path: file.name })));
  const out = [];
  const walk = async (entry, prefix) => {
    if (entry.isFile) {
      const file = await new Promise((res, rej) => entry.file(res, rej));
      out.push({ file, path: prefix + file.name });
    } else if (entry.isDirectory) {
      const reader = entry.createReader();
      for (;;) {
        const batch = await new Promise((res, rej) => reader.readEntries(res, rej));
        if (!batch.length) break;
        for (const e of batch) await walk(e, prefix + entry.name + "/");
      }
    }
  };
  return Promise.all(entries.map((e) => walk(e, ""))).then(() => out);
}

// MARK: - Drag and drop

const INTERNAL = "application/x-loft-items";
let dragDepth = 0;

function dropFolderFrom(target) {
  const node = target.closest?.("[data-key], [data-drop]");
  if (!node) return null;
  if (node.dataset.drop !== undefined) return node.dataset.drop;
  return node.dataset.key.endsWith("/") ? node.dataset.key : null;
}

function setupDragAndDrop() {
  const c = content();
  c.addEventListener("dragstart", (e) => {
    const node = e.target.closest?.("[data-key]");
    if (!node) return;
    if (!S.selected.has(node.dataset.key)) select(node.dataset.key);
    e.dataTransfer.setData(INTERNAL, JSON.stringify([...S.selected]));
    e.dataTransfer.effectAllowed = "move";
    const n = S.selected.size;
    if (n > 1) {
      const ghost = h("div", { class: "toast" }, icon("file"), plural(n, "item"));
      ghost.style.position = "fixed";
      ghost.style.top = "-100px";
      document.body.append(ghost);
      e.dataTransfer.setDragImage(ghost, 20, 20);
      setTimeout(() => ghost.remove());
    }
  });

  let hovered = null;
  const setHover = (node) => {
    if (hovered === node) return;
    hovered?.classList.remove("drop-hover");
    hovered = node;
    node?.classList.add("drop-hover");
  };

  document.addEventListener("dragenter", (e) => {
    if (!e.dataTransfer.types.includes("Files") || $("#app").hidden) return;
    dragDepth++;
    $("#drop-overlay").hidden = false;
  });
  document.addEventListener("dragleave", (e) => {
    if (!e.dataTransfer.types.includes("Files")) return;
    if (--dragDepth <= 0) { dragDepth = 0; $("#drop-overlay").hidden = true; setHover(null); }
  });
  document.addEventListener("dragover", (e) => {
    const internal = e.dataTransfer.types.includes(INTERNAL);
    const files = e.dataTransfer.types.includes("Files");
    if (!internal && !files) return;
    const folder = dropFolderFrom(e.target);
    const node = folder !== null ? e.target.closest("[data-key], [data-drop]") : null;
    if (internal) {
      if (folder === null || S.selected.has(folder)) { setHover(null); return; }
      e.preventDefault();
      e.dataTransfer.dropEffect = "move";
      setHover(node);
      return;
    }
    e.preventDefault();
    e.dataTransfer.dropEffect = "copy";
    setHover(node);
    const dest = folder ?? uploadTarget();
    $("#drop-target").textContent = "to " + folderLocation(dest);
  });
  document.addEventListener("drop", async (e) => {
    const internal = e.dataTransfer.types.includes(INTERNAL);
    const folder = dropFolderFrom(e.target);
    setHover(null);
    dragDepth = 0;
    $("#drop-overlay").hidden = true;
    if (internal) {
      if (folder === null) return;
      e.preventDefault();
      const keys = JSON.parse(e.dataTransfer.getData(INTERNAL) || "[]");
      const items = keys.map((k) => S.items.get(k)).filter(Boolean)
        .filter((i) => i.key !== folder && !(i.type === "folder" && folder.startsWith(i.key)));
      const names = siblingNames(folder);
      const clash = items.find((i) => names.has(i.name.toLowerCase()) && (i.type === "folder" ? i.parent : i.dir) !== folder);
      if (clash) return toast(`“${clash.name}” already exists there`, { error: true });
      return moveInto(items.filter((i) => (i.type === "folder" ? i.parent : i.dir) !== folder), folder);
    }
    if (!e.dataTransfer.types.includes("Files") || $("#app").hidden) return;
    e.preventDefault();
    const dest = folder ?? uploadTarget();
    enqueue(await filesFromDrop(e.dataTransfer), dest);
  });
  document.addEventListener("dragend", () => setHover(null));
}

// MARK: - Events

function setupEvents() {
  const c = content();
  const coarse = matchMedia("(pointer: coarse)");

  c.addEventListener("click", (e) => {
    if (e.target.closest("a[data-reveal]")) {
      e.preventDefault();
      return reveal(e.target.closest("a[data-reveal]").dataset.reveal);
    }
    if (e.target.closest("a, button:not([data-menu])")) return;
    const node = e.target.closest("[data-key]");
    if (!node) { if (!e.shiftKey && !e.metaKey && !e.ctrlKey) clearSelection(); return; }
    const key = node.dataset.key;
    keyboardNav = false;
    if (e.target.closest("[data-menu]")) {
      if (!S.selected.has(key)) select(key);
      showMenu(0, 0, itemMenu(selectedItems()), { anchor: e.target.closest("[data-menu]") });
      return;
    }
    if (coarse.matches && !S.selected.size) return openItem(S.items.get(key));
    select(key, { toggle: e.metaKey || e.ctrlKey || (coarse.matches && S.selected.size > 0), range: e.shiftKey });
  });

  c.addEventListener("dblclick", (e) => {
    const node = e.target.closest("[data-key]");
    if (node && !e.target.closest("button, a")) openItem(S.items.get(node.dataset.key));
  });

  c.addEventListener("contextmenu", (e) => {
    const node = e.target.closest("[data-key]");
    e.preventDefault();
    if (!node) {
      clearSelection();
      return showMenu(e.clientX, e.clientY, newMenu());
    }
    if (!S.selected.has(node.dataset.key)) select(node.dataset.key);
    showMenu(e.clientX, e.clientY, itemMenu(selectedItems()));
  });

  $("#new-button").addEventListener("click", (e) => showMenu(0, 0, newMenu(), { anchor: e.currentTarget }));
  $("#sort-button").addEventListener("click", (e) => showMenu(0, 0, sortMenu(), { anchor: e.currentTarget }));
  $("#view-toggle").addEventListener("click", (e) => {
    const b = e.target.closest("[data-view]");
    if (!b) return;
    S.layout = b.dataset.view;
    store.set("layout", S.layout);
    render({ keepScroll: true });
  });
  $("#refresh-button").addEventListener("click", () => load());
  $("#theme-button").addEventListener("click", toggleTheme);
  $("#settings-button").addEventListener("click", settingsDialog);
  $("#logout-button").addEventListener("click", async () => {
    await api("/_loft/api/logout", { method: "POST" }).catch(() => {});
    showLogin();
  });
  $("#menu-button").addEventListener("click", () => $("#app").classList.toggle("nav-open"));
  $("#scrim").addEventListener("click", () => $("#app").classList.remove("nav-open"));
  $("#nav").addEventListener("click", (e) => {
    const a = e.target.closest("a");
    if (a && a.getAttribute("href") === (location.hash || "#/")) { e.preventDefault(); onRoute(); }
  });

  $("#selection-bar").addEventListener("click", (e) => {
    const act = e.target.closest("[data-act]")?.dataset.act;
    const items = selectedItems();
    if (!act) return;
    if (act === "clear") return clearSelection();
    if (!items.length) return;
    if (act === "download") downloadItems(items);
    if (act === "share") shareDialog(items[0]);
    if (act === "rename") renameDialog(items[0]);
    if (act === "move") moveDialog(items);
    if (act === "visibility") setVisibility(items, filesIn(items).some((f) => !f.private));
    if (act === "delete") deleteDialog(items);
  });

  const search = $("#search");
  const runSearch = debounce(() => {
    S.query = search.value;
    S.selected.clear();
    S.anchor = S.focus = null;
    render();
    content().scrollTop = 0;
  }, 70);
  search.addEventListener("input", runSearch);
  search.addEventListener("keydown", (e) => {
    if (e.key === "Escape") { search.value = ""; runSearch(); search.blur(); }
    if (e.key === "Enter" || e.key === "ArrowDown") {
      e.preventDefault();
      const first = S.visible[0];
      if (first) { keyboardNav = true; search.blur(); select(first.key); }
    }
  });

  $("#file-input").addEventListener("change", (e) => {
    enqueue([...e.target.files].map((file) => ({ file, path: file.name })), uploadTarget());
    e.target.value = "";
  });
  $("#folder-input").addEventListener("change", (e) => {
    enqueue([...e.target.files].map((file) => ({ file, path: file.webkitRelativePath || file.name })), uploadTarget());
    e.target.value = "";
  });
  $("#uploads-collapse").addEventListener("click", () => $("#uploads").classList.toggle("collapsed"));
  $("#uploads-close").addEventListener("click", closeUploads);

  $("#viewer").addEventListener("click", (e) => {
    const act = e.target.closest("[data-v]")?.dataset.v;
    if (act) viewerAction(act);
    else if (e.target.id === "viewer-stage") closeViewer();
  });

  $("#modal").addEventListener("mousedown", (e) => { if (e.target.id === "modal") dialogState?.close(); });
  document.addEventListener("mousedown", (e) => { if (menuState && !e.target.closest("#menu")) closeMenu(); });
  addEventListener("resize", closeMenu);
  c.addEventListener("scroll", () => { closeMenu(); drawSoon(); }, { passive: true });
  new ResizeObserver(resizeLists).observe(c);
  addEventListener("hashchange", onRoute);
  addEventListener("focus", () => { if (S.loaded && Date.now() - S.loadedAt > 30000) load({ quiet: true }); });
  addEventListener("beforeunload", (e) => {
    if (S.saving || U.items.some((u) => u.status === "uploading" || u.status === "queued")) e.preventDefault();
  });
  document.addEventListener("keydown", onKey);
}

function onKey(e) {
  const typing = e.target.matches?.("input, textarea, select");
  const mod = e.metaKey || e.ctrlKey;

  if (menuState) {
    const { buttons } = menuState;
    if (e.key === "Escape") { e.preventDefault(); return closeMenu(); }
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      buttons[menuState.index]?.classList.remove("hl");
      menuState.index = (menuState.index + (e.key === "ArrowDown" ? 1 : -1) + buttons.length) % buttons.length;
      buttons[menuState.index].classList.add("hl");
      return;
    }
    if (e.key === "Enter" && menuState.index >= 0) { e.preventDefault(); return buttons[menuState.index].click(); }
    return;
  }
  if (dialogState) {
    if (e.key === "Escape") { e.preventDefault(); dialogState.close(); }
    return;
  }
  if (!$("#viewer").hidden) {
    if (e.key === "Escape" || e.key === " ") { e.preventDefault(); closeViewer(); }
    else if (e.key === "ArrowLeft") viewerAction("prev");
    else if (e.key === "ArrowRight") viewerAction("next");
    else if (e.key === "i") viewerAction("info");
    return;
  }
  if ($("#app").hidden || typing) return;

  if (e.key === "/" || (mod && e.key === "k")) {
    e.preventDefault();
    $("#search").focus();
    $("#search").select();
    return;
  }
  const items = selectedItems();
  if (e.key === "Escape") {
    if (S.selected.size) clearSelection();
    else if (S.query) { $("#search").value = ""; S.query = ""; render(); }
    return;
  }
  if (mod && e.key === "a") {
    e.preventDefault();
    S.selected = new Set(S.visible.map((i) => i.key));
    paintSelection();
    return;
  }
  if ((e.key === "Delete" || e.key === "Backspace") && items.length) { e.preventDefault(); return deleteDialog(items); }
  if (e.key === "F2" && items.length === 1) { e.preventDefault(); return renameDialog(items[0]); }
  if (e.key === "Enter" && items.length === 1) { e.preventDefault(); return openItem(items[0]); }
  if (e.key === " " && items.length === 1 && items[0].type === "file") { e.preventDefault(); return openItem(items[0]); }
  if (mod && e.key === "ArrowUp" && S.current.mode === "folder" && S.route.path) {
    e.preventDefault();
    const parent = S.folders.get(S.route.path)?.parent ?? "";
    S.pendingSelect = S.route.path;
    return navigate(folderHref(parent));
  }
  if (["ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown"].includes(e.key)) {
    e.preventDefault();
    moveFocus(e.key, e.shiftKey);
  }
}

function moveFocus(key, extend) {
  if (!S.visible.length) return;
  keyboardNav = true;
  const keys = S.visible.map((i) => i.key);
  let i = keys.indexOf(S.focus);
  if (i < 0) { select(keys[0]); return scrollToKey(keys[0]); }
  const step = key === "ArrowUp" || key === "ArrowDown" ? lists.find((l) => l.items.includes(S.visible[i])).columns : 1;
  const delta = key === "ArrowLeft" || key === "ArrowUp" ? -step : step;
  if (S.layout === "list" && (key === "ArrowLeft" || key === "ArrowRight")) return;
  i = Math.max(0, Math.min(keys.length - 1, i + delta));
  select(keys[i], { range: extend });
  scrollToKey(keys[i]);
}

// MARK: - Theme

function applyTheme(theme) {
  if (theme) document.documentElement.dataset.theme = theme;
  else delete document.documentElement.dataset.theme;
  const dark = theme ? theme === "dark" : matchMedia("(prefers-color-scheme: dark)").matches;
  $("#theme-button use").setAttribute("href", dark ? "#i-sun" : "#i-moon");
}

function toggleTheme() {
  const current = document.documentElement.dataset.theme || (matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light");
  const next = current === "dark" ? "light" : "dark";
  store.set("theme", next);
  applyTheme(next);
}

// MARK: - Sign in

function showLogin() {
  forget();
  $("#app").hidden = true;
  $("#viewer").hidden = true;
  $("#login").hidden = false;
  $("#login-password").value = "";
  $("#login-password").focus();
}

function setupLogin() {
  $("#login-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const err = $("#login-error");
    const button = $("button", e.currentTarget);
    err.textContent = "";
    button.disabled = true;
    try {
      await api("/_loft/api/login", { method: "POST", body: { password: $("#login-password").value } });
      $("#login").hidden = true;
      await start();
    } catch (error) {
      err.textContent = error.message;
      $("#login-password").select();
    } finally {
      button.disabled = false;
    }
  });
}

// MARK: - Start

function showApp() {
  $("#app").hidden = false;
  $("#logout-button").hidden = !S.authRequired;
  render();
}

// With a copy of the listing the drive shows at once and everything is fetched
// together. Without one, the visitor most likely has to sign in first.
async function start() {
  S.route = parseRoute();
  const hasCopy = S.loaded;
  const session = api("/_loft/api/session");
  if (hasCopy) {
    showApp();
    load();
  }
  const { authed, ...about } = await session;
  Object.assign(S, about);
  if (!authed) return showLogin();
  api("/_loft/api/settings").then((settings) => (S.settings = settings)).catch(() => {});
  if (hasCopy) return;
  showApp();
  await load();
}

async function boot() {
  applyTheme(store.get("theme", null));
  matchMedia("(prefers-color-scheme: dark)").addEventListener("change", () => applyTheme(store.get("theme", null)));
  setupLogin();
  setupEvents();
  setupDragAndDrop();
  try {
    openCopy();
    await start();
  } catch (err) {
    if (S.loaded) return toast(err.message, { error: true });
    document.body.append(h("p", { class: "muted", text: "Couldn't start: " + err.message }));
  }
}

boot();
