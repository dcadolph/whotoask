// whotoask web UI: an ask view over /api/ask and directory views over
// /api/directory, routed by location.hash. Result text is set with
// textContent so indexed data cannot inject markup.

// NOT_FOR is the use the findings must never be put to. It appears wherever
// the page describes a person's record, so it travels with the finding.
const NOT_FOR = "Do not use WhoToAsk to judge anyone: "
  + "not in performance reviews, pay, discipline, or layoffs.";

const form = document.getElementById("ask-form");
const qInput = document.getElementById("q");
const modeSeg = document.getElementById("mode-seg");
const statusEl = document.getElementById("status");
const summaryEl = document.getElementById("summary");
const peopleSection = document.getElementById("people-section");
const channelsSection = document.getElementById("channels-section");
const peopleEl = document.getElementById("people");
const channelsEl = document.getElementById("channels");
const button = form.querySelector("button");
const examplesEl = document.getElementById("examples");
const askView = document.getElementById("view-ask");
const dirView = document.getElementById("view-directory");
const recallView = document.getElementById("view-recall");
const recallForm = document.getElementById("recall-form");
const recallQuery = document.getElementById("recall-q");
const recallStatus = document.getElementById("recall-status");
const recallList = document.getElementById("recall-list");
const recallScope = document.getElementById("recall-scope");
const recallSince = document.getElementById("recall-since");
const recallSources = document.getElementById("recall-sources");
const recallSlabel = document.getElementById("recall-slabel");
const recallCount = document.getElementById("recall-count");
const expView = document.getElementById("view-exposure");
const expStatus = document.getElementById("exp-status");
const expRisk = document.getElementById("exp-risk");
const expDrift = document.getElementById("exp-drift");
const expRegions = document.getElementById("exp-regions");
const expSpans = document.getElementById("exp-spans");
const expDepInput = document.getElementById("exp-dep-input");
const expDepGo = document.getElementById("exp-dep-go");
const expDepResult = document.getElementById("exp-dep-result");
const expDepPeople = document.getElementById("exp-dep-people");
const expProofGo = document.getElementById("exp-proof-go");
const expProofOut = document.getElementById("exp-proof-out");
const cliView = document.getElementById("view-cli");
const cliTabs = document.getElementById("cli-tabs");
const cliOut = document.getElementById("cli-out");
const cliStatus = document.getElementById("cli-status");
const cliNote = document.getElementById("cli-note");
// The commands the demo can print, in the order somebody would run them.
const CLI_COMMANDS = [
  { cmd: "ask", label: "whotoask ask" },
  { cmd: "ask-llm", label: "whotoask ask --mode llm", recorded: true },
  { cmd: "risk", label: "whotoask risk" },
  { cmd: "ownership", label: "whotoask ownership" },
  { cmd: "related", label: "whotoask related" },
  { cmd: "attest", label: "whotoask attest" },
];
let cliCurrent = "";
let recallData = null;
let recallSourceFilter = null;
let recallTimer = null;
const dirTitle = document.getElementById("dir-title");
const dirFilter = document.getElementById("dir-filter");
const dirStatus = document.getElementById("dir-status");
const dirList = document.getElementById("dir-list");
const sideNav = document.getElementById("side-nav");
const dirSort = document.getElementById("dir-sort");
const dirControls = document.querySelector(".dir-controls");
const facetTeam = document.getElementById("facet-team");
const facetOrg = document.getElementById("facet-org");

// The active answer mode and AI provider, driven by the segmented controls.
let currentMode = "keyword";
let currentProvider = "ollama";

// providerTouched blocks the server default from stomping a user's pick.
let providerTouched = false;

// modesReport holds readiness from /api/modes: modes, providers, provider.
let modesReport = { modes: {}, providers: {} };

const providerSeg = document.getElementById("provider-seg");

// PROVIDER_LABELS names providers the way people know them.
const PROVIDER_LABELS = {
  ollama: "the local model", anthropic: "Claude", openai: "ChatGPT", gemini: "Gemini",
};

modeSeg.addEventListener("click", (event) => {
  const btn = event.target.closest(".seg-btn");
  if (!btn) return;
  currentMode = btn.dataset.mode;
  for (const b of modeSeg.querySelectorAll(".seg-btn")) {
    b.classList.toggle("active", b === btn);
    b.setAttribute("aria-pressed", String(b === btn));
  }
  providerSeg.hidden = currentMode !== "llm";
  showModeHint();
  if (currentMode !== "keyword") loadModes().then(showModeHint);
});

providerSeg.addEventListener("click", (event) => {
  const btn = event.target.closest(".seg-btn");
  if (!btn) return;
  currentProvider = btn.dataset.provider;
  providerTouched = true;
  syncProviderButtons();
  showModeHint();
  loadModes().then(showModeHint);
});

// syncProviderButtons marks the active provider button.
function syncProviderButtons() {
  for (const b of providerSeg.querySelectorAll(".seg-btn")) {
    const active = b.dataset.provider === currentProvider;
    b.classList.toggle("active", active);
    b.setAttribute("aria-pressed", String(active));
  }
}

// providerInfo is the readiness of the currently selected AI provider.
function providerInfo() {
  return (modesReport.providers || {})[currentProvider] || (modesReport.modes || {}).llm;
}

// loadModes refreshes readiness, marks unready modes and providers with a
// dot, and upgrades tooltips with the specific guidance.
async function loadModes() {
  try {
    const res = await fetch("/api/modes");
    if (!res.ok) return;
    modesReport = await res.json();
  } catch (err) {
    return;
  }
  if (!providerTouched && modesReport.provider) {
    currentProvider = modesReport.provider;
    syncProviderButtons();
  }
  const modes = modesReport.modes || {};
  for (const b of modeSeg.querySelectorAll(".seg-btn")) {
    const info = b.dataset.mode === "llm" ? providerInfo() : modes[b.dataset.mode];
    if (!info) continue;
    b.classList.toggle("warn", info.ready === false);
    // The AI button keeps its generic tooltip; provider buttons carry the
    // provider-specific guidance.
    if (info.hint && b.dataset.mode !== "llm") b.dataset.tip = info.hint;
  }
  const providers = modesReport.providers || {};
  for (const b of providerSeg.querySelectorAll(".seg-btn")) {
    const info = providers[b.dataset.provider];
    if (!info) continue;
    b.classList.toggle("warn", info.ready === false);
    if (info.hint) b.dataset.tip = info.hint;
  }
}

// showModeHint puts the selected mode or provider's guidance on the status
// line, so picking AI without a model tells you what to do before you ask.
function showModeHint() {
  const info = currentMode === "llm" ? providerInfo() : (modesReport.modes || {})[currentMode];
  if (info && info.hint) statusEl.textContent = info.hint;
}

// showExamples offers a few questions this index can actually answer, taken
// from the subjects the most people work on. Hardcoded examples go stale the
// moment they name something the index does not have, and a suggested question
// that returns nothing is the worst possible first impression.
async function showExamples() {
  let subjects = [];
  try {
    const dir = await directory();
    subjects = (dir.topics || []).slice(0, 3).map((t) => String(t.name).replace(/-/g, " "));
  } catch (err) {
    // Fall through to the generic prompts below.
  }
  const queries = subjects.length
    ? subjects.map((s, i) => (i === 0 ? "who do I talk to about " + s : "who to ask about " + s))
    : ["who do I talk to about billing", "who to ask about kubernetes", "vacation policy"];
  examplesEl.replaceChildren();
  for (const example of queries) {
    const b = el("button", "example", example);
    b.type = "button";
    b.addEventListener("click", () => runAsk(example));
    examplesEl.appendChild(b);
  }
}

form.addEventListener("submit", async (event) => {
  event.preventDefault();
  await ask();
});

async function ask() {
  const q = qInput.value.trim();
  if (!q) return;

  button.disabled = true;
  examplesEl.hidden = true;
  clearResults();
  statusEl.textContent =
    currentMode === "llm" ? "Asking " + (PROVIDER_LABELS[currentProvider] || "the model") + "..."
    : currentMode === "semantic" ? "Searching by meaning..."
    : "Searching...";

  try {
    const params = new URLSearchParams({ q, mode: currentMode });
    if (currentMode === "llm" && currentProvider) params.set("provider", currentProvider);
    setParam("person", "");
    setParam("q", q);
    const res = await fetch("/api/ask?" + params.toString());
    const data = await res.json();
    if (!res.ok) {
      statusEl.textContent = "Error: " + (data.error || res.statusText);
      return;
    }
    render(data);
  } catch (err) {
    statusEl.textContent = "Request failed: " + err.message;
  } finally {
    button.disabled = false;
  }
}

// runAsk switches to the ask view and runs the query.
function runAsk(q) {
  qInput.value = q;
  if (location.hash && location.hash !== "#/") location.hash = "#/";
  showView("ask");
  ask();
}

// setParam updates one query parameter in the address bar without reloading.
function setParam(key, val) {
  const p = new URLSearchParams(location.search);
  if (val) {
    p.set(key, val);
  } else {
    p.delete(key);
  }
  const s = p.toString();
  history.replaceState(null, "", (s ? "?" + s : location.pathname) + location.hash);
}

function clearResults() {
  summaryEl.hidden = true;
  summaryEl.textContent = "";
  peopleEl.replaceChildren();
  channelsEl.replaceChildren();
  peopleSection.hidden = true;
  channelsSection.hidden = true;
}

