# Privacy and encryption

WhoToAsk treats the people graph it builds as sensitive by construction. It runs on
your machine, keeps the index on your disk, can encrypt that index at rest, and
controls exactly what any AI model is allowed to see. This page collects those
guarantees in one place.

## Where your data lives

- The index lives at `~/.whotoask/index.json`, on your machine, created readable only
  by you (mode `0600`). It is never uploaded. Stated plainly, it holds: each person's
  name, email, title, team, org, manager, and linked identities, a Slack direct message link
  for anyone read from the Slack API and a Microsoft Teams chat link for anyone
  read from Teams, which holds your tenant id and their sign-in name, their topic
  weights, an alias
  table joining one person's identifiers across sources, channel names and topics with
  member lists, the numbers `--embed` adds when you ask for it, and an inverted search index of stemmed word terms keyed to people and
  channels. A stemmed term index is not message text, but it still says who used
  which words where, and you should treat the file with the same care as the
  conversations it was built from. Message bodies themselves are not kept.
- Microsoft Teams is read as the person who signed in, through an app
  registration your own organization made. WhoToAsk reads the standard channels
  of the teams that person belongs to, and private and shared channels only when
  asked. It never reads one to one chats, group chats, meeting chats, files, or
  who belongs to a team. The sign-in is a refresh token kept in the OS keychain
  and nowhere else. To take the access away, remove the WhoToAsk app at
  https://myapps.microsoft.com or have an admin delete the registration.
- Past conversations live beside it at `~/.whotoask/episodes.json`, same permissions,
  written only when you index with `--episodes`. The Mac app always does for Slack,
  from the first Index Now on. A conversation record holds who
  took part, where and when, a link back to it, and words from it so that you can
  search for it, with the title of the issue, pull request, or incident as written.
  It doesn't hold the full messages. Who spoke
  with whom is information the index alone does not hold, so this is a real
  addition: index without `--episodes` and none of it is written. `whotoask archive
  prune` deletes what is already there.
- What changed between index runs lives at `~/.whotoask/changes.json`, same
  permissions: the names of people, teams, and channels that joined or left in
  each of the last 100 runs that changed anything. A first index logs nothing,
  since everyone would read as joined. It is encrypted with the same key as the
  index.