function render(data) {
  if (data.summary) {
    summaryEl.textContent = data.summary;
    summaryEl.hidden = false;
  }
  // The departed close the people list, marked, rather than open a section of
  // their own, so the order reads as one list with them at the bottom.
  const people = (data.people || []).concat(data.departed || []);
  const channels = data.channels || [];

  people.forEach((p) => peopleEl.appendChild(personCard(p, data.query)));
  channels.forEach((c) => channelsEl.appendChild(channelCard(c, data.query)));
  peopleSection.hidden = people.length === 0;
  channelsSection.hidden = channels.length === 0;

  if (people.length === 0 && channels.length === 0) {
    statusEl.textContent =
      "No matches. Try fewer or different words, or browse Topics for what the index knows.";
  } else {
    // Counted apart, as the terminal and the JSON list them, so the people
    // count stays within the asked limit.
    const departed = (data.departed || []).length;
    statusEl.textContent = (people.length - departed) + " people, "
      + (departed ? departed + " departed, " : "") + channels.length + " channels";
  }
}

function chips(parent, items) {
  if (!items || !items.length) return;
  const wrap = el("div", "chips");
  for (const item of items) wrap.appendChild(el("span", "chip", item));
  parent.appendChild(wrap);
}

// voteButtons draws the helpful and wrong buttons for one result. Only a vote
// on a channel takes a note, since a note on a person's vote is a note on them.
function voteButtons(query, target) {
  const wrap = el("div", "votes");
  const noted = !target.person;
  const note = document.createElement("input");
  note.className = "vote-note";
  note.type = "text";
  note.placeholder = "why? (optional)";
  for (const [label, vote] of [["helpful", "helpful"], ["wrong", "not-helpful"]]) {
    const button = el("button", "vote", label);
    button.type = "button";
    button.addEventListener("click", async () => {
      try {
        const res = await fetch("/api/feedback", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ query, vote, comment: noted ? note.value.trim() : "", ...target }),
        });
        wrap.replaceChildren(el("span", "voted", res.ok ? "thanks" : "failed"));
      } catch (err) {
        wrap.replaceChildren(el("span", "voted", "failed"));
      }
    });
    wrap.appendChild(button);
  }
  if (noted) wrap.appendChild(note);
  return wrap;
}

// initials reduces a name to one or two letters for an avatar.
function initials(name) {
  const parts = (name || "").trim().split(/\s+/).filter(Boolean);
  if (!parts.length) return "?";
  return (parts[0][0] + (parts.length > 1 ? parts[parts.length - 1][0] : "")).toUpperCase();
}

// avatarHue derives a stable hue from a name, so the same person is always the
// same color without storing anything.
function avatarHue(name) {
  let h = 0;
  for (let i = 0; i < (name || "").length; i++) h = (h * 31 + name.charCodeAt(i)) % 360;
  return h;
}

// personAvatar builds the round initials mark. It carries no information the
// row does not already state; it exists so a list of people scans as people.
function personAvatar(name) {
  const av = el("div", "avatar", initials(name));
  const hue = avatarHue(name || "");
  // The hue folds into the warm band from 10 to 45 degrees: rust to ochre.
  av.style.background = "hsl(" + (10 + hue % 36) + " 42% 22%)";
  av.style.color = "hsl(" + (10 + hue % 36) + " 70% 78%)";
  return av;
}

// personCard draws one person in an answer. It carries no position number and
// no strength mark: the list is already best match first, and the reasons say
// why each person matched.
function personCard(p, query) {
  const card = el("div", "card person-card");

  const head = el("div", "person-head");
  head.appendChild(personAvatar(p.name || p.email || ""));
  const who = el("div", "person-who");
  const name = el("div", "name");
  const toggle = el("button", "name-toggle", p.name || p.email || "unknown");
  toggle.type = "button";
  toggle.title = "Show this person's record";
  toggle.addEventListener("click", () => openProfile(p.id || p.email));
  name.appendChild(toggle);
  who.appendChild(name);
  const sub = [p.title, p.team, p.deactivated ? "deactivated" : ""].filter(Boolean).join(" · ");
  if (sub) who.appendChild(el("div", "sub", sub));
  head.appendChild(who);

  // Contact sits at the end of the head row: the email and its copy button
  // together, so the row answers "who" on the left and "reach them" on the
  // right instead of stacking three lines of the same person.
  if (p.email) {
    const contact = el("div", "person-contact");
    contact.appendChild(el("span", "person-mail", p.email));
    const copyText = ((p.name || "") + " <" + p.email + ">").trim();
    contact.appendChild(copyButton(copyText));
    head.appendChild(contact);
  }
  card.appendChild(head);
  chips(card, p.reasons);
  if (query && p.id && document.body.dataset.voting) card.appendChild(voteButtons(query, { person: p.id }));
  return card;
}

async function openProfile(id) {
  if (!id) return;
  try {
    const res = await fetch("/api/person?id=" + encodeURIComponent(id));
    if (!res.ok) return;
    showProfile(await res.json());
  } catch (err) {
    // A failed lookup just leaves the page as it is.
  }
}

// A dialog has to say it is one, keep the keyboard inside itself, and hand
// focus back where it came from. Without that, opening a profile leaves the
// caret behind the modal: Tab walks the page underneath, and nothing announces
// that anything opened at all.
let modalReturn = null;

// openModal marks a backdrop as a dialog, moves focus into it, and remembers
// what to give focus back to.
function openModal(backdrop, label) {
  backdrop.setAttribute("role", "dialog");
  backdrop.setAttribute("aria-modal", "true");
  if (label) backdrop.setAttribute("aria-label", label);
  modalReturn = document.activeElement;
  document.body.appendChild(backdrop);
  const first = backdrop.querySelector(
    "button, [href], input, select, textarea, [tabindex]:not([tabindex='-1'])");
  (first || backdrop).focus();
  if (!first) backdrop.setAttribute("tabindex", "-1");
}

// closeModal removes a dialog and returns focus to whatever opened it, so the
// keyboard does not start again from the top of the page.
function closeModal(backdrop) {
  if (!backdrop) return;
  backdrop.remove();
  if (modalReturn && document.contains(modalReturn)) modalReturn.focus();
  modalReturn = null;
}

// trapTab keeps Tab inside the open dialog, cycling at either end.
function trapTab(event) {
  const backdrop = document.querySelector(".modal-backdrop[role='dialog']");
  if (!backdrop || event.key !== "Tab") return;
  const stops = [...backdrop.querySelectorAll(
    "button, [href], input, select, textarea, [tabindex]:not([tabindex='-1'])")]
    .filter((n) => n.offsetParent !== null);
  if (!stops.length) {
    event.preventDefault();
    return;
  }
  const first = stops[0], last = stops[stops.length - 1];
  if (event.shiftKey && document.activeElement === first) {
    event.preventDefault();
    last.focus();
  } else if (!event.shiftKey && document.activeElement === last) {
    event.preventDefault();
    first.focus();
  }
}

// personLink renders somebody's name as a way to reach them.
//
// A name is the most useful thing on the screen and was the most often dead: a
// channel listed its active members as plain text, and every knowledge-risk
// finding named the person it rests on without offering any way to find out who
// they are. It falls back to plain text when the finding carries a name but no
// identifier, since a button that cannot open anything is worse than a label.
function personLink(name, id) {
  const label = name || id || "";
  if (!id) return document.createTextNode(label);
  const button = el("button", "person-link", label);
  button.type = "button";
  button.title = "Show the record for " + label;
  button.addEventListener("click", (ev) => {
    ev.stopPropagation();
    openProfile(id);
  });
  return button;
}

function safeHref(url) {
  var s = String(url == null ? "" : url).trim();
  return /^(https?:|mailto:)/i.test(s) ? s : "#";
}

// messageApp names the chat app a link messages a person in: "slack" for a
// slack link, "teams" for an https link to a Teams chat, and "" for any other.
// The core's messageApp and the Mac app's MessageLink apply the same rule.
function messageApp(url) {
  let u;
  try {
    u = new URL(String(url == null ? "" : url));
  } catch (e) {
    return "";
  }
  if (u.protocol === "slack:") return "slack";
  if (u.protocol === "https:" && u.hostname === "teams.microsoft.com" && u.pathname.startsWith("/l/chat/")) {
    return "teams";
  }
  return "";
}

// CHAT_APPS maps a link's host, or the domain it ends in, to the chat app's
// name, as the Mac app's ChatApp does.
const CHAT_APPS = [
  ["slack.com", "Slack"],
  ["teams.microsoft.com", "Teams"],
  ["teams.cloud.microsoft", "Teams"],
  ["teams.live.com", "Teams"],
  ["discord.com", "Discord"],
  ["chat.google.com", "Google Chat"],
  ["zoom.us", "Zoom"],
  ["mattermost.com", "Mattermost"],
  ["webex.com", "Webex"],
];

// chatAppName names the app a channel's link opens. A host the list does not
// know is shown as the host itself, and a link with no host gives "".
function chatAppName(url) {
  let host = "";
  try {
    host = new URL(String(url == null ? "" : url)).hostname.toLowerCase();
  } catch (e) {
    return "";
  }
  for (const [domain, name] of CHAT_APPS) {
    if (host === domain || host.endsWith("." + domain)) return name;
  }
  return host.startsWith("www.") ? host.slice(4) : host;
}

// channelLabel shows a channel's name with a leading "#" when the name has no
// space. Slack names never hold one, and every Teams name does, as in
// "Payments / General", which is shown as it is.
function channelLabel(name) {
  const s = String(name == null ? "" : name);
  if (s === "" || s.includes(" ")) return s;
  return "#" + s;
}
function showProfile(p) {
  closeProfile();
  const backdrop = el("div", "modal-backdrop");
  backdrop.id = "profile-modal";
  backdrop.addEventListener("click", (event) => {
    if (event.target === backdrop) closeProfile();
  });
  const modal = el("div", "modal");

  const close = el("button", "modal-close", "close");
  close.type = "button";
  close.addEventListener("click", closeProfile);

  const header = el("div", "modal-head");
  header.appendChild(personAvatar(p.name || p.id || ""));
  const who = el("div", "person-who");
  who.appendChild(el("div", "name", p.name || p.id));
  const sub = [p.title, p.team, p.org].filter(Boolean).join(" · ");
  if (sub) who.appendChild(el("div", "sub", sub));
  header.appendChild(who);
  header.appendChild(close);
  modal.appendChild(header);

  const rows = el("div", "details");
  const row = (label, value) => {
    const r = el("div", "detail-row");
    r.appendChild(el("span", "detail-label", label));
    r.appendChild(value);
    rows.appendChild(r);
  };
  if (p.email) {
    const v = el("span", "detail-value", p.email);
    v.appendChild(copyButton(p.email));
    const mail = el("a", "detail-action", "email");
    mail.href = "mailto:" + p.email;
    v.appendChild(mail);
    row("Email", v);
  }
  const teamsChat = p.deactivated ? "" : (p.links || []).find((link) => messageApp(link) === "teams");
  if (teamsChat) {
    const chat = el("a", "detail-action", "Message in Teams");
    chat.href = safeHref(teamsChat);
    chat.target = "_blank";
    chat.rel = "noopener";
    const v = el("span", "detail-value");
    v.appendChild(chat);
    row("Message", v);
  }
  if (p.id && p.id !== p.email) row("Id", el("span", "detail-value", p.id));
  if (p.identities && p.identities.length) {
    const v = el("span", "detail-value detail-chips");
    for (const raw of p.identities) {
      const cut = String(raw).indexOf(":");
      const chip = el("span", "chip chip-id");
      if (cut > 0) {
        chip.appendChild(el("span", "chip-src", String(raw).slice(0, cut)));
        chip.appendChild(document.createTextNode(String(raw).slice(cut + 1)));
      } else {
        chip.textContent = String(raw);
      }
      v.appendChild(chip);
    }
    row("Also known as", v);
  }
  if (p.joins && p.joins.length) {
    const v = el("span", "detail-value detail-joins");
    for (const j of p.joins) {
      const line = el("div", "join-line");
      line.appendChild(el("span", "join-alias", j.alias));
      const pct = Math.round((j.confidence || 0) * 100);
      const bar = el("span", "join-bar");
      const fill = el("span", "join-bar-fill");
      fill.style.width = pct + "%";
      bar.appendChild(fill);
      line.appendChild(bar);
      line.appendChild(el("span", "join-pct", pct + "%"));
      line.appendChild(el("span", "join-reason", j.reason || ""));
      v.appendChild(line);
    }
    row("Merged by", v);
  }
  if (p.manager && (p.manager.name || p.manager.email)) {
    row("Manager", el("span", "detail-value", p.manager.name || p.manager.email));
  }
  if (p.channels && p.channels.length) {
    const v = el("span", "detail-value detail-chips");
    for (const c of p.channels) v.appendChild(el("span", "chip chip-channel", channelLabel(c)));
    row("Has posted in", v);
  }
  if (p.topics && p.topics.length) {
    const v = el("span", "detail-value detail-chips");
    for (const topic of p.topics) v.appendChild(el("span", "chip", topic));
    row("On record for", v);
  }
  modal.appendChild(rows);
  modal.appendChild(el("p", "not-for", NOT_FOR));
  backdrop.appendChild(modal);
  openModal(backdrop, "Profile: " + (p.name || p.email || "person"));
  setParam("person", p.id);
}

function closeProfile() {
  const open = document.getElementById("profile-modal");
  if (open) {
    closeModal(open);
    setParam("person", "");
  }
}

// The feedback bundle is offered, never sent: this panel only explains the
// command that writes the redacted file, because a web page with nothing to
// send is the strongest possible privacy claim about what it sends.
function showFeedbackHow() {
  const backdrop = el("div", "modal-backdrop");
  backdrop.id = "fbhow-modal";
  backdrop.addEventListener("click", (ev) => {
    if (ev.target === backdrop) closeModal(backdrop);
  });
  const box = el("div", "modal keys-modal");
  box.appendChild(el("h2", null, "Tell us how it went"));
  const p1 = el("p", "fb-how-p",
    "Your votes on answers stay on this machine and move the order of your own answers. " +
    "If you want to send us what they amount to, one command writes a file:");
  const pre = el("pre", "story-install", "whotoask feedback bundle");
  pre.appendChild(copyButton("whotoask feedback bundle"));
  const p2 = el("p", "fb-how-p",
    "It holds vote counts, the word counts of the questions, and the comments " +
    "you typed. Queries, names, and messages never appear in it. Read the " +
    "file, then attach it to a GitHub issue or an email yourself. Nothing here " +
    "can send it, on purpose.");
  box.appendChild(p1);
  box.appendChild(pre);
  box.appendChild(p2);
  backdrop.appendChild(box);
  openModal(backdrop, "How to send feedback");
}
const fbHow = document.getElementById("fb-how");
if (fbHow) fbHow.addEventListener("click", showFeedbackHow);

// typing reports whether the caret is somewhere a keystroke means a character
// rather than a command, so a shortcut never eats a letter mid-question.
function typing() {
  const node = document.activeElement;
  if (!node) return false;
  const tag = node.tagName;
  return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || node.isContentEditable;
}

// showShortcuts toggles the list of keys. Shortcuts nobody can discover are
// shortcuts nobody uses, so the page says what it answers to.
function showShortcuts() {
  const open = document.getElementById("keys-modal");
  if (open) {
    closeModal(open);
    return;
  }
  const backdrop = el("div", "modal-backdrop");
  backdrop.id = "keys-modal";
  backdrop.addEventListener("click", (ev) => {
    if (ev.target === backdrop) closeModal(backdrop);
  });
  const box = el("div", "modal keys-modal");
  box.appendChild(el("h2", null, "Keyboard"));
  const list = el("dl", "keys-list");
  const nav = [...sideNav.querySelectorAll("a")];
  for (const [key, what] of [
    ["/", "Search, or focus the question box"],
    ["1 - " + Math.min(nav.length, 9), "Jump to a section in the sidebar"],
    ["?", "Show or hide this list"],
    ["Esc", "Close whatever is open"],
  ]) {
    list.appendChild(el("dt", null, key));
    list.appendChild(el("dd", null, what));
  }
  box.appendChild(list);
  backdrop.appendChild(box);
  openModal(backdrop, "Keyboard shortcuts");
}

document.addEventListener("keydown", trapTab);

document.addEventListener("keydown", (event) => {
  if (event.key === "Escape") {
    const keys = document.getElementById("keys-modal");
    if (keys) {
      closeModal(keys);
      return;
    }
    closeProfile();
    return;
  }
  if (typing() || event.metaKey || event.ctrlKey || event.altKey) return;
  if (event.key === "/") {
    event.preventDefault();
    (currentView === "ask" ? qInput : dirFilter).focus();
    return;
  }
  if (event.key === "?") {
    event.preventDefault();
    showShortcuts();
    return;
  }
  // A digit goes to that entry in the sidebar, counted as it is displayed, so
  // the number beside a section in the shortcuts list is the one that works.
  if (event.key >= "1" && event.key <= "9") {
    const nav = [...sideNav.querySelectorAll("a")];
    const target = nav[Number(event.key) - 1];
    if (target) {
      event.preventDefault();
      target.click();
      if (target.getAttribute("href").startsWith("#")) location.hash = target.getAttribute("href");
    }
  }
});

function channelCard(c, query) {
  const card = el("div", "card");
  const name = el("div", "name", channelLabel(c.name));
  name.appendChild(copyButton(channelLabel(c.name)));
  card.appendChild(name);
  if (c.topic) card.appendChild(el("div", "sub", c.topic));

  const members = c.members || [];
  if (members.length) {
    const sub = el("div", "sub");
    sub.appendChild(document.createTextNode("Active: "));
    members.forEach((m, i) => {
      if (i) sub.appendChild(document.createTextNode(", "));
      sub.appendChild(personLink(m.name || m.email || "", m.email || m.id));
    });
    card.appendChild(sub);
  }
  if (c.url) {
    const app = chatAppName(c.url);
    const link = el("a", "card-open", app ? "Open in " + app : "Open");
    link.href = safeHref(c.url);
    link.target = "_blank";
    link.rel = "noopener";
    card.appendChild(link);
  }
  chips(card, c.reasons);
  if (query && c.name && document.body.dataset.voting) card.appendChild(voteButtons(query, { channel: c.name }));
  return card;
}

// Directory views: one fetch, cached for the page's life, filtered client side.

const DIR_VIEWS = {
  people: {
    title: "People",
    empty: "No people indexed yet. Any source with authors fills this: try whotoask index --source git --repo-path <a repository>.",
  },
  channels: {
    title: "Channels",
    empty: "No channels indexed yet. Channels come from Slack or Microsoft Teams, so this stays empty until one of them has been indexed.",
  },
  teams: {
    title: "Teams",
    empty: "No teams indexed yet. Teams come from a source of record such as an org CSV or a directory, not from activity.",
  },
  topics: {
    title: "Topics",
    empty: "No topics indexed yet. Subjects are read out of the work itself, so indexing any source will fill this.",
  },
};

let dirPromise = null;

// directory fetches /api/directory once and caches the result.
function directory() {
  if (!dirPromise) {
    dirPromise = fetch("/api/directory").then((res) => {
      if (!res.ok) throw new Error(res.statusText);
      return res.json();
    });
    dirPromise.catch(() => (dirPromise = null));
  }
  return dirPromise;
}

let currentView = "ask";