- The words of a conversation are kept only when you pass `--archive` (see
  [the archive](#the-archive) below). Without it, WhoToAsk stores a pointer and
  nothing more.
- Which record is yours lives at `~/.whotoask/self.json`, same permissions, sealed
  with the same key as the index. Three sources tie your record, and only from the
  token you already gave them: GitHub (`/user`), Jira (`/myself`), and Confluence
  (`/user/current`). Each is asked once per index run of that source, after the
  read, and the answer is matched against the index on your machine. Slack is
  never asked who you are. Microsoft Teams is never asked who you are. PagerDuty is not asked either, because its current-user
  call works only with a user-level key, and setup asks for an account-level one. A
  token whose holder is not in the index ties nothing, and two tokens naming two
  different people tie nothing and say so. When no token names you, the app or
  `whotoask me pick` lets you pick your record by hand once, and only a reset
  changes the pick. The file
  holds the person each source named and when, and nothing else. It is a view of
  your own machine and gives nobody else a view of anything. Recall answers only
  for this record, on the command line, the MCP tool, the web page, and the app,
  and takes no name on any of them.
- The subjects you mark out of date in the app live at `~/.whotoask/stale.json`,
  same permissions, sealed with the same key as the index. A mark holds a subject's
  name and when you set it, and never a person. Only that subject's own page reads
  it. No answer, ranking, count, command, or export does, and it never leaves your
  Mac.
- Your pins, saved asks, and pages from the app live at `~/.whotoask/saved.json`,
  same permissions, sealed with the same key as the index. They hold subject and
  channel names and questions only, never a person. A question that names a person
  cannot be saved or put on a page.
- The questions you ask in the app live at `~/.whotoask/history.json`, each with
  when, unless History is off. Same permissions, sealed with the same key as the
  index. A question that holds a person's name is not kept. A first name of one or
  two letters on its own is not recognized. Past questions never show in
  the owl, and Clear History deletes them all.
- No answer, ranking, count, command, or export reads either file. Clear Index and
  `whotoask wipe` delete both, and `whotoask forget` removes every pin, saved ask,
  page item, and kept question that names the person it forgets.
- The hosts each source contacted live at `~/.whotoask/hosts.json`, same permissions,
  sealed with the same key as the index. For each of the last 30 runs of each source it
  keeps the source's name, when the run started, and the name of each host the run sent
  a request to, once per run, marked failed when no request to that host got an answer.
  It never holds a path, a query, a port, a token, which repositories or projects a run
  read, or anything a host sent back. Every index and refresh writes it, from the
  command line, a schedule, or the app, and so do the connect wizard's credential check
  and first index, and signing in to Microsoft Teams. The Microsoft sign-in page opens
  in your browser. What the browser contacts is not in this log. A run that reads only
  local files contacts nothing and writes nothing. It does not cover a model provider
  `ask` may reach under the redacted or open policy, the Slack bot, `serve`'s check for
  a local model, or `assess`, which writes nothing to the data directory but the
  signing key it makes the first time. In the app every request goes through an index, a refresh, or the Microsoft Teams sign-in, so
  the log is complete there. `whotoask status` and the app's Sources and data page
  show it.
- Credentials are read from the OS keychain, when `whotoask connect` saved them
  there, or from the environment, never from a flag, and nothing is logged. The
  keychain keeps a token out of your shell profile and history; an environment
  variable still wins when it is set.
- Indexing talks only to the sources you name, with your own tokens. With no AI
  model configured, `ask` makes no network requests at all, and neither does
  `index` reading a local file such as an org chart CSV or a Slack export. A
  test in the suite proves both by refusing every request the process tries to
  make.
- Credentials pasted into messages, tickets, pages, and commits are scrubbed at
  ingest. Keys, tokens, passwords, and private key blocks in the forms people paste
  them are replaced with `[redacted]` before anything reaches the index, the search
  terms, or retained conversation notes, titles included. A password written as an
  ordinary word with nothing to mark it cannot be told from one. The first run
  after an update also takes out what an earlier version stored, and reads each
  source in full once, since a password already split from its label looks like any
  other word. Until that run, the app and every command that answers a question
  leave out what it would take out.
- `whotoask schedule --install` writes a launchd agent and a log at
  `~/Library/Logs/whotoask-refresh.log`. The log names people who joined or left.
  `forget` and `wipe` do not reach it, so delete it by hand.

## The archive

`whotoask index --source slack --archive` or `whotoask index --source teams --archive`
keeps the words of each conversation it records, so `whotoask recall --how` can still
show how something was solved after the messages are gone from Slack or Microsoft
Teams. That means the archive holds
your coworkers' messages on your disk: the text of every thread and run of
channel conversation the token could read in the indexed window, with each
message's author and time, up to `--max-archive-messages` (default 50) per
conversation. Credentials in the text are scrubbed to `[redacted]` first, and
nothing else is filtered.

Because it holds readable text, the archive refuses to run without an
encryption key (see below) and is written into `episodes.json` sealed with that
key. It is off unless you ask for it:

- To stop keeping words, index without `--archive`. Nothing new is kept.
- To delete what is already kept, `whotoask archive prune --content-only` drops
  the words and keeps the links, and `whotoask archive prune --older-than-days N`
  forgets old conversations entirely. `whotoask archive status` shows what is
  kept and how far back.
- To forbid it for everyone on a machine, put `"archive": "deny"` and
  `"locked": true` in `/etc/whotoask/policy.json`. Flags cannot override it, and
  without the lock a user can point `WHOTOASK_POLICY_FILE` at another file.

## Purging a person

`whotoask forget <email or name>` removes one person from everything WhoToAsk
stores: their records under every identity they were known by, the alias
entries joining those identities, their entries in channel member lists, their
retained conversation notes, any conversation where they were the only
participant, their name and email in the change history, every feedback vote
cast on them, and the tie to them in `self.json` if they were your own record. A
conversation with other participants keeps its pointer and loses its searchable
words. A manager column that gives their full name is cleared, now and on later
reads. The app's Remove Me from This Index button runs the same purge on your own
record.

Every identifier the person was known by also goes on an exclusion list,
`excluded.json` in the data directory, so re-indexing a source that still holds
them leaves them out. Every index drops their records before anything is built
from them and strips them from channel member lists and org relations. It also
purges anyone a later identity join ties to one of their identifiers, so a new
address joined to an old one does not bring them back. The list stores an
HMAC-SHA256 of each identifier and of their full name under a random salt made for
this install, never either one as written. It is sealed with the same key as the
index. The app's Clear Index keeps it, and `wipe` and the app's Reset delete it.
`whotoask forget --allow <identifier>` takes one person back off the list, and the next index brings them back if a source still holds them.
`whotoask forget --excluded` prints how many people are listed, never who.

Three caveats bear repeating. First, a vote cast on somebody else keeps the
question and comment typed with it, which can name the person, so delete
`feedback.json` to drop every recorded question. Second, what other people wrote
stays and can still name the person, such as a channel's topic, a conversation's
title, or a word a coworker used. Third, the salt sits
in the same file as the hashes. Anyone holding the file, and the key when it is
sealed, can hash a guessed address and see whether that person was forgotten.
The list cannot be read off as names, but it can confirm a suspicion.

## Deleting everything

`whotoask wipe` removes every file WhoToAsk writes under the data directory and
every credential it saved in the OS keychain, after you type `wipe` to confirm.
It leaves files it did not write, and it names any credential still set in your
environment and any scheduled refresh, since those are out of its reach.
Removing the app does not remove this folder. Run `whotoask wipe` or the app's
Reset first, or delete the folder by hand.

## Encrypt the index at rest

File permissions alone do not protect the index from a stolen disk, a stray backup,
or another process running as you. Configure a key and WhoToAsk encrypts the index on
every write and decrypts it on every read.

Two ways to supply the key:

    # a base64 32-byte key, best for automation and servers
    export WHOTOASK_INDEX_KEY=$(whotoask vault keygen | sed 's/^export [^=]*=//')

    # or a passphrase, prompted if unset when you run on a terminal
    export WHOTOASK_INDEX_PASSPHRASE='a long passphrase'

With a key set, `whotoask index` writes an encrypted file and every read decrypts it.
The contents are sealed with AES-256-GCM, which authenticates the data so tampering
is detected. A passphrase is stretched into a key with Argon2id and a per-file salt.

Manage it with the `vault` command:

    whotoask vault keygen     # print a fresh export line to save
    whotoask vault status     # is a key configured, is the index encrypted
    whotoask vault encrypt    # encrypt an existing plain index in place
    whotoask vault decrypt    # rewrite it back to plain JSON

Three things to know:

- Reading an encrypted index without the key fails cleanly. Nothing is exposed. On a
  terminal WhoToAsk prompts for the passphrase; in a script it points at the key
  variables and stops.
- The key is the only way back in. Losing it makes an encrypted index unrecoverable,
  so store it as carefully as any other secret and keep a backup.
- The vault covers the index, its per-source sidecar, the conversations,
  `feedback.json` (your queries and votes), `facts.json`, `changes.json`, `refresh.json`
  (the flags each source was indexed with), `index.state.json` (per-source re-index
  timestamps and scope names), `excluded.json` (the hashed exclusion list),
  `self.json` (which record is yours), `stale.json` (the subjects you marked out
  of date), `saved.json` (your pins, saved asks, and pages), `history.json` (the
  questions you asked in the app), and `hosts.json` (the hosts each source contacted).
  `sample.json` holds only the time a sample company was loaded, and `attest.key`
  holds only a signing seed, so both stay plain.

## Control what a model sees

Answers are computed locally by default. When you opt into an AI model, an egress
policy governs exactly what leaves the machine. The default is strict, and an
administrator can pin the policy in a file that user flags and environment variables
cannot loosen.

| Mode       | What leaves the machine                                                        |
| ---------- | ------------------------------------------------------------------------------ |
| `strict`   | Nothing. Only the keyword engine and a local model are allowed.                |
| `redacted` | The question as you typed it and anonymized numbered candidates: title, team, and the words of your question they matched. Never emails, channel names, or message text, and people in the index named in a title or team name are replaced with `[name]`. WhoToAsk re-maps the numbers to real people locally. |
| `open`     | Full candidate detail, for teams that accept it and choose their own model.    |

Local models through Ollama need no opt-in, since they run on hardware you control.
Cloud models (Claude, Gemini, OpenAI) run only when you turn them on and only to
their known hosts.

## What findings are for

WhoToAsk reads the record your team's tools keep. For a question, it lists the
people and channels whose record matches, best match first. For a subject, it
shows how many people are on record and who they are, by name. Both describe the
record, not the person. A weak or missing match is not evidence about anyone, because work done
in meetings, in pairing, or in tools WhoToAsk does not read leaves no record.
Do not use WhoToAsk to judge anyone: not in performance reviews, pay,
discipline, or layoffs. A subject with one person on record is a sign the team
needs a second person on it.