// pendingTeamFacet carries a team chosen in the Teams view into the People
// facet on the next render.
let pendingTeamFacet = "";

// viewFromHash maps the location hash to a view name.
function viewFromHash() {
  const name = location.hash.replace(/^#\//, "");
  if (name === "recall" && recallView) return "recall";
  if (name === "exposure" && expView) return "exposure";
  if (name === "cli" && cliView) return "cli";
  return DIR_VIEWS[name] ? name : "ask";
}

// showView flips between the ask view and a directory view and marks the nav.
function showView(view) {
  currentView = view;
  askView.hidden = view !== "ask";
  dirView.hidden = view === "ask" || view === "recall" || view === "exposure" || view === "cli";
  if (recallView) recallView.hidden = view !== "recall";
  if (expView) expView.hidden = view !== "exposure";
  if (cliView) cliView.hidden = view !== "cli";
  for (const a of sideNav.querySelectorAll("a")) {
    a.classList.toggle("active", a.dataset.view === view);
  }
  facetTeam.hidden = view !== "people";
  facetOrg.hidden = view !== "people";
  if (view === "recall") {
    openRecall();
    return;
  }
  if (view === "exposure") {
    renderExposure();
    return;
  }
  if (view === "cli") {
    const want = new URLSearchParams(location.search).get("cmd");
    renderCLI(want || cliCurrent || CLI_COMMANDS[0].cmd);
    return;
  }
  if (view !== "ask") {
    dirTitle.textContent = DIR_VIEWS[view].title;
    dirFilter.placeholder = "Filter " + view + "...";
    renderDirectory(view);
  }
}

// fillFacets populates the team and org dropdowns from the people directory,
// once, and applies any team picked from the Teams view.
function fillFacets(people) {
  if (!facetTeam.options.length) {
    fillFacet(facetTeam, "All teams", people.map((p) => p.team));
    fillFacet(facetOrg, "All orgs", people.map((p) => p.org));
  }
  if (pendingTeamFacet) {
    facetTeam.value = pendingTeamFacet;
    if (facetTeam.value !== pendingTeamFacet) facetTeam.value = "";
    pendingTeamFacet = "";
  }
}

// fillFacet fills one dropdown with an all option plus sorted unique values.
function fillFacet(sel, allLabel, values) {
  const all = document.createElement("option");
  all.value = "";
  all.textContent = allLabel;
  sel.appendChild(all);
  const unique = [...new Set(values.filter(Boolean))].sort((a, b) => a.localeCompare(b));
  for (const v of unique) {
    const opt = document.createElement("option");
    opt.value = v;
    opt.textContent = v;
    sel.appendChild(opt);
  }
}

// fillNavCounts writes entity counts into the sidebar once the directory
// loads. A failed load just leaves the nav plain.
async function fillNavCounts() {
  try {
    const dir = await directory();
    for (const span of document.querySelectorAll(".nav-count")) {
      span.textContent = (dir[span.dataset.count] || []).length;
    }
  } catch (err) {
    // The nav works without counts.
  }
}

async function renderDirectory(view) {
  dirStatus.textContent = "Loading...";
  dirList.replaceChildren();
  let dir;
  try {
    dir = await directory();
  } catch (err) {
    dirStatus.textContent = "Could not load the directory: " + err.message;
    return;
  }
  if (currentView !== view) return;

  const rows = dir[view] || [];
  if (view === "people") fillFacets(rows);
  const q = dirFilter.value.trim().toLowerCase();
  let shown = q ? rows.filter((r) => rowText(r).includes(q)) : rows;
  if (view === "people") {
    if (facetTeam.value) shown = shown.filter((r) => r.team === facetTeam.value);
    if (facetOrg.value) shown = shown.filter((r) => r.org === facetOrg.value);
  }

  const sorts = fillSorts(view);
  const chosen = sorts.find(([k]) => k === dirSort?.value) || sorts[0];
  if (chosen) shown = shown.slice().sort(chosen[2]);
  fillExport(view, () => shown);

  dirList.replaceChildren();
  for (const r of shown) dirList.appendChild(directoryRow(view, r));
  if (rows.length === 0) {
    dirStatus.textContent = DIR_VIEWS[view].empty;
  } else if (shown.length !== rows.length) {
    dirStatus.textContent = shown.length + " of " + rows.length;
  } else {
    dirStatus.textContent = String(rows.length);
  }
}

// DIR_SORTS are the orderings each view offers, first one being its default.
// A list of subjects, teams, or channels sorted one way answers one question,
// and sorting is what lets the same list answer "what is biggest", "what is
// alphabetical", and "what has nobody left on it". People are listed by name and
// in no other order, since a person is reached one at a time.
const DIR_SORTS = {
  people: [
    ["name", "Name", (a, b) => cmpText(a.name, b.name)],
  ],
  topics: [
    ["people", "Most people", (a, b) => b.people - a.people || cmpText(a.name, b.name)],
    ["name", "Name", (a, b) => cmpText(a.name, b.name)],
    ["thin", "Fewest people", (a, b) => a.people - b.people || cmpText(a.name, b.name)],
    ["stale", "Nobody active", (a, b) => (a.active || 0) - (b.active || 0) || cmpText(a.name, b.name)],
  ],
  teams: [
    ["people", "Most people", (a, b) => b.people - a.people || cmpText(a.name, b.name)],
    ["name", "Name", (a, b) => cmpText(a.name, b.name)],
  ],
  channels: [
    ["members", "Most members", (a, b) => b.members - a.members || cmpText(a.name, b.name)],
    ["name", "Name", (a, b) => cmpText(a.name, b.name)],
  ],
};

// DIR_COLUMNS are what each view exports, so a download is the table the reader
// is looking at rather than a dump of the whole index. The people view has no
// entry, so no roster of people leaves the page as a file, and no column names
// a person.
const DIR_COLUMNS = {
  topics: [
    ["Subject", (r) => r.name],
    ["People", (r) => r.people],
    ["Still active", (r) => r.active],
  ],
  teams: [
    ["Team", (r) => r.name],
    ["Org", (r) => r.org],
    ["People", (r) => (r.group ? "Not on record" : r.people)],
  ],
  channels: [
    ["Channel", (r) => r.name],
    ["Topic", (r) => r.topic],
    ["Members", (r) => r.members],
  ],
};

// cmpText orders two possibly-missing strings the way a reader expects.
function cmpText(a, b) {
  return String(a || "").toLowerCase().localeCompare(String(b || "").toLowerCase());
}

// fillSorts puts the orderings for a view in the dropdown, keeping the current
// choice when the reader switches back to a view that has it.
function fillSorts(view) {
  const sorts = DIR_SORTS[view] || [];
  if (!dirSort) return sorts;
  const keep = dirSort.value;
  dirSort.replaceChildren();
  for (const [key, label] of sorts) {
    const opt = document.createElement("option");
    opt.value = key;
    opt.textContent = label;
    dirSort.appendChild(opt);
  }
  if (sorts.some(([k]) => k === keep)) dirSort.value = keep;
  dirSort.hidden = sorts.length < 2;
  return sorts;
}

// fillExport keeps one export button in the controls, pointed at whatever the
// current view is showing right now, and none on a view with no columns.
function fillExport(view, rows) {
  if (!dirControls) return;
  const cols = DIR_COLUMNS[view];
  const existing = dirControls.querySelector(".dir-export");
  if (existing) existing.remove();
  if (!cols) return;
  const button = exportButton("Export CSV", () => {
    const shown = rows();
    downloadCSV(
      "whotoask-" + view + ".csv",
      cols.map(([h]) => h),
      shown.map((r) => cols.map(([, get]) => get(r))),
    );
  });
  button.classList.add("dir-export");
  dirControls.appendChild(button);
}

// rowText flattens a directory row for filtering.
function rowText(r) {
  return [r.name, r.email, r.title, r.team, r.topic, r.org]
    .filter(Boolean)
    .join(" ")
    .toLowerCase();
}

function directoryRow(view, r) {
  switch (view) {
    case "people":
      return dirPersonRow(r);
    case "channels":
      return dirChannelRow(r);
    case "teams":
      return dirTeamRow(r);
    default:
      return dirTopicRow(r);
  }
}

// dirPersonRow is one person in the roster. A directory is read by scanning
// hundreds of rows, not by studying one, so this is a dense row rather than a
// card: face, name, title, team, and org, and a copy that stays out of the way
// until the row is under the pointer.
function dirPersonRow(p) {
  const card = el("div", "card person-card dir-row");
  const head = el("div", "person-head");
  head.appendChild(personAvatar(p.name || p.id || ""));

  const who = el("div", "person-who");
  const name = el("div", "name");
  const toggle = el("button", "name-toggle", p.name || p.id);
  toggle.type = "button";
  toggle.title = "Show this person's record";
  toggle.addEventListener("click", () => openProfile(p.id));
  name.appendChild(toggle);
  who.appendChild(name);
  const sub = [p.title, p.team, p.org].filter(Boolean).join(" · ");
  if (sub) who.appendChild(el("div", "sub", sub));
  head.appendChild(who);

  const contact = el("div", "person-contact");
  if (p.email) contact.appendChild(el("span", "person-mail", p.email));
  // Everything on record about them, in one paste: for a ticket, a handover
  // note, or the message you are about to write asking for help.
  contact.appendChild(copyButton(() => [
    p.name || p.id,
    [p.title, p.team, p.org].filter(Boolean).join(" · "),
    p.email || "",
  ].filter(Boolean).join("\n"), "copy"));
  head.appendChild(contact);
  card.appendChild(head);
  return card;
}

function dirChannelRow(c) {
  const card = el("div", "card");
  const name = el("div", "name", channelLabel(c.name));
  name.appendChild(copyButton(channelLabel(c.name)));
  card.appendChild(name);
  if (c.topic) card.appendChild(el("div", "sub", c.topic));
  card.appendChild(el("div", "sub", c.members + " active " + (c.members === 1 ? "person" : "people")));
  return card;
}

// activate makes a whole card act as one button: click or Enter/Space anywhere
// on it fires the action, not just an inner label.
function activate(node, fn) {
  node.addEventListener("click", fn);
  node.addEventListener("keydown", (e) => {
    if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      fn();
    }
  });
}

function dirTeamRow(t) {
  const card = el("div", "card dir-clickable");
  card.setAttribute("role", "button");
  card.tabIndex = 0;
  card.title = "Show this team's people";
  card.appendChild(el("div", "name", t.name));
  // A CODEOWNERS group is declared as an owner with no membership on record,
  // so its size is unknown rather than zero.
  const size = t.group
    ? "CODEOWNERS group, members not on record"
    : t.people + (t.people === 1 ? " person" : " people");
  const sub = [t.org, size].filter(Boolean).join(" · ");
  if (sub) card.appendChild(el("div", "sub", sub));
  activate(card, () => {
    pendingTeamFacet = t.name;
    dirFilter.value = "";
    if (location.hash === "#/people") renderDirectory("people");
    else location.hash = "#/people";
  });
  return card;
}

function dirTopicRow(t) {
  const card = el("div", "card card-row dir-clickable");
  card.setAttribute("role", "button");
  card.tabIndex = 0;
  card.title = "Ask about this subject";
  card.appendChild(el("span", "name", t.name));
  const people = t.people + (t.people === 1 ? " person" : " people");
  // Nobody working on something several people know is the finding worth
  // seeing in a list, so it is said rather than left to arithmetic.
  const active = t.active === 0 ? "none active" : t.active + " active";
  card.appendChild(el("span", "count", people + " · " + active));
  activate(card, () => runAsk(t.name));
  return card;
}

dirFilter.addEventListener("input", () => {
  if (currentView !== "ask") renderDirectory(currentView);
});
if (dirSort) {
  dirSort.addEventListener("change", () => {
    if (currentView !== "ask") renderDirectory(currentView);
  });
}
facetTeam.addEventListener("change", () => renderDirectory("people"));
facetOrg.addEventListener("change", () => renderDirectory("people"));

// Recall opens straight to your recent conversations, no typing required. The
// topic box and the source and time controls are optional refinements.
function openRecall() {
  runRecall();
}

function scheduleRecall() {
  if (recallTimer) clearTimeout(recallTimer);
  recallTimer = setTimeout(runRecall, 300);
}

if (recallQuery) recallQuery.addEventListener("input", scheduleRecall);
if (recallSince) recallSince.addEventListener("change", applyRecallFilters);

// sentence capitalizes a server message and ends it with a period, so an API error reads as a
// sentence on the page.
function sentence(s) {
  const t = String(s || "").trim();
  if (!t) return t;
  return t.charAt(0).toUpperCase() + t.slice(1) + (/[.!?]$/.test(t) ? "" : ".");
}

// runRecall fetches the conversations you took part in, from your own record, which the
// server fixed when it started. With no topic it returns your most recent ones, and a topic
// narrows them. It then rebuilds the source filter and renders through applyRecallFilters.
async function runRecall() {
  const query = recallQuery.value.trim();
  recallStatus.textContent = "Looking\u2026";
  try {
    const res = await fetch("/api/recall?limit=25" +
      (query ? "&q=" + encodeURIComponent(query) : ""));
    const data = await res.json();
    if (!res.ok) {
      recallStatus.textContent = sentence(data.error) || "Recall is unavailable.";
      recallList.replaceChildren();
      if (recallSources) recallSources.replaceChildren();
      return;
    }
    recallData = data;
    buildRecallSources(data);
    applyRecallFilters();
  } catch (err) {
    recallStatus.textContent = "Recall is unavailable.";
  }
}

// buildRecallSources renders a checkbox per source present in the results so
// you can narrow to the tools you care about. One source needs no filter.
function buildRecallSources(data) {
  if (!recallSources) return;
  const eps = data.episodes || [];
  const sources = [...new Set(eps.map((e) => e.source).filter(Boolean))].sort();
  recallSources.replaceChildren();
  recallSourceFilter = null;
  if (recallSlabel) recallSlabel.hidden = sources.length < 2;
  if (sources.length < 2) return;
  for (const src of sources) {
    const meta = sourceMeta(src);
    const chip = el("label", "recall-src");
    chip.style.setProperty("--sc", meta.color);
    const box = document.createElement("input");
    box.type = "checkbox";
    box.checked = true;
    box.value = src;
    box.addEventListener("change", onRecallSourceToggle);
    chip.appendChild(box);
    chip.appendChild(el("span", "rc-dot"));
    chip.appendChild(el("span", null, meta.label));
    recallSources.appendChild(chip);
  }
}

function onRecallSourceToggle() {
  const boxes = recallSources.querySelectorAll("input[type=checkbox]");
  const on = new Set();
  let allOn = true;
  for (const b of boxes) {
    if (b.checked) on.add(b.value);
    else allOn = false;
  }
  recallSourceFilter = allOn ? null : on;
  applyRecallFilters();
}

// applyRecallFilters renders the fetched conversations narrowed by the source
// checkboxes and the time dropdown, without re-querying the server.
function applyRecallFilters() {
  if (!recallData) return;
  let eps = recallData.episodes || [];
  const total = eps.length;
  const days = parseInt(recallSince ? recallSince.value : "0", 10) || 0;
  if (days > 0) {
    const cutoff = Date.now() - days * 86400000;
    eps = eps.filter((e) => !e.when || new Date(e.when).getTime() >= cutoff);
  }
  if (recallSourceFilter) {
    eps = eps.filter((e) => recallSourceFilter.has(e.source));
  }
  if (recallCount) {
    recallCount.textContent = !total ? ""
      : eps.length === total ? total + (total === 1 ? " conversation" : " conversations")
      : eps.length + " of " + total;
  }
  recallScope.textContent = (recallData.scope && recallData.scope.note) || "";
  recallList.replaceChildren();
  if (!eps.length) {
    recallStatus.textContent = total
      ? "No conversations match these filters. Widen the date range or turn a source back on."
      : "Nothing found in the conversations you took part in. Recall only ever covers your own, so an empty result here usually means the sources you talk in are not indexed yet.";
    return;
  }
  recallStatus.textContent = "";
  // A whole session leaves too, not just one card at a time. This is the half
  // of the product for people in the trenches, and "how did we solve this last
  // time" is an answer that goes into a runbook or a reply to somebody else.
  if (recallCount && !recallCount.querySelector(".copy")) {
    recallCount.appendChild(exportButton("Export", () => {
      const rows = currentRecallEpisodes().map((e) => [
        e.when || "", sourceMeta(e.source).label, e.title || "",
        (e.participants || []).map((p) => p.name || p.email || p).join("; "),
        e.summary || "", e.permalink || "",
      ]);
      downloadCSV("whotoask-recall.csv",
        ["When", "Source", "Title", "Who", "Summary", "Link"], rows);
    }));
  }
  shownRecall = eps;
  for (const ep of eps) recallList.appendChild(recallCard(ep));
}

// shownRecall is what the recall view is displaying right now, so an export
// matches the filters on screen rather than dumping everything fetched.
let shownRecall = [];

// currentRecallEpisodes returns what is on screen.
function currentRecallEpisodes() { return shownRecall; }

// recallCard builds the card for one remembered conversation.
// SOURCE_META gives each tool a distinct color and label, so a glance tells you
// where a conversation happened.
const SOURCE_META = {
  github: { label: "GitHub", color: "#a371f7" },
  slack: { label: "Slack", color: "#e01e5a" },
  pagerduty: { label: "PagerDuty", color: "#06ac38" },
  jira: { label: "Jira", color: "#2684ff" },
  confluence: { label: "Confluence", color: "#1d7afc" },
  gitlab: { label: "GitLab", color: "#fc6d26" },
  teams: { label: "Teams", color: "#6264a7" },
  linear: { label: "Linear", color: "#5e6ad2" },
  notion: { label: "Notion", color: "#b9b9b9" },
  zendesk: { label: "Zendesk", color: "#17a289" },
};

// sourceMeta returns the color and label for a source, or a neutral default.
function sourceMeta(src) {
  return SOURCE_META[(src || "").toLowerCase()] || { label: src || "source", color: "var(--muted)" };
}

// recallCard draws one conversation, colored and labeled by its source, with a
// clear place, who was there, and a button back to it.
function recallCard(ep) {
  const meta = sourceMeta(ep.source);
  const card = el("div", "card recall-card");
  card.style.setProperty("--sc", meta.color);

  const head = el("div", "rc-head");
  const src = el("span", "rc-source");
  src.appendChild(el("span", "rc-dot"));
  src.appendChild(el("span", null, meta.label));
  head.appendChild(src);
  if (ep.when) {
    head.appendChild(el("span", "rc-date", new Date(ep.when).toLocaleDateString(
      undefined, { year: "numeric", month: "short", day: "numeric" })));
  }
  card.appendChild(head);

  if (ep.place) {
    const place = ep.kind === "thread" || ep.kind === "window" ? channelLabel(ep.place) : ep.place;
    card.appendChild(el("h3", "rc-title", place));
  }
  card.appendChild(recallPeopleLine(ep));

  // ep.matched carries the scorer's stems, and "bill retri" is tokenizer
  // underwear no reader should see. The card's title and participants already
  // say why this conversation surfaced.

  if (ep.solution) {
    const sol = el("div", "recall-solution");
    if (ep.solution.summary) sol.appendChild(el("p", "recall-summary", ep.solution.summary));
    for (const note of ep.solution.notes || []) {
      const line = el("p", "recall-note-line");
      line.appendChild(el("span", "recall-author", note.author + ": "));
      line.appendChild(document.createTextNode(note.text));
      sol.appendChild(line);
    }
    if (ep.solution.truncated) sol.appendChild(el("p", "recall-more", "The conversation ran longer."));
    card.appendChild(sol);
  }

  const foot = el("div", "rc-foot");
  if (ep.permalink) {
    head.appendChild(copyButton(ep.permalink, "copy link"));
  }
  if (ep.permalink) {
    const link = el("a", "rc-open");
    link.href = safeHref(ep.permalink);
    link.target = "_blank";
    link.rel = "noopener";
    link.appendChild(el("span", null, "Open in " + meta.label));
    link.appendChild(el("span", "rc-arrow", "\u2192"));
    foot.appendChild(link);
  }
  if (ep.link_may_have_expired) {
    foot.appendChild(el("span", "rc-stale", "link may be stale"));
  }
  if (foot.childNodes.length) card.appendChild(foot);

  return card;
}

// recallNames is everyone else in a conversation, in order.
function recallNames(ep) {
  return (ep.people || []).map((p) => p.name || p.email || p.id).filter(Boolean);
}

// recallPeople names who else was in a conversation. A busy channel thread has
// thirty participants, and printing all of them buries the conversation the
// card is about, so it names the first few and counts the rest. The full list
// is one click away rather than gone.
function recallPeople(ep) {
  const names = recallNames(ep);
  if (!names.length) return "On your own";
  if (names.length === 1) return "With " + names[0];
  if (names.length <= 4) {
    return "With " + names.slice(0, -1).join(", ") + " and " + names[names.length - 1];
  }
  return "With " + names.slice(0, 3).join(", ") + " and " + (names.length - 3) + " others";
}

// recallPeopleLine builds the participants line, with the rest revealed in
// place when there are more than the summary names.
function recallPeopleLine(ep) {
  const names = recallNames(ep);
  const line = el("div", "rc-people", recallPeople(ep));
  if (names.length <= 4) return line;
  const more = el("button", "rc-more", "show all " + names.length);
  more.type = "button";
  let open = false;
  more.addEventListener("click", () => {
    open = !open;
    line.firstChild.textContent = open
      ? "With " + names.slice(0, -1).join(", ") + " and " + names[names.length - 1]
      : recallPeople(ep);
    more.textContent = open ? "show fewer" : "show all " + names.length;
  });
  const wrap = el("div", "rc-people-wrap");
  const text = el("span", "", line.textContent);
  line.replaceChildren(text);
  wrap.appendChild(line);
  wrap.appendChild(more);
  return wrap;
}


// renderExposure draws where the organization is exposed: topics whose
// knowledge sits in too few people, and areas whose declared owner is not the
// one doing the work. Both come from /api/exposure, computed over the graph.
async function renderExposure() {
  expStatus.textContent = "Loading...";
  expRisk.replaceChildren();
  expDrift.replaceChildren();
  if (expRegions) expRegions.replaceChildren();
  let data;
  try {
    const res = await fetch("/api/exposure", { headers: { Accept: "application/json" } });
    if (!res.ok) throw new Error("HTTP " + res.status);
    data = await res.json();
  } catch (err) {
    expStatus.textContent = "Could not load exposure: " + err.message;
    return;
  }
  if (currentView !== "exposure") return;

  const places = data.places || [];
  const risk = data.risk || [];
  const drift = data.drift || [];
  const regions = data.regions || [];
  const spans = data.spans || [];
  const crit = risk.filter((r) => r.level === "critical").length;
  const elev = risk.filter((r) => r.level === "elevated").length;
  expStatus.textContent =
    (places.length ? places.length + " systems \u00b7 " : "") +
    risk.length + " topics scored";

  // The four numbers first, each a way into the section that explains it. A
  // reader who came to find out whether they have a problem should not have to
  // read three paragraphs to see the count.
  const cards = document.getElementById("exp-cards");
  if (cards) {
    cards.replaceChildren();
    const stat = (n, label, tone, target) => {
      const c = el("button", "exp-stat exp-stat-" + tone);
      c.type = "button";
      c.appendChild(el("span", "exp-stat-n", String(n)));
      c.appendChild(el("span", "exp-stat-l", label));
      c.addEventListener("click", () => {
        const to = document.getElementById(target);
        if (to) to.scrollIntoView({ behavior: "smooth", block: "start" });
      });
      return c;
    };
    // Places lead when there are any: a directory is checkable against the
    // repository the reader already has, and a topic is not.
    if (places.length) {
      const sole = places.filter((p) => (p.bus || 0) <= 1).length;
      // No place resting on one person is a good result, so it is not drawn
      // in the alarming color: a red zero reads as a broken counter.
      cards.appendChild(stat(sole,
        sole === 1 ? "system on one person" : "systems on one person",
        sole ? "crit" : "warn", "exp-sec-places"));
    }
    cards.appendChild(stat(crit, crit === 1 ? "critical subject" : "critical subjects",
      "crit", "exp-sec-risk"));
    cards.appendChild(stat(elev, "elevated", "elev", "exp-sec-risk"));
    cards.appendChild(stat(regions.length,
      regions.length === 1 ? "joined body of work" : "joined bodies of work",
      "warn", "exp-sec-regions"));
    cards.appendChild(stat(spans.length,
      spans.length === 1 ? "one-person connection" : "one-person connections",
      "warn", "exp-sec-spans"));
    cards.appendChild(stat(drift.length, "ownership drifted", "drift", "exp-sec-drift"));
  }

  // The places section hides entirely when no repository was indexed, rather
  // than showing an empty list: there is no finding to be missing.
  const expPlaces = document.getElementById("exp-places");
  const placeHead = document.getElementById("exp-sec-places");
  const placeNote = document.getElementById("exp-note-places");
  if (expPlaces) {
    expPlaces.replaceChildren();
    if (placeHead) placeHead.hidden = !places.length;
    if (placeNote) placeNote.hidden = !places.length;
    for (const p of places) expPlaces.appendChild(placeCard(p));
  }

  if (expRegions) {
    if (regions.length) {
      for (const r of regions) expRegions.appendChild(regionCard(r));
    } else {
      expRegions.appendChild(el("p", "exp-empty",
        "No joined work found. Index git, Jira, Confluence, or GitHub: those record which subjects one piece of work touched."));
    }
  }
  // The findings leave as a file by subject, which is how a planning
  // conversation takes them. No column names a person: who a finding rests on
  // is read on screen, one person at a time.
  if (expStatus && expStatus.parentElement && !expStatus.parentElement.querySelector(".exp-export")) {
    const b = exportButton("Export findings", () => {
      const out = [];
      for (const p of places) {
        out.push(["System", p.dir, (p.bus || 0) <= 1 ? "sole" : "", p.bus]);
      }
      for (const r of risk) {
        out.push(["Concentration", r.topic, r.level || "", r.busFactor]);
      }
      for (const s of (data.spans || [])) {
        out.push(["One-person connection", (s.topics || []).join(" + "), "", s.on_record]);
      }
      for (const r of (data.regions || [])) {
        out.push(["Joined work", (r.topics || []).join("; "), "", (r.topics || []).length]);
      }
      for (const d of drift) {
        out.push(["Ownership drift", d.topic, d.why || "", ""]);
      }
      downloadCSV("whotoask-findings.csv", ["Finding", "Subject", "Detail", "Count"], out);
    });
    b.classList.add("exp-export");
    expStatus.parentElement.appendChild(b);
  }
  if (expSpans) {
    const spans = data.spans || [];
    if (spans.length) {
      // The strongest finding gets drawn, not just listed. Two healthy areas
      // and a single dot between them says in one glance what the cards say
      // in three sentences, and it is the picture a reader carries out.
      expSpans.appendChild(crossingFigure(spans[0]));
      for (const sp of spans) expSpans.appendChild(spanCard(sp));
    } else {
      expSpans.appendChild(el("p", "exp-empty",
        "No one-person connections found. Index git, Jira, Confluence, or GitHub: those record which subjects one piece of work touched."));
    }
  }
  if (risk.length) {
    for (const r of risk) expRisk.appendChild(riskCard(r));
  } else {
    expRisk.appendChild(el("p", "exp-empty",
      "No subjects on record yet. Index a source that records who worked on what first."));
  }
  if (drift.length) {
    for (const d of drift) expDrift.appendChild(driftCard(d));
  } else {
    expDrift.appendChild(el("p", "exp-empty",
      "No ownership drift found. If that seems unlikely, nothing here declares ownership yet: "
      + "index a CODEOWNERS file to compare what is written down against who does the work."));
  }
  fillDeparturePeople();
  // A departure check is shareable the same way a query is: /?dep=Gavin+Hudson
  // opens the exposure view with that person already checked.
  const params = new URLSearchParams(location.search);
  const dep = params.get("dep");
  if (dep && expDepResult && !expDepResult.childElementCount) checkDeparture(dep);
  if (params.get("proof") && expProofOut && !expProofOut.childElementCount) sealFinding();
}

// fillDeparturePeople stocks the person picker from the directory, once, so a
// name can be chosen rather than remembered.
async function fillDeparturePeople() {
  if (!expDepPeople || expDepPeople.childElementCount) return;
  try {
    const dir = await directory();
    for (const p of (dir.people || []).slice(0, 500)) {
      const opt = document.createElement("option");
      opt.value = p.name || p.id;
      expDepPeople.appendChild(opt);
    }
  } catch (err) {
    // The picker is a convenience; typing a name still works without it.
  }
}

// checkDeparture asks what one person's departure would cost and draws it.
async function checkDeparture(who) {
  const person = (who || "").trim();
  if (!person) return;
  if (expDepInput) expDepInput.value = person;
  expDepResult.replaceChildren();
  expDepResult.appendChild(el("p", "exp-empty", "Checking..."));
  let imp;
  try {
    const res = await fetch("/api/departure?person=" + encodeURIComponent(person),
      { headers: { Accept: "application/json" } });
    if (!res.ok) throw new Error("HTTP " + res.status);
    imp = await res.json();
  } catch (err) {
    expDepResult.replaceChildren();
    expDepResult.appendChild(el("p", "exp-empty", "Could not check that person: " + err.message));
    return;
  }
  expDepResult.replaceChildren();
  const candidates = imp.candidates || [];
  if (!imp.person && candidates.length) {
    // A name several people have in common is handed back rather than settled by
    // picking one, because the answer is about a particular person.
    expDepResult.appendChild(el("p", "exp-empty",
      person + " matches " + candidates.length + " people. Pick one:"));
    for (const c of candidates) {
      const pick = el("button", "exp-name exp-name-btn", c.name + " (" + c.id + ")");
      pick.type = "button";
      pick.addEventListener("click", () => checkDeparture(c.id));
      expDepResult.appendChild(pick);
    }
    return;
  }
  if (!imp.person) {
    expDepResult.appendChild(el("p", "exp-empty", "Nobody in the graph matches " + person + "."));
    return;
  }
  const sole = imp.sole || [];
  const top = imp.top || [];
  const name = imp.name || imp.person;
  const card = el("div", "exp-card " + (sole.length ? "exp-critical" : top.length ? "exp-elevated" : "exp-ok"));
  const head = el("div", "exp-card-head");
  head.appendChild(el("span", "exp-topic", "If " + name + " is out"));
  if (!sole.length && !top.length) {
    card.appendChild(head);
    card.appendChild(el("p", "exp-also", name + " is not the lead on record for any subject."));
    expDepResult.appendChild(card);
    return;
  }
  // What leaves with somebody is the one finding here that gets written down
  // somewhere else: a handover note, a succession conversation, a backfill
  // request. It copies as prose rather than as a list of topic names, because
  // that is what the person reading it three weeks later needs.
  head.appendChild(copyButton(() => {
    const lines = ["If " + name + " is out"];
    if (sole.length) {
      lines.push(name + " is the only active person on record for: " + sole.join(", ") + ".");
    }
    if (top.length) {
      lines.push(name + " is the lead on record for these, and others are also on record for "
        + "them: " + top.join(", ") + ".");
    }
    lines.push(NOT_FOR);
    return lines.join("\n\n");
  }, "copy handover"));
  card.appendChild(head);
  if (sole.length) {
    card.appendChild(el("p", "exp-also", "Only active person on record"));
    chips(card, sole);
  }
  if (top.length) {
    card.appendChild(el("p", "exp-also", "Lead on record, others also on record"));
    chips(card, top);
  }
  expDepResult.appendChild(card);
}

// placeCard draws one directory and how many people cover most of its work. Its holders are
// named only when they are everyone who worked there, by name, since a list cut by strength
// would choose who is shown. A directory that rests on one person names that person, the way a
// subject names its lead on record.
function placeCard(p) {
  const holders = p.holders || [];
  const sole = (p.bus || 0) <= 1;
  const whole = holders.length > 0 && holders.length >= (p.people || 0);
  const cover = sole ? "rests on one person" : p.bus + " of " + p.people + " cover most of it";
  const card = el("div", "exp-card " + (sole ? "exp-critical" : "exp-elevated"));
  const head = el("div", "exp-card-head");
  head.appendChild(el("span", "exp-topic", p.dir));
  head.appendChild(el("span", "exp-bus", cover));
  head.appendChild(copyButton(() => p.dir + ": " + cover));
  card.appendChild(head);
  if (sole && holders.length) {
    const rests = el("p", "exp-also");
    rests.appendChild(el("span", "exp-dim", "rests on "));
    rests.appendChild(personLink(holders[0].name, holders[0].id));
    card.appendChild(rests);
  }
  if (whole) {
    const line = el("p", "exp-also");
    line.appendChild(el("span", "exp-dim", "on record "));
    [...holders].sort((a, b) => cmpText(a.name, b.name)).forEach((h, i) => {
      if (i) line.appendChild(document.createTextNode(", "));
      line.appendChild(personLink(h.name, h.id));
    });
    card.appendChild(line);
  } else if (p.people) {
    card.appendChild(el("p", "exp-also",
      p.people + (p.people === 1 ? " person" : " people") + " on record"));
  }
  return card;
}

// regionCard draws one joined body of work: subjects worked on together that all have the same
// lead on record. The subjects lead the card and the lead follows on a line of their own, as a
// way to that person's own record. The copy carries the subjects alone.
function regionCard(r) {
  const topics = r.topics || [];
  const card = el("div", "exp-card exp-critical");
  const head = el("div", "exp-card-head");
  head.appendChild(el("span", "exp-topic", topics.join(", ")));
  head.appendChild(el("span", "exp-bus", topics.length + " joined subjects"));
  head.appendChild(copyButton(() =>
    "These " + topics.length + " subjects are worked on together, and one person is the lead"
      + " on record for all of them: " + topics.join(", ")));
  card.appendChild(head);
  const line = el("p", "exp-also");
  line.appendChild(el("span", "exp-dim", "lead on record for each "));
  line.appendChild(personLink(r.lead, r.leadId));
  card.appendChild(line);
  return card;
}

// crossingFigure draws one sole-person connection: each area healthy on its
// own, the only line between them running through one person. Drawn from the
// live finding, so the names are whatever the graph actually says.
function crossingFigure(sp) {
  const topics = sp.topics || [];
  const a = topics[0] || "";
  const b = topics[topics.length - 1] || "";
  const fig = el("figure", "crossfig");
  const half = Math.max(1, Math.floor((sp.on_record || 2) / 2));
  const dots = (cx) => {
    let out = "";
    const spots = [[-26, -14], [12, -22], [-10, 18], [26, 10]];
    for (let i = 0; i < Math.min(4, half); i++) {
      out += '<circle cx="' + (cx + spots[i][0]) + '" cy="' + (72 + spots[i][1]) + '" r="5"/>';
    }
    return out;
  };
  fig.innerHTML =
    '<svg viewBox="0 0 560 148" role="img" aria-label="' + escapeAttr(sp.person) +
    ' is the only person on record connecting ' + escapeAttr(a) + ' and ' + escapeAttr(b) + '">' +
    '<g class="cf-area"><ellipse cx="112" cy="72" rx="88" ry="50"/>' + dots(112) +
    '<text x="112" y="140">' + escapeHTML(shorten(a)) + '</text></g>' +
    '<g class="cf-area"><ellipse cx="448" cy="72" rx="88" ry="50"/>' + dots(448) +
    '<text x="448" y="140">' + escapeHTML(shorten(b)) + '</text></g>' +
    '<path class="cf-link" d="M200 72 L360 72"/>' +
    '<circle class="cf-one" cx="280" cy="72" r="9"/>' +
    '<text class="cf-lab" x="280" y="50">' + escapeHTML(sp.person) + '</text>' +
    "</svg>";
  const cap = el("figcaption", null,
    (sp.on_record || 0) + " people are on record for these areas. Only " + sp.person
      + " is on record across both.");
  fig.appendChild(cap);
  return fig;
}

// shorten keeps an area name readable inside the figure.
function shorten(t) {
  return t.length > 22 ? t.slice(0, 21) + "\u2026" : t;
}

function escapeHTML(s) {
  return String(s).replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);
}
function escapeAttr(s) { return escapeHTML(s); }

// spanCard draws one connection between subjects that rests on a single person. The count of
// people on record for the subjects sits beside the subjects, since it is what makes the
// finding surprising, and the one person follows on a line of their own.
function spanCard(sp) {
  const card = el("div", "exp-card exp-critical");
  const head = el("div", "exp-card-head");
  const topics = sp.topics || [];
  head.appendChild(el("span", "exp-topic", topics.join(" + ")));
  head.appendChild(el("span", "exp-bus", (sp.on_record || 0) + " on record for them"));
  head.appendChild(copyButton(() =>
    "Only one person is on record across " + topics.join(" and ") + ", though "
      + (sp.on_record || 0) + " people are on record for those subjects individually"));
  card.appendChild(head);
  const line = el("p", "exp-also");
  line.title = "Counted from focused changes. A sweeping refactor touching "
    + "hundreds of areas at once is not evidence anyone understands how they connect.";
  line.appendChild(el("span", "exp-dim", "only "));
  line.appendChild(personLink(sp.person, sp.personId));
  line.appendChild(el("span", "exp-dim", " has worked across them"));
  card.appendChild(line);
  return card;
}

// riskCard draws one subject and the people on record for it, by name. The
// subject's own numbers sit in the head. No number stands beside a name.
function riskCard(r) {
  const people = r.people || [];
  const declared = r.declared || [];
  const named = (r.active || 0) + (r.closed || 0);
  const card = el("div", "exp-card exp-" + (r.level || "ok"));
  const head = el("div", "exp-card-head");
  head.appendChild(el("span", "exp-topic", r.topic));
  head.appendChild(el("span", "exp-level", r.level || "ok"));
  head.appendChild(el("span", "exp-bus", "bus factor " + r.busFactor));
  head.appendChild(copyButton(() => r.topic + ": bus factor " + r.busFactor));
  card.appendChild(head);
  if (r.includes && r.includes.length) {
    card.appendChild(el("p", "exp-also", "also called " + r.includes.join(", ")));
  }
  addRelated(card, r.topic);
  const rows = people.slice();
  if (r.lead && !rows.some((e) => e.id === r.leadId)) {
    rows.unshift({ id: r.leadId, name: r.lead });
  }
  for (const e of rows) {
    const row = el("div", "exp-expert");
    const name = el("button", "exp-name exp-name-btn", e.name);
    name.type = "button";
    name.title = "See what leaves with " + e.name;
    name.addEventListener("click", () => checkDeparture(e.id || e.name));
    row.appendChild(name);
    if (r.leadId && e.id === r.leadId) row.appendChild(el("span", "sub", "lead on record"));
    card.appendChild(row);
  }
  if (!people.length && !declared.length && named > 0) {
    card.appendChild(el("p", "exp-also", named + " people on record"));
  }
  if (declared.length) {
    card.appendChild(el("p", "exp-also",
      "declared by a source of record: " + declared.map((e) => e.name).join(", ")));
  }
  return card;
}

// driftCard draws one subject whose record names someone other than the
// declared owner.
function driftCard(d) {
  const card = el("div", "exp-card exp-drift-card");
  const head = el("div", "exp-card-head");
  head.appendChild(el("span", "exp-topic", d.topic));
  head.appendChild(copyButton(() =>
    "The work on record for " + d.topic + " is not by its declared owner"));
  card.appendChild(head);
  const row = el("div", "exp-expert");
  row.appendChild(el("span", "exp-dim", "declared"));
  const declared = el("span", "exp-declared");
  (d.declared || []).forEach((name, i) => {
    if (i) declared.appendChild(document.createTextNode(", "));
    declared.appendChild(personLink(name, (d.declaredIds || [])[i]));
  });
  row.appendChild(declared);
  row.appendChild(el("span", "exp-dim", "on record"));
  const actual = el("span", "exp-actual");
  actual.appendChild(personLink(d.actual, d.actualId));
  row.appendChild(actual);
  card.appendChild(row);
  return card;
}


// addRelated hangs the topics that share this one's people on record under its
// card, so a subject and its specialties read as one body of record rather than
// as unrelated rows that happen to sit near each other.
async function addRelated(card, topic) {
  try {
    const res = await fetch("/api/related?topic=" + encodeURIComponent(topic) + "&limit=4",
      { headers: { Accept: "application/json" } });
    if (!res.ok) return;
    const data = await res.json();
    const rel = (data.related || []).filter((r) => r.topic !== topic);
    if (!rel.length) return;
    const line = el("p", "exp-also");
    line.appendChild(el("span", "exp-dim", "shares people on record with "));
    rel.forEach((r, i) => {
      if (i) line.appendChild(el("span", "exp-dim", ", "));
      const t = el("span", "exp-rel", r.topic);
      t.title = Math.round(r.overlap * 100) + "% of the people on record for " + topic
        + " are also on record for " + r.topic +
        (r.narrower ? ", and it is the narrower of the two" : "");
      line.appendChild(t);
    });
    card.appendChild(line);
  } catch (err) {
    // Related topics are extra context; a card without them is still complete.
  }
}

// sealFinding asks the server to sign the current finding and shows the
// manifest that came back, plus the command that checks it without trusting
// this page.
async function sealFinding() {
  expProofOut.replaceChildren();
  expProofOut.appendChild(el("p", "exp-empty", "Signing..."));
  let manifest;
  try {
    const res = await fetch("/api/attest", { headers: { Accept: "application/json" } });
    if (!res.ok) throw new Error("HTTP " + res.status);
    manifest = await res.json();
  } catch (err) {
    expProofOut.replaceChildren();
    expProofOut.appendChild(el("p", "exp-empty", "Could not seal the finding: " + err.message));
    return;
  }
  const claim = manifest.claim || {};
  const files = manifest.files || [];
  const report = files[0] || {};

  const card = el("div", "exp-card exp-ok");
  const head = el("div", "exp-card-head");
  head.appendChild(el("span", "exp-topic", claim.type || "whotoask.knowledge-risk/1"));
  head.appendChild(el("span", "exp-level", "signed"));
  head.appendChild(el("span", "exp-bus", manifest.format || ""));
  card.appendChild(head);

  const rows = [
    ["signing key", manifest.key_id || ""],
    ["files sealed", String(files.length)],
    ["report sha256", report.sha256 || ""],
    ["sealed at", manifest.created_at || ""],
  ];
  for (const [k, v] of rows) {
    if (!v) continue;
    const row = el("div", "exp-expert");
    row.appendChild(el("span", "exp-dim", k));
    row.appendChild(el("span", "exp-mono", v));
    card.appendChild(row);
  }
  expProofOut.replaceChildren(card);

  const dl = el("a", "exp-dl", "Download the sealed finding");
  dl.href = "/api/attest?download=1";
  dl.setAttribute("download", "whotoask-finding.zip");
  expProofOut.appendChild(dl);
  const how = el("p", "exp-also",
    "Verify it anywhere, offline: unzip whotoask-finding.zip, then whotoask verify finding");
  expProofOut.appendChild(how);
}


// recordedRuns loads the transcripts of commands this demo cannot run itself,
// fetched once. A run that needs a model is recorded rather than faked, so what
// is on screen is what the command actually printed somewhere.
let recordedCache = null;
async function recordedRuns() {
  if (recordedCache) return recordedCache;
  const res = await fetch("/static/recorded.json", { headers: { Accept: "application/json" } });
  if (!res.ok) throw new Error("HTTP " + res.status);
  recordedCache = await res.json();
  return recordedCache;
}

// renderCLI prints one command's real terminal output. The tabs are built once
// and the selected one is fetched fresh, so what appears is what the command
// prints right now against this index.
async function renderCLI(cmd) {
  cliCurrent = cmd;
  if (!cliTabs.childElementCount) {
    for (const c of CLI_COMMANDS) {
      const b = el("button", "cli-tab" + (c.recorded ? " cli-tab-rec" : ""), c.label);
      b.type = "button";
      if (c.recorded) b.title = "Recorded: this run needed a model, which the demo does not run";
      b.dataset.cmd = c.cmd;
      b.addEventListener("click", () => renderCLI(c.cmd));
      cliTabs.appendChild(b);
    }
  }
  for (const b of cliTabs.children) {
    b.classList.toggle("active", b.dataset.cmd === cmd);
  }
  cliStatus.textContent = "Running...";
  cliOut.textContent = "";
  cliNote.textContent = "";
  cliNote.hidden = true;
  const spec = CLI_COMMANDS.find((c) => c.cmd === cmd) || {};
  if (spec.recorded) {
    try {
      const rec = await recordedRuns();
      const run = rec[cmd];
      if (!run) throw new Error("not recorded");
      if (cliCurrent !== cmd) return;
      cliOut.textContent = run.text;
      cliNote.textContent = run.note;
      cliNote.hidden = false;
      cliStatus.textContent = "recorded, not live";
    } catch (err) {
      cliStatus.textContent = "Could not load that: " + err.message;
    }
    return;
  }
  try {
    const res = await fetch("/api/cli?cmd=" + encodeURIComponent(cmd), {
      headers: { Accept: "text/plain" },
    });
    if (!res.ok) throw new Error("HTTP " + res.status);
    const text = await res.text();
    if (cliCurrent !== cmd) return;
    const label = (CLI_COMMANDS.find((c) => c.cmd === cmd) || {}).label || cmd;
    cliOut.textContent = "$ " + label + "\n\n" + text;
    cliStatus.textContent = "";
  } catch (err) {
    cliStatus.textContent = "Could not run that: " + err.message;
  }
}

if (expProofGo) {
  expProofGo.addEventListener("click", sealFinding);
}
if (expDepGo) {
  expDepGo.addEventListener("click", () => checkDeparture(expDepInput.value));
}
if (expDepInput) {
  expDepInput.addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      checkDeparture(expDepInput.value);
    }
  });
}

window.addEventListener("hashchange", () => showView(viewFromHash()));

// A shared link carries the question and person in the URL; run them on load.
const linked = new URLSearchParams(location.search);
if (linked.get("q")) {
  qInput.value = linked.get("q");
  ask();
}
if (linked.get("person")) {
  openProfile(linked.get("person"));
}
// A fresh landing runs the example question by itself. The placeholder used to
// sit in an empty box waiting for a click, and a visitor reads that as a
// mock-up rather than a working instance: the first thing the page should do
// is what the page is for.
if (!linked.get("q") && !linked.get("person") && viewFromHash() === "ask") {
  qInput.value = qInput.placeholder;
  ask();
}
showView(viewFromHash());
// Examples come from the index, so they run once the directory helpers below
// exist: called any earlier they hit the uninitialized cache and fall back.
showExamples();
fillNavCounts();
loadModes();

// The mobile menu: one solid button, one solid sheet. The sidebar's nav is the
// sheet; the button toggles it, and choosing anything closes it.
(function () {
  var btn = document.getElementById("side-menu-btn");
  var nav = document.getElementById("side-nav");
  if (!btn || !nav) return;
  function setOpen(open) {
    document.body.classList.toggle("menu-open", open);
    btn.setAttribute("aria-expanded", open ? "true" : "false");
  }
  btn.addEventListener("click", function () {
    setOpen(!document.body.classList.contains("menu-open"));
  });
  nav.addEventListener("click", function (ev) {
    if (ev.target.closest("a, button")) setOpen(false);
  });
  document.addEventListener("keydown", function (ev) {
    if (ev.key === "Escape" && document.body.classList.contains("menu-open")) setOpen(false);
  });
})();
