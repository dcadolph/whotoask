# Reference

Every command, flag, source, and environment variable. For a guided
walkthrough, start with [GETTING_STARTED.md](GETTING_STARTED.md) instead.

## Global flags

Every command takes these. `--json`, `--human`, and `--pretty` steer commands that
print a result. `version`, `vault keygen`, `schedule --status`, and
`forget --excluded` always print plain text, and `archive status` always prints JSON.

| Flag         | Default     | What it does                                        |
| ------------ | ----------- | --------------------------------------------------- |
| `--data-dir` | `~/.whotoask` | Directory holding the index and feedback files.&nbsp;&nbsp;&nbsp; |
| `--policy`   | `strict`    | Egress policy: `strict`, `redacted`, or `open`.     |
| `--pretty`   | off         | Indent JSON output.                                 |
| `--human`    | off         | Force human-readable output, even when piped.       |
| `--json`     | off         | Force JSON output, even at a terminal.              |

Without `--human` or `--json`, output is human-readable at a terminal and JSON
when piped or redirected, so a person reads a clean answer and a script gets the
same machine format as before. Color is off when `NO_COLOR` is set or `TERM` is
`dumb`.

## Sources

Each source is one connector against a single interface; all of them merge
into one index with `--merge`. People join across sources by email, or by an
[alias file](#identity-aliases) when a source only knows a handle.

| Source       | Reads                                        | Credentials                  | Dated  |
| ------------ | -------------------------------------------- | ---------------------------- | ------ |
| `org-csv`    | Org chart CSV: names, titles, teams, topics  | none                         | no     |
| `matters`    | Time-entry or matter CSV from a billing or practice system | none                         | no     |
| `codeowners` | CODEOWNERS paths per owner                   | none                         | no     |
| `git`        | Commit authors per changed path              | none                         | yes    |
| `slack`      | Users, channels, message history             | `WHOTOASK_SLACK_TOKEN`         | yes    |
| `teams`      | Microsoft Teams channels, message history, and the people who posted | `WHOTOASK_TEAMS_*` (a sign-in) | yes    |
| `github`     | Repos, contributors, PRs, issues, CODEOWNERS | `WHOTOASK_GITHUB_TOKEN`        | yes    |
| `jira`       | Issue assignees and reporters                | `WHOTOASK_JIRA_*`              | yes    |
| `confluence` | Page creators and editors                    | `WHOTOASK_CONFLUENCE_*`        | yes    |
| `pagerduty`  | Services and current on-calls                | `WHOTOASK_PAGERDUTY_TOKEN`     | no     |
| `json`       | JSON array of records from a file or stdin   | none                         | no     |
| `graph`      | Microsoft Graph users and reporting lines    | `WHOTOASK_GRAPH_TOKEN`         | no     |

Dated sources decay: see [recency](#recency). Undated sources describe the
present and keep full weight. Bot accounts (dependabot and friends) are
skipped in the git and github sources, and apps in the jira and confluence
sources.

A `--repo-path` that cannot be read is logged and skipped. When every path is
skipped the git source fails, even under `--merge`, and the existing index is
left as it was. A read of any other source that gets nothing it was asked for
fails the same way, and what the source held is kept.

With `--episodes`, five of them also record the past work behind the graph, which
is what [`whotoask recall`](#whotoask-recall) points back at: Slack threads and runs
of channel conversation, Microsoft Teams threads, merged GitHub pull requests, resolved Jira issues, and
resolved PagerDuty incidents.

Slack also counts a thread reply toward the person who wrote it, but only when it
reads the replies, which `--episodes` turns on and `whotoask connect` offers by
default. Without it, a person who only ever answers in threads is missed.
Microsoft Teams and a Slack export always count replies.

## whotoask index

Builds or extends the index from one source per run.

    whotoask index --source SOURCE [scope flags] [--merge]

With `--merge`, what a run replaces depends on the source:

- A source read from a file (`org-csv`, `matters`, `codeowners`, `slack-export`, `json`) keeps
  each file on its own. Merging a second file adds it beside the first, and reading a file again
  replaces only that file.
- Git keeps each run's set of repositories on its own. A second run over another repository
  adds to the first. A run that reads a whole earlier set again, alone or with more, replaces
  that set. A full run that reads only part of an earlier set is refused, since replacing the set
  would lose the repositories left out. Read the whole set in one run again.
- Every other source holds one scope at a time. A full read of another scope, such as a
  different list of GitHub repositories or Jira projects, replaces what the first one
  contributed.

| Flag                | Default   | Applies to | What it does                                     |
| ------------------- | --------- | ---------- | ------------------------------------------------ |
| `--source`          | `org-csv` | all        | Which source to ingest.                          |
| `--merge`           | off       | all        | Add to the existing index instead of replacing. Re-indexing an incremental source this way fetches only what changed. |
| `--full`            | off       | git, jira, confluence, github, slack, teams | With `--merge`, re-read everything and recompact instead of only what changed. |
| `--allow-shrink`    | off       | all        | Accept a source returning far less than last time, or nothing, or without a repository or channel the index holds. Otherwise refused as a truncated read. |
| `--aliases`         |           | all        | JSON alias file joining one person across sources. |
| `--half-life-days`  | `180`     | all        | Days for a dated record's weight to halve; `0` disables decay. |
| `--changes-file`    |           | all        | Write the joiner and leaver diff as JSON.        |
| `--embed`           | off       | all        | Generate embeddings via Ollama for semantic search. |
| `--embed-model`     |           | all        | Ollama embed model (default `nomic-embed-text`). |
| `--ollama-url`      | localhost | all        | Ollama base URL for `--embed`.                   |
| `--file`            |           | org-csv, matters, codeowners, slack-export | Path to the CSV, time-entry export, CODEOWNERS file (or repo root), or Slack export zip (or its unzipped folder). |
| `--episodes`        | off       | slack, slack-export, teams, github, jira, pagerduty | Record past conversations so `recall` can point back at them. |
| `--archive`         | off       | slack, teams | Keep the words of each conversation, not just a link. Needs an encryption key; implies `--episodes`. |
| `--max-episodes-per-channel` | `200` | slack, teams | Conversation cap per channel.                   |
| `--max-archive-messages` | `50`  | slack, teams | Retained message cap per conversation.           |
| `--include-private` | off       | slack, slack-export, teams | Ingest private channels, and shared Teams channels, if policy allows. |
| `--slack-join`      | off       | slack      | Self-join public channels the bot is not in (needs `channels:join`; posts a join notice per channel). |
| `--since-days`      | `180`     | slack, teams | History window in days.                          |
| `--max-messages`    | `5000`    | slack, teams | Message cap per channel.                         |
| `--repo`            |           | github     | Repo as `owner/name`, repeatable.                |
| `--github-org`      |           | github     | Index every repository of an org.                |
| `--max-repos`       | `0` = all | github     | Cap repositories taken from `--github-org`.      |
| `--github-emails`   | off       | github     | Resolve user emails to join other sources.       |
| `--jira-project`    |           | jira       | Project key, repeatable.                         |
| `--jira-jql`        |           | jira       | JQL query; overrides `--jira-project`.           |
| `--jira-url`        |           | jira       | Site URL; or `WHOTOASK_JIRA_URL`.                  |
| `--max-issues`      | `1000`    | jira       | Cap issues read.                                 |
| `--jira-server`     | `false`   | jira       | Self-hosted Server/DC (v2 API, bearer/anonymous).|
| `--confluence-space`|           | confluence | Space key, repeatable. A key that names no space is reported and never widens the read. |
| `--confluence-url`  |           | confluence | Site URL; or `WHOTOASK_CONFLUENCE_URL` (falls back to the Jira URL). |
| `--confluence-cql`  |           | confluence | CQL query; overrides `--confluence-space`.       |
| `--max-pages`       | `2000`    | confluence | Cap pages read.                                  |
| `--confluence-server`| `false`  | confluence | Self-hosted Server/DC (REST at root, bearer/anonymous).|
| `--repo-path`       |           | git        | Local repository root, repeatable.               |
| `--git-since-days`  | `365`     | git        | History window in days.                          |
| `--git-until-days`  | `0`       | git        | Stop the window short of today, for a past view. |
| `--max-commits`     | `2000`    | git        | Commit cap per repository. The newest are kept.  |
| `--git-workers`     | machine   | git        | Commits diffed at once; a walk's whole cost.     |

### Incremental re-indexing

Re-indexing git, Jira, Confluence, GitHub, Slack, or Microsoft Teams with `--merge` is incremental: it
fetches only the items changed since the last run and folds them into the index,
keeping everyone it did not re-read. Where each read stopped is kept in
`index.state.json` beside the index. Other sources always read in full.

- Jira and Confluence query for items updated since the last read, oldest first.
  The query reaches a little below where the last read stopped, and an item that
  comes back unchanged is not counted again.
- GitHub keeps a position for each repository. It reads only the pull requests
  and issues changed since that repository was last read, and skips its
  whole-repo contributor and CODEOWNERS lists on an incremental run, since
  re-counting those every time would inflate their weight. A full run reads
  them.
- Slack keeps a position for each channel and reads only the messages posted
  after the last one it read there. An edit to an older message, or a new reply
  on an older thread, is missed until a full run.
- Microsoft Teams keeps a position for each channel, as Slack does: a time and the
  ids of the messages near it. The next read asks Microsoft which threads changed
  since then, so a new reply on an old thread is counted. A first read does the same
  for threads older than its window, as far back as seven months. An edit or a
  deletion of an older message is missed until a full run. Four channels are read at
  once. An archived channel is read for its people and history, and is never offered
  as a place to ask.
- Git resumes from the last commit it read, per repository, rather than from a
  time. It reads every commit that was not in the history of that commit, so a
  pull request branched three weeks ago and merged today is read whatever dates
  it carries. Reading two years
  of a large repository takes minutes and a refresh takes about a second, since
  almost nothing is new. A history that has been rewritten, or another branch,
  no longer contains the commit. That is the signal to read the window again, and
  every repository of that run is then read whole and replaces what it gave
  before. A window ending
  short of today records no position at all: its newest commit is not the tip,
  so resuming there would skip everything in between.

A channel or repository that could not be read, because of rate limiting, an
outage, or a missing scope, is skipped and named in the output. It keeps its own position, so the
next run reads it from where it really stopped and nothing posted there in
between is lost. A channel or repository with no position yet, such as a channel
the bot was just invited to, is read over the whole window the first time it is
seen. A full read that could not read something the index holds does not replace
the source. It adds what is new elsewhere, and the full read is tried again a day
later. Once a repository or channel has been out of reach for a week, or full
reads have been put off for a week in a row, the full read goes ahead without
what it could not read.

A git refresh reads a repository in full when its history was rewritten, or after
an update that changed what is read. That read takes the newest `--max-commits`
commits, so older ones that earlier refreshes had added leave the index.

An item edited after it was read is counted again on each edit, so a `--merge`
run reads the source in full once the last full read is more than seven days
old. Pass `--full` to do that at any time. A source driven by an explicit `--jira-jql` or
`--confluence-cql` always reads in full, since that query is authoritative and
cannot be narrowed to a delta.

## whotoask refresh

    whotoask refresh

Re-index every source that has been indexed at least once, reusing the flags it
was last indexed with and merging the result. Each `index` run records its flags
in refresh.json; a source read from stdin is not recorded, since a scheduled run
could not supply the input.

Microsoft Teams is read at most once a day by a refresh. Microsoft allows a
background check of a channel once a day, so a refresh within a day of a Teams
run that succeeded logs `teams: read less than a day ago, not read again` and
skips it. A run that failed is retried on the next refresh. `whotoask index
--source teams --merge` always reads, since a person started it.

## whotoask schedule

    whotoask schedule --install | --remove | --status

Install a launchd agent that runs `whotoask refresh` every Sunday at 3am, so the
graph stays current without remembering to. macOS only; on other systems run
`whotoask refresh` from cron. Logs go to `~/Library/Logs/whotoask-refresh.log`,
which names people who joined or left. launchd does not read your shell profile,
so the refresh sees only credentials saved to your keychain, and it cannot open
an encrypted index. `--install` warns when either applies.

## whotoask connect

Sets up a source interactively: it explains the source, shows how to create the
credential, reads and validates it, runs the first index, and prints the `export`
line to save. Credentials are validated in memory and never written to disk unless
you save them to the OS keychain. connect needs a terminal; scripts use `whotoask index`.

For Microsoft Teams it asks for the tenant id and the client id of your
organization's app registration, then opens your browser to sign in. The sign-in
comes back to a listener on this machine, so run it on the machine that has your
browser. The sign-in is kept in the keychain only, and connect prints no `export`
line for it.

    whotoask connect [source]

| Flag       | Default | What it does                                            |
| ---------- | ------- | ------------------------------------------------------- |
| `--status` | off     | Report which sources are configured, without prompting. |
| `--forget` | off     | Remove the named source's saved credentials from the OS keychain. |

With no argument it shows a menu of every source, marked configured or not. With a
source (`org-csv`, `matters`, `codeowners`, `git`, `slack`, `teams`, `github`, `jira`,
`confluence`, `pagerduty`, or `graph`) it sets up just that one. A path at a prompt
may start with `~`. Quote one that holds a space. `--forget` fails and names the
credential when the keychain refuses to answer.

## whotoask vault

Encrypts the on-disk index at rest so a stolen disk or a stray backup cannot read
your people graph. Encryption turns on whenever a key is configured, through
`WHOTOASK_INDEX_KEY` (a base64 32-byte key) or `WHOTOASK_INDEX_PASSPHRASE`.

    whotoask vault keygen     # print a fresh key as an export line
    whotoask vault status     # report the key and whether the index is encrypted
    whotoask vault encrypt    # encrypt an existing plain index in place
    whotoask vault decrypt    # rewrite the index back to plain JSON

With a key set, every `whotoask index` write is encrypted and every read decrypts.
`encrypt` and `decrypt` rewrite every store beside the index too, as
[PRIVACY.md](PRIVACY.md) lists them, and `status` reports each. One that was cut
short is finished by running it again.
Piped or with `--json`, `status` prints the key's source (never the key) and
each store's name, path, and state: `encrypted`, `plain`, or `absent`.
Reading an encrypted index without the key fails rather than exposing anything. See
[PRIVACY.md](PRIVACY.md) for the full model.

## whotoask ask

Answers a question from the index.

    whotoask ask [flags] QUESTION

| Flag            | Default   | What it does                                        |
| --------------- | --------- | --------------------------------------------------- |
| `--mode`        | `keyword` | Resolver: `keyword`, `semantic`, or `llm`.          |
| `--limit`       | `5`       | Maximum results per section.                        |
| `--provider`    | `ollama`  | LLM provider: `ollama`, `anthropic`, `openai`, or `gemini`. |
| `--model`       |           | Chat model for llm mode (defaults per provider).    |
| `--embed-model` |           | Ollama embed model for semantic and llm modes.      |
| `--ollama-url`  | localhost | Ollama base URL.                                    |
| `--openai-url`  |           | OpenAI-compatible base URL including the version path, e.g. `http://localhost:1234/v1`. |
| `--feedback`    | `normal`  | How hard votes move the order: `off`, `low`, `normal`, `high`. |

Modes: `keyword` needs no model and always works. `semantic` blends meaning with
your exact words, using embeddings built with `index --embed`, so a paraphrase
can find what the words alone would miss without losing the matches the words
already had. `llm` retrieves candidates by your words, and by meaning too when the
index has embeddings, then lets a model set their order. A person the question
names comes first in every mode.
WhoToAsk writes the short summary locally from that order, and the model cannot
invent people. The default provider is a local Ollama server. The `anthropic`
(Claude), `openai`, and `gemini` providers are cloud models gated by the egress
policy: strict refuses them, `--policy redacted` sends the question and
anonymized numbered candidates (people as title, team, and the words of your
question they matched; channels as those words only) and writes the summary
locally. People in the index named in a title or team name are replaced with
`[name]`. A single name that is also a subject or a common job word, such as Lead,
stays. `--policy open` sends candidates as-is. When a model fails, `ask` still
answers and prints the cause on stderr. The `openai` provider also speaks to any
compatible server via `--openai-url`; a local one, such as LM Studio, needs no
policy opt-in, while a remote one needs `--policy open`.

The answer opens with `Who to ask about "QUESTION"` and lists people and
channels best match first. People rows carry no numeral, percent, or bar, and
show reasons where the match has any. A person whose place votes changed says
"moved by votes on this question". In JSON each result carries a `strength` from
zero to one: query coverage scaled by the weight of the evidence, where an
explicit topic counts most, a title slightly less, a passing mention half. The
order comes from the ranking score, and strength is capped at the row above it,
so it never rises down the list. No person row shows it.

## whotoask recall

Finds the past conversation where something was worked out, and who was in it.
An answer is a pointer, not a transcript: the people, the place, the date, and a
link back to the conversation in the tool it happened in. Opening the link uses
your own access to that tool.

    whotoask recall [flags] QUESTION

Results cover only conversations you took part in, from your own record: the
person your GitHub, Jira, or Confluence sign-in names when you index, or the one
you pick once with `whotoask me pick`. Recall takes no name. With no record tied
it says how to tie one, and when two sign-ins name different people it names the
sources.

| Flag                  | Default   | What it does                                     |
| --------------------- | --------- | ------------------------------------------------ |
| `--limit`             | `5`       | Maximum conversations to return.                 |
| `--meaning`           | off       | Match by meaning instead of exact words. Needs an index built with `--episodes --embed`. |
| `--how`               | off       | Show how it was worked out, for conversations whotoask keeps. Needs `--archive` at index time. |
| `--provider`          | `ollama`  | Model provider for `--how`. Cloud providers need `--policy open`, because the conversation is sent whole. |
| `--model`             |           | Chat model that writes the account for `--how`.  |
| `--openai-url`        |           | OpenAI-compatible base URL.                      |
| `--embed-model`       |           | Ollama embed model for `--meaning`.              |
| `--ollama-url`        | localhost | Ollama base URL.                                 |
| `--link-horizon-days` | `0`       | Warn that links older than this many days may have expired. Zero makes no claim. |

Recall is also a Slack command (`/whotoask recall ...` or `recall ...` in a
mention), where it answers only to the person who asked, and an MCP tool
(`whotoask_recall`), which answers only for your own record and takes no person.
The web app serves it on localhost only, for the own record `serve` reads when
it starts, and shows whose it is. A request naming anyone is refused.

## whotoask near

    whotoask near [--limit N]

List the people who work nearest your own record, nearest first, by shared team
and channel membership and shared topics. Your own record is the one under My
record: the person your GitHub, Jira, or Confluence sign-in names when you
index, or the one you picked with `whotoask me pick` or in the Mac app.
Co-membership is normalized by group size, so a small tight team counts for far
more than a broad channel. Groups that span most of the org are ignored as
administrative, and permission tiers of one group (store-admin, store-write)
fold together. A deactivated person is marked and listed after everyone who can
still be reached, as `ask` lists them.

`near` takes no name and never maps the people around someone else. Given one,
it refuses. With no record tied to you it says how one gets tied, and when two
sign-ins name different people it names the sources.

## whotoask me

    whotoask me
    whotoask me pick PERSON

Show which record in the index is yours and how that is known: the person your
GitHub, Jira, or Confluence sign-in names when you index, or the one you picked
by hand. Recall and near answer only for it. When no sign-in names you, `me pick`
picks your record by email or id. A pick is made once per data directory, only
while no sign-in names anyone, never on the sample company, and only `whotoask
wipe` takes it back.

## whotoask search

    whotoask search QUERY [--limit N]

Find people and channels whose name, email, title, team, or topic contains
QUERY, ordered by how directly they match. This is a direct lookup, so use it
when you know what you are looking for. Use `ask` when you want the people whose
record matches a subject, best match first.

## whotoask related

    whotoask related TOPIC [--limit N]

Report the subjects related to TOPIC, on two kinds of evidence, and say which
is speaking for each.

The stronger is what is worked on together. Two areas altered in the same
commit, fixed under one ticket, described on one page, or carried by a single
pull request belong to one body of knowledge whoever did the work, which makes
this the only thing whotoask knows about a subject that does not run through the
people holding it. Git, Jira, Confluence, and GitHub all contribute it the same
way, so this works for a company whose work lives in tickets and pages rather
than in one large repository. The other sources cannot: a chat message or an
on-call shift says who was there, not which subjects one piece of work touched.

How much each one contributes depends on whether the people using it say what
their work is about. Measured on public instances: an issue tracker where four
in five tickets carry two or more labels or components produces a dense graph,
and a wiki where almost nothing is labeled produces none at all, while still
answering perfectly well about who to ask. Nothing is wrong in the second
case. Connections need stated subjects, and a source only has them if somebody
stated them.

Only what a piece of work states counts: labels, components, and the paths a
commit touched. Titles and prose do not, since pairing the words of a summary
would tie a subject to every turn of phrase somebody used near it. Work that
sweeps across many areas at once is ignored, because a rename does not make
everything it touched one subject, and so are the directory all the changed
paths sit under and the language they are written in, which every change touches
by construction.

Three things never form a connection. The labels that describe what is being
done to a piece of work rather than what it is about, such as the ones GitHub
creates in every new repository, are listed and excluded outright: no shape in
the graph tells them from a real area, and four different structural measures
were tried before the list was written. Only connections are affected, so
somebody can still be the person on record for the documentation.

A subject that turns up in more than half of a source's containers, its
projects, its repositories, or its wiki spaces, is dropped too. Meaning the same
thing everywhere is what a kind of work does and what an area never does. The
rule stays quiet when a source has fewer than three containers, since a single
repository cannot show a subject staying inside one.

Two words of one name are not two subjects either. Every file under a directory
called data_grand_lyon names data, grand, and lyon, which says how one
integration is spelled and nothing more. A subject that names a directory of its
own counts wherever else it turns up, so energy stays connected to the utility
integrations whose names contain it.

And a subject tied to more than a third of everything else is dropped along with
every tie to it. Reaching across the whole vocabulary is what describing a kind
of work looks like rather than an area, and it makes every subject appear
adjacent to every other. This is the same rule as the graph-wide ubiquity check
but measured against the vocabulary rather than the people, because the people
version cannot see it: on a real issue tracker the label a bot attaches to every
ticket with a patch is carried by a sixth of the contributors, nowhere near the
share of people that marks scaffolding, while being tied to seventy per cent of
every subject there.

The weaker is shared people on record: a subject held by the same people is
likely the same body of knowledge, and one held by fewer of them is a specialty
within it. It fills in where nothing has been seen worked on together, which is
often, since most work touches a single area. Read it knowing that any subject
one person holds overlaps perfectly with everything else they hold.

Neither needs a taxonomy anyone had to write, and neither needs a model.

## whotoask risk

    whotoask risk [PERSON] [--limit N] [--html PATH]
    whotoask risk --area NAME [--area NAME ...]

Measure how the record of each subject is split among people: the subjects
where one or two people hold most of the record, so a single departure is visible
before it hurts. Name a person for the offboarding view instead: what the record shows only them in.

Under each subject the text form prints the subject's own numbers on the
subject's row: the largest single share of its record as a percent, and the bus
factor, which is how few people together hold most of it. The people with work
on record for it follow by name, one to a row, with no number beside any of
them. The lead on record is marked on their own row, and a row says when the
record holds no recent activity by that person or when their account is closed.
People a source of record names for the subject, such as a CODEOWNERS line or an
org chart, with no work on record behind the naming, are listed apart on one row
that begins `declared by a source of record`, with no word on the work. When
more than five people are named for a subject in all, no list is printed: the
lead on record is named and one row gives the head count. Joined work and
one-person connections follow the same rule. A count sits on the row of the
subjects it counts, and a person's name sits on a row of its own.

In the JSON form each subject carries `people`, everyone with work on record for
it in name order, and `declared`, the people only a source of record names. Each
entry holds `id` and `name`, `deactivated` for a closed account, and on `people`
`quiet` for no recent activity. No entry holds a number. Both lists are empty
when more than five people are named in all, and `active` and `closed` say how
many. `lead` and `leadId` name the lead on record. `concentration`, `busFactor`,
and `weight` describe the subject. Before version 5.0.0 the list was `experts`,
the five largest holders with a `share` each.

`--html` writes a self-contained knowledge-risk brief to PATH rather than
printing. The file needs no network, no server, and no whotoask to open, so it can
be forwarded to somebody who has neither. It leads with the headline counts,
lists every scored subject in a sortable and filterable table with a CSV export,
and states which sources it saw so a reader can judge how much of the company it
covered. It reads by subject only. People are listed by name under each subject,
with the lead on record marked and no share beside anyone, and the people a
source of record names with no work on record behind the naming are listed
apart. A directory names the one person it rests on, and its people only when
they are everyone who worked there. Joined work names no lead, and no section
gathers subjects under a person. The CSV export and the filter leave out every
column of names. The headline counts are taken over every scored subject, so
capping the table with `--limit` never shrinks them.

`--area` shows coverage for one area of the work instead. Name the area as
subjects or folders, repeating the flag to widen it. A folder matches the subject
of its last folder name, so `services/payments` matches `payments`. It also takes
in every subject stated by a folder beneath it, so `services/payments` takes in
`refunds` when the history has a `services/payments/refunds` folder, and that row
says which folder brought it in. A folder above the one named does not come in,
and neither does a neighbor such as `services/ledger`. Folders come from git
history and from the paths in a file read by the `codeowners` source, relative
to the repository root. Each subject in the area goes under one heading by how
many people on record for it still have an open account: nobody, one, two, or
three or more. Under the first three, each row names those people
alphabetically and counts anyone on record whose account is closed. The last
heading lists subjects only. There are no shares or weights, and the four counts
add up to the subjects listed. A name that matches no scored subject is said,
and the rest still prints. An index built
before version 4.2.0 holds no folder record, so subfolders are not taken in and
the view says so in one line. The next refresh of the git source reads the whole
history once to take them in, and the refreshes after it read only new commits.
In the JSON form every scored subject also carries `active` and `closed`, the
counts the headings are read from. A subject taken in through a subfolder
carries `folder`, and `noFolderRecord` is true over an index with no folder
record.

It also reports one-person connections: subjects that only one person has ever
done work across. Where those crossings join up, they are reported as the one
body of work they are rather than one row at a time, because that is what would
leave with the person. The pairing has to be among the strongest ties both
subjects have, which is a rank test rather than a floor on the strength: a floor
set by eye cuts the real connections along with the noise, since how much of the
time two subjects move as one is a tiny number whenever both are also worked on
alone. Without it the report fills with true and worthless findings, of the form
that one person is the only one who ever touched both documentation and
Kubernetes. Both subjects have other people on record, so nothing that
counts people on record per subject can show this. What rests on one person there is not
either subject but the knowledge that the two belong together, and whoever picks
one up after they leave has no reason to look at the other.

It also reports joined work: connected bodies of subjects that get worked on
together where the same person is the lead on record for every one. That is a
heavier finding than a concentrated subject on its own, and a per-subject list
cannot show it. Ten unrelated subjects held by one person are ten small risks;
ten that move together and rest on the same person are one large one, because
whoever takes the work over has to learn the whole of it at once.

Deterministic arithmetic over the graph, no model needed.

## whotoask ownership

    whotoask ownership

Compare declared ownership, from a source of record such as CODEOWNERS, against
who the record shows doing the work. A mismatch is ownership drift: the file says
one person or team owns an area, but the record names someone other than the
declared owner.

The drifted areas are split three ways, because they are three different
problems: an owner with no recorded work at all, an owner who is active
elsewhere but has never worked in the area they own, and an owner who does work
there but less than whoever is now the lead on record. Only the last is a
judgment call. Weight that a source of record assigned does not count as work,
or indexing a CODEOWNERS file would make every owner look active in everything
they own.

Read the first of those three carefully. A source of record names people by
handle and an activity source names them by address, so an owner whose handle
was never linked to their commits is indistinguishable from one who has left.
Check that bucket against an [alias file](#identity-aliases) before believing it.

It leads with the share, not the list, because in every organization measured so
far most declared ownership does not match who does the work, and a list on its
own reads as a handful of exceptions. An area is only counted as moved when it
has moved to somebody who really works on it: weight is discounted by how much
that person does everywhere else, so the few people who touch everything do not
take ownership of every area at once. The comparison can only speak for what was
indexed, so the share is an upper bound on drift rather than a measurement of it.

Areas owned only by teams or automation (a `@org/team` handle or a bot account)
are counted and reported separately: drift compares people, and a group is
nobody to have held or lost an area. The drift share is computed over the judged
areas only. The exception is a squad the org chart also knows as a team
(`alerting-squad` and a team named Alerting): its members become the owners of
record, and the area is judged by whether one of them is its lead on record.
Index an org-chart source alongside CODEOWNERS to get this.

## whotoask assess

Produces a sealed knowledge-risk assessment from local exports, built with no
tokens and no network.

    whotoask assess --repo-path ./target-repo --out acme-assessment
    whotoask assess --repo-path ./svc-a --repo-path ./svc-b --slack-export export.zip

| Flag               | Default                | What it does                                    |
| ------------------ | ---------------------- | ----------------------------------------------- |
| `--repo-path`      |                        | Local repository root, repeatable.              |
| `--github-repo`    |                        | `owner/name` whose reviews to read, repeatable. |
| `--github-url`     | github.com             | API root, for GitHub Enterprise Server.         |
| `--github-pages`   | `20`                   | Pages of pull requests per repository, in hundreds. |
| `--slack-export`   |                        | Slack export zip or its unzipped folder.        |
| `--org-csv`        |                        | Org chart CSV.                                  |
| `--codeowners`     |                        | CODEOWNERS file or a repo root holding one.     |
| `--out`            | `whotoask-assessment-<date>` | Output directory.                           |
| `--git-since-days` | `730`                  | How far back to read git history.               |
| `--max-commits`    | `100000`               | Commit cap per repository. The newest are kept. |

Pointing it at a GitHub repository with `--github-repo` reads who reviewed
each change, and credits them with the directories that pull request touched
rather than the words of its title. That is what surfaces the people who
approve work without writing it, and on public repositories it is the
difference between trailing a plain commit count and beating it. It needs
`WHOTOASK_GITHUB_TOKEN`, and it is the only part of an assessment that touches
the network.

The index is built fresh in memory and never saved, so an assessment never
mixes with your own index. The output directory holds `summary.md` (the
executive summary), `report.html` (the knowledge-risk brief), `findings.json`,
`ownership.json`, `departures.json` (everyone who leads a subject on record,
by name, with what rests on them; nobody is ranked or cut by a count),
`crossings.json`, `joined-work.json`,
`identity.json` (which records were judged to be one person and why, and which
same-named records were left apart), `also-on-record.json` (for each subject
resting mainly on one person, everyone else the record shows on it, by name;
who is there, not who should be, with nobody ranked or named to take it over),
`systems.json` and `checks.json` when a
repository was read (each significant directory, and one paste-ready git
command per directory counting the same history, so any row can be checked
without whotoask), `ramp.json` (what this history shows about moving into an
unfamiliar area: how long the people who did it took, and how many started and
did not carry on), `aliases.json` when identities were left split,
`manifest.json` and `manifest.sig` (the seal), and a `README.txt` explaining
each file. `findings.json` lists each subject's people as `risk --json` does, by
name with no share. `systems.json` names up to three holders per directory by
`id` and `name`, with no number beside them.

`--aliases` takes a file joining identifiers that belong to one person, applied
before the inferred joins so a stated identity is a premise rather than a late
correction. It is the same format `aliases.json` is written in, which is the
point: the assessment names the identities it could not join, writes the
suggested joins with the evidence for each, and re-running with that file
closes them. Measured on prometheus, one pass took the graph from 561 people to
547 and removed the caveat entirely. Correcting a split can only sharpen the
findings: a person counted twice reads as two people covering each other, so
every uncorrected split flatters coverage.

`ramp.json` is a record, never a forecast. Measurement three above found that
this model does not predict who will be busy later, so the assessment does not
say how long a successor would take. It says how long it took the people in
this history who already did it, and how many stalled. Two exclusions make
that honest: a person whose record in the repository begins with the directory
is not counted, since nothing observed says they were new to the area rather
than new to the record, and only the reported systems count, since the walk
credits a change to every directory above it and counting the whole tree
inflates one move into an arrival per level.

The seal covers every one of those files by the bytes that were written, read
back from disk, so a verifier pointed at the directory checks the reader's own
copy:

    whotoask verify acme-assessment

It names any file whose bytes no longer match what was sealed and any file
that is missing. A file in the directory that the seal does not cover is
reported as unlisted. It exits non-zero when there is any of the three.

## whotoask attest

    whotoask attest [--out DIR]
    whotoask attest key

Write the current knowledge-risk finding to `risk.json` in DIR (default
`./finding`) and seal it. `manifest.json` lists every file by size and sha256,
and `manifest.sig` is an ed25519 signature over the exact bytes of
`manifest.json`. Anyone can check it offline with `whotoask verify`, with no
account and nothing sent anywhere. The signing key is created once under the
data directory and reused.

`whotoask attest key` prints the install's public key and key id. Publish it
somewhere a reader already trusts, so they can pin it with `whotoask verify --key`.

## whotoask verify

    whotoask verify DIR [--key B64]

Check the seal in DIR. The signature in `manifest.sig` must verify over the
exact bytes of `manifest.json`, the key id must match the public key, and every
listed file must still have the recorded size and sha256. Files that changed
are reported as altered and files that are gone as missing. Paths that could
reach outside DIR are refused before anything is read.

Anything else in DIR, at any depth, is reported as unlisted and fails the
check, because the seal does not cover it: a file added later, a symbolic
link, or a file left over from an earlier run into the same directory. Only
`manifest.json`, `manifest.sig`, and the folder metadata an operating system
writes on its own (`.DS_Store`, `Thumbs.db`, `desktop.ini`) are left out.

The signature proves the manifest is unchanged since it was signed, by the key
it names. `--key` takes the producer's public key, obtained out of band, and
fails the check when the seal was signed by any other key. A failed check exits
non-zero, so it can be chained in a script.

| Flag    | Default | Meaning                                                     |
|---------|---------|-------------------------------------------------------------|
| `--key` | none    | Base64 public key the seal must be signed with.             |

## whotoask identity

    whotoask identity [PERSON]

List the inferred identity merges: each handle folded into a person, how
confident the merge is, and the evidence for it. Joins by shared email or
provider id are certain and are not listed. Correct a wrong merge by editing the
[alias file](#identity-aliases) and re-indexing.

The evidence is a matching name, a mailbox that differs only by punctuation, a
domain the handle names, or a name the handle shortens. Somebody committing as
`git@pat.dev` is the owner written down as `pat`, and `rlindqvist-st` is
R Lindqvist: in neither case does the display name or the mailbox say so. A
domain shared by more than one person never matches, which keeps the public
providers out, and a shortening has to agree on eight characters with a full
name, since six is reached by coincidence.

Those two rules linked 23 owners on home-assistant who otherwise read as doing
no work at all, and moved 37 owned areas out of the drift count, without anyone
writing an alias by hand. Every merge is listed with its evidence, so a wrong
one is visible rather than silent.

`--unlinked` reports the opposite problem, and usually the larger one. A source
of record names owners by handle while an activity source records work by
address, so an owner whose two were never tied together looks exactly like one
who does nothing: every area they own reads as drifted, and their record is
missing from every answer. The flag lists those owners, the ones owning most
first, which is the worklist for an alias file. Groups named as owners are left
out, since no alias can tie a group to an address.

## whotoask archive

Reports and prunes the conversations whotoask keeps.

    whotoask archive status                          # what is kept and how far back
    whotoask archive prune --older-than-days 365     # forget conversations over a year old
    whotoask archive prune --content-only            # keep the links, drop the words

`prune` is the only command that deletes remembered conversations, and it deletes
exactly what you name.

## whotoask feedback

Records, reviews, and clears votes on answers.

    whotoask feedback record QUESTION --person PERSON (--helpful | --not-helpful)
    whotoask feedback record QUESTION --channel NAME (--helpful | --not-helpful) \
      [--comment TEXT]
    whotoask feedback list [--query Q | --channel NAME]
    whotoask feedback clear (--query Q | --person PERSON | --channel NAME | --all)

| Flag            | Applies to     | What it does                                    |
| --------------- | -------------- | ----------------------------------------------- |
| `--person`      | record, clear  | Person from the answer, by name, email, or id. A name that matches nobody or several people is refused. |
| `--channel`     | all            | Channel name from the answer.                   |
| `--query`       | list, clear    | Match votes for this exact question.            |
| `--helpful`     | record         | The result answered the question.               |
| `--not-helpful` | record         | The result was wrong for the question.          |
| `--comment`     | record         | Optional note explaining a vote on a channel.   |
| `--all`         | clear          | Clear every recorded vote.                      |

`list` shows votes ordered by question, oldest first within one, and takes no
person filter. A vote on a person takes no `--comment`, since a note beside a
name is a note on that person, so `record` refuses the pair and the web UI
offers a note only on a channel vote. A note stored on a person vote by an
earlier version is cleared the next time the votes are loaded.

By default each net vote multiplies the result's score by 1.25 for that
question and its close variants, clamped at three votes either way. Tune it
with `--feedback off|low|normal|high` on `ask`, `serve`, and `bot`: low is a
gentle 1.1x capped at two votes, high is 1.5x capped at four, off ignores
votes entirely. Votes live in `feedback.json` under the data directory and
survive re-indexing.

### whotoask feedback bundle

Writes the redacted feedback report a user can choose to hand to whotoask's
makers. Composing and sending are two different acts by design: this command
only writes a file, so every byte can be read before it goes anywhere, and
nothing in the binary can send it.

The full schema, so what can appear in the file is known before it is asked
for (`whotoask-feedback-bundle/1`):

| Field | What it holds |
|-------------------|--------------------------------------------------------|
| `schema`, `note`  | The format name, and the redaction statement itself    |
| `version`         | The whotoask build that wrote the bundle                 |
| `votes`           | Counts only: total, helpful, not, on people, on channels |
| `queryShapes`     | Per vote: the question's word count and the verdict    |
| `comments`        | The notes typed with votes, verbatim, with times       |

Queries, names, addresses, and message text never appear: a question asked of
whotoask is itself a fact about your organization, so only its word count
leaves. The one free text is what was typed as feedback, carried because it
was written to be read by someone fixing the product.

An organization can pin even this manual path off with
`"feedback_bundle": "deny"` in its policy file; the lock enforces what a
promise only asserts. `--out` names the file, `whotoask-feedback.json` by default. `whotoask feedback summary` shows the same arithmetic in
place without writing anything.

## whotoask forget

Purges one person from everything whotoask stores on this machine.

    whotoask forget jane@example.com
    whotoask forget "Jane Roe" --yes
    whotoask forget --allow jane@example.com
    whotoask forget --excluded

| Flag         | What it does                                                                    |
| ------------ | ------------------------------------------------------------------------------- |
| `--yes`      | Purge without asking.                                                           |
| `--allow`    | Take the person known by the identifier back off the exclusion list.            |
| `--excluded` | Print how many people are on the exclusion list, never who.                     |

Their records are removed under every identity they were known by, the alias
entries joining those identities are deleted, references to them are stripped
from channel membership and org relations, their retained conversation notes
are deleted, conversations where they were the only participant are
forgotten, the change log stops naming them, every feedback vote cast on
them is deleted, and if they were the record tied to you in `self.json`, that
tie goes too. A conversation with other participants keeps its pointer and
loses its searchable words. A manager column that gives their full name is
cleared, now and on later reads. A vote cast on somebody else keeps its question
and comment, which can name the person. What other people wrote stays and can
still name the person, such as a channel's topic, a conversation's title, or a
word a coworker used.

Every identifier the person was known by goes on the exclusion list in
`excluded.json`, so re-indexing a source that still holds them leaves them out,
and anyone a later join ties to one of those identifiers is purged whole. The
list holds a salted hash of each identifier and of their full name, never either
one as written. The salt sits
in the same file, so anyone holding the file can test a guess. `--allow` takes a
person off the list, and the next index brings them back if a source still holds
them.

## whotoask wipe

    whotoask wipe [--yes]

Delete everything whotoask stored on this machine: every file it writes under
the data directory (the index and its sources sidecar, `index.state.json`,
`episodes.json` with any archive, `feedback.json`, `facts.json`,
`changes.json`, `refresh.json`, `excluded.json`, `self.json`, `stale.json`, `saved.json`, `history.json`,
`hosts.json`, `attest.key`, and their lock and temporary files) and every credential `whotoask connect` saved in the OS keychain. It lists what it will
remove and asks you to type `wipe`; `--yes` skips the question for scripts.
Anything else declines and leaves every file in place.

Files whotoask did not write stay, and the data directory is removed only when
the wipe leaves it empty, so `--data-dir` pointed at a shared directory never
loses anything else. Environment variables and a scheduled refresh are out of
its reach, and it names any that remain. If the keychain refuses, wipe fails and
names the credentials that may remain. Where no keychain answers, such as on a
server, it says so.

| Flag    | Default | What it does         |
| ------- | ------- | -------------------- |
| `--yes` | off     | Wipe without asking. |

## whotoask fact

    whotoask fact record SUBJECT RELATION OBJECT [--detail D] [--source S]
    whotoask fact list [SUBJECT] [--relation R] [--source S] [--json]
    whotoask fact forget [SUBJECT [RELATION [OBJECT]]] [--source S]
    whotoask fact import [FILE|-] [--source S]

Facts state what no crawl can find: which team owns a service, who to escalate
to, and above all what a team does not own. Each is a subject, a relation, and an
object, labeled with the source that asserted it, and lives in facts.json next to
the index so it survives re-indexing. Relations are `owned_by`, `not_owned_by`,
`escalates_to`, `reports_to`, `runs_on`, and `answers_questions_about`; an unknown
relation is refused. An `import` with `--source` replaces that source's facts, so
it is the whole of what the source currently asserts, which makes a catalog easy
to pipe in with `curl ... | jq ... | whotoask fact import --source catalog -`.
Recorded facts also appear alongside `whotoask ask` answers when they share a word
with the question, common words aside.

## whotoask directory

    whotoask directory [people|channels|teams|topics]

List what has been indexed, a read-only inventory. It answers "who is in here?"
without running a query. People are listed by name with their title, team, and
org. A people row holds the person's id, name, email, title, team, org, the
deactivated mark, and their manager's id, and says nothing about what the person
is on record for. The topics section lists each subject with how many people are
on record for it and how many of them still work on it. A subject row names no
one: who to ask is the answer to a question, so in the web UI a row runs `ask` on
the subject. The teams section lists each team of record with its org and
how many people are on it, and each CODEOWNERS group marked as one. A team row
names no subjects, since a team is a list of people and never an area. The web
UI's directory and the MCP tool `whotoask_directory` serve the same rows.

In the web UI, people are listed by name and in no other order, and no list of
people can be exported. The subject, team, channel, and exposure exports hold no
column that names a person and no share beside a name. The exposure view draws
each finding by its subject or directory, and names people on a line of their
own with no number on it. A directory names its people only when they are
everyone who worked there, and a directory that rests on one person names that
person. Its copy buttons carry each finding by subject with no name. A departure
check names the one person asked about and carries no counts. The recall export
keeps who was in each conversation, since recall covers only the conversations you
took part in. The org chart draws who reports to whom with no count, mark, or
filter beside a name, exports nothing, and has no multi-select: a person's
email, invite, and handle are on their own card, one person at a time. What one
person is on record for shows only on that person's own record, opened one at a
time.

## whotoask status

    whotoask status

Report the index: when a source was last indexed successfully; how many people, channels, teams,
CODEOWNERS groups, subjects, and mined words it holds; how many records each
source contributed; whether it carries embeddings; and whether a key encrypts it
at rest. Teams are the teams of record. A CODEOWNERS group is counted apart,
since its membership is not on record, and the directory lists it marked as a
group. Subjects are the ones people are on record for, folded to one per group,
which is the same count the directory's topic list and `risk` work from.

It also reports how many people the exclusion list keeps out, the policy in force
and whether your organization pinned it, and each host a source contacted in the
last 30 runs of that source: the host, the source, when it was last contacted, and
whether that contact failed. A host fails when no request to it in that run got an
answer. Piped or with `--json`, these are `excluded`, `policy` with `mode` and
`locked`, and `hosts`, a list of `host`, `source`, `last_at`, and `failed` ordered
by host.

## whotoask doctor

    whotoask doctor

Diagnose configuration and index problems and print the fix for each. It checks
that the index loads, is non-empty, and is fresh, whether it carries vectors and
is encrypted at rest, which connector credentials are set, and how many declared
owners have no work recorded against them. Every problem prints how to fix it, as
a command to run where one command does it, and `doctor` exits nonzero when
something stops whotoask from answering, so it works as a gate in a script.
Piped or with `--json`, it prints `{"findings": [...]}`, one entry per check
with its `name`, `level` (`ok`, `warn`, or `fail`), `detail`, and `fix`.

## whotoask serve

Runs the local web UI over the same engine.

    whotoask serve [--addr HOST:PORT] [--mode keyword|semantic|llm]

| Flag            | Default          | What it does                                                 |
| --------------- | ---------------- | ------------------------------------------------------------ |
| `--addr`        | `127.0.0.1:8765` | Address to listen on.                                        |
| `--mode`        | `keyword`        | Default resolver.                                            |
| `--provider`    | `ollama`         | LLM provider: `ollama`, `anthropic`, `openai`, or `gemini`.  |
| `--model`       |                  | Ollama chat model for llm mode.                              |
| `--embed-model` |                  | Ollama embed model.                                          |
| `--ollama-url`  | localhost        | Ollama base URL.                                             |
| `--openai-url`  |                  | OpenAI-compatible base URL including the version path.       |
| `--feedback`    | `normal`         | How hard votes move the order: `off`, `low`, `normal`, `high`. |

Queries are shareable links: `/?q=who+owns+billing` runs on load. Every
result has feedback buttons, except on a public server: there anyone could
vote, and votes reorder answers from the shared index, so a server marked public records
no votes and shows no buttons. Connections are bounded (30s read, 90s
write, 2min idle) so slow or stalled clients cannot pile up on a shared
box. The mode hints name the model's host when it is not this machine and say what
it is sent. On a server shared with a token, My team and recall are off.

## whotoask demo

Serves the web UI over an index built in process, with no credentials and
nothing fetched from the network.

    whotoask demo [--repo DIR] [--big] [--save-index DIR]

With `--repo` it reads that repository's git history and opens on the exposure
view, so the first screen names the directories the work rests on and the ones
resting on a single person. Every row can be checked against the same history
with `git log`, which is what makes this the version worth showing somebody.

Without `--repo` it builds a simulated company across eight sources, which
covers the conversation and ticket sources a git-only run has nothing to say
about. Sample data only; it is discarded when the demo stops.

Takes the same flags as `serve`, plus six of its own.

| Flag            | What it does                                                       |
| --------------- | ------------------------------------------------------------------ |
| `--repo`        | Read a real repository instead of the simulation. Repeatable. Reads git only, so the recall view stays off: git records what changed, not what was said. |
| `--max-commits` | Commits to read per repository with `--repo`, 4000 by default, which keeps a large repository starting in seconds. |
| `--big`         | Simulate a company of 200 people rather than the small sample, which is what to look at to judge how whotoask reads at a real size. |
| `--embed`       | Generate embeddings with `--save-index`, so the saved index answers in semantic mode. Needs Ollama. |
| `--open`        | Open the demo in a browser on start, on by default. `--open=false` leaves it closed. |
| `--save-index`  | Write the simulated company to a directory as a real index and exit, so the other commands can be run against it. |

## whotoask mcp

Serves the index to MCP clients over stdio, so agents such as Claude Code
and Claude Desktop can ask who to ask mid-conversation. Tools:
`whotoask_ask`, `whotoask_recall`, `whotoask_person`, `whotoask_directory`.

    whotoask mcp [--embed-model name] [--ollama-url url]

Register with `claude mcp add whotoask -- whotoask mcp`, or a `mcpServers`
entry in Claude Desktop's config. Semantic mode works when the index was
built with `--embed` and local Ollama is running; keyword needs nothing.

## whotoask bot

Runs the Slack bot. Mention it, send it a direct message, or use the
`/whotoask` slash command; a trailing `--llm` or `--keyword` in the text
overrides the mode for that answer. Each user gets ten questions a minute,
Slack redeliveries are never answered twice, and a dropped connection
reconnects with backoff.

    whotoask bot [--transport socket|events]

| Flag            | Default          | What it does                                                 |
| --------------- | ---------------- | ------------------------------------------------------------ |
| `--transport`   | `socket`         | `socket` needs no public URL; `events` serves HTTP.          |
| `--addr`        | `127.0.0.1:8766` | Address for the events transport.                            |
| `--mode`        | `keyword`        | Default answer mode.                                         |
| `--limit`       | `5`              | Maximum results per section.                                 |
| `--provider`    | `ollama`         | LLM provider: `ollama`, `anthropic`, `openai`, or `gemini`.  |
| `--model`       |                  | Ollama chat model for llm mode.                              |
| `--embed-model` |                  | Ollama embed model.                                          |
| `--ollama-url`  | localhost        | Ollama base URL.                                             |
| `--openai-url`  |                  | OpenAI-compatible base URL including the version path.       |
| `--feedback`    | `normal`         | How hard votes move the order: `off`, `low`, `normal`, `high`. |

## whotoask version

    whotoask version

Prints the version stamped at build time. Release binaries carry the tag. A plain
`go build` or `go install` prints the module version Go records, or `dev` when it
records none.

## Environment variables

Credentials are read from the OS keychain, when `whotoask connect` saved them
there, or from the environment, never from flags, and are never logged. An
environment variable always wins over the keychain, so a one-off run can
override a stored value.

| Variable                      | Used by            | What it is                                |
| ----------------------------- | ------------------ | ----------------------------------------- |
| `WHOTOASK_SLACK_TOKEN`          | slack source, bot  | Bot token (`xoxb-`).                      |
| `WHOTOASK_SLACK_APP_TOKEN`      | bot (socket)       | App-level token (`xapp-`).                |
| `WHOTOASK_SLACK_SIGNING_SECRET` | bot (events)       | Request signature secret.                 |
| `WHOTOASK_GITHUB_TOKEN`         | github source      | Personal access token.                    |
| `WHOTOASK_JIRA_URL`             | jira source        | Site URL, e.g. `https://x.atlassian.net`. |
| `WHOTOASK_JIRA_EMAIL`           | jira source        | Account email for basic auth.             |
| `WHOTOASK_JIRA_TOKEN`           | jira source        | API token.                                |
| `WHOTOASK_CONFLUENCE_URL`       | confluence source  | Site URL; falls back to `WHOTOASK_JIRA_URL`. |
| `WHOTOASK_CONFLUENCE_EMAIL`     | confluence source  | Account email; falls back to Jira's.      |
| `WHOTOASK_CONFLUENCE_TOKEN`     | confluence source  | API token; falls back to Jira's.          |
| `WHOTOASK_PAGERDUTY_TOKEN`      | pagerduty source   | Read-only API token.                      |
| `WHOTOASK_GRAPH_TOKEN`          | graph source       | Microsoft Graph access token.             |
| `WHOTOASK_GRAPH_URL`            | graph, teams sources | Graph endpoint for a sovereign cloud.   |
| `WHOTOASK_TEAMS_TENANT`         | teams source       | Directory (tenant) id of the app registration. |
| `WHOTOASK_TEAMS_CLIENT_ID`      | teams source       | Application (client) id of the app registration. |
| `WHOTOASK_TEAMS_REFRESH_TOKEN`  | teams source       | The sign-in. `connect teams` keeps it in the keychain and renews it on every run. Set in the environment, it is used and never written back, so sign in again within 90 days. |
| `WHOTOASK_TEAMS_AUTHORITY`      | teams source       | Microsoft sign-in root for a national cloud. Defaults to `https://login.microsoftonline.com`. |
| `WHOTOASK_ANTHROPIC_KEY`        | llm anthropic provider | Claude API key.                       |
| `WHOTOASK_OPENAI_KEY`           | llm openai provider    | OpenAI-compatible API key.            |
| `WHOTOASK_GEMINI_KEY`           | llm gemini provider    | Gemini API key.                       |
| `WHOTOASK_SERVE_TOKEN`          | serve, demo        | Bearer token; required to bind beyond localhost. The simulated demo ignores it. |
| `WHOTOASK_POLICY_FILE`          | all commands       | Extra policy file; a locked `/etc/whotoask/policy.json` overrides it. |
| `WHOTOASK_INDEX_KEY`            | index encryption   | Base64 32-byte key that enables at-rest encryption. |
| `WHOTOASK_INDEX_PASSPHRASE`     | index encryption   | Passphrase for at-rest encryption; prompted if unset on a terminal. |
| `WHOTOASK_NOW`                  | all commands       | Pins the clock to one RFC 3339 time, e.g. `2026-11-01T12:00:00Z`, for reproducible output in tests and benchmarks. An unparseable value is an error. |

## Identity aliases

Handles that clearly belong to one person join automatically: a handle-only
identifier such as `codeowners:carol-lee` or `github:carollee` merges with the
one person whose name or email local-part flattens to the same string, so
Carol Lee, carol-lee, and carol.lee@example.com stay one entry. A handle matching
nobody, or matching more than one person, stays separate.

An alias file joins the rest, when neither email nor name can. The file maps
a canonical identifier to its aliases:

    {"angela.malone@example.com": ["github:angela-malone", "codeowners:angela-malone"]}

Pass it once with `index --aliases`; the mapping persists in the index and
joins entries indexed before the file existed. Joined identifiers appear in
answers under `identities`. See `examples/aliases.json`.

## What counts as a subject

A subject is something a source stated: a label, a component, a whole directory,
a CODEOWNERS path. A directory called `data_grand_lyon` is one integration, not
four, so the words inside a compound name are searchable without being subjects
of their own. A word that does name a directory somewhere keeps its standing
wherever else it appears. Those are what risk, ownership, and the connections between
subjects are computed over.

Text is mined too, so a question asked in somebody's own words still finds the
right person even when nothing was ever labeled. Those words stay searchable and
are not treated as subjects on their own. A single ordinary word appearing in
several sources is not corroboration, it is just a common word: on a real issue
tracker read alongside its wiki, that reading promoted seven and a half thousand
words to subjects, and they were "appearing", "avoiding", "overkill", and
"work". A mined phrase of more than one word does earn its place, since naming
two words together is how people name things: state-store, interactive-query,
jwt-bearer. It has to read as a name, though. No part of it may be grammar,
which is what separates state-store from "should have" and "during rebalance",
and no part may start with a digit, which is what a ticket reference looks like.

What a source states is taken as stated. If a tracker labels its tickets
`kip-1076`, that is a subject the project has, and whotoask reports it rather than
deciding which of your labels are real ones.

## How results are ordered

Keyword scores weight rarer query terms higher, then cap and saturate each
term's accumulated weight, so repeating a word in chat all day cannot place
someone above the person with the explicit topic, title, or ownership signal. People with
far more indexed text than average are further discounted for verbosity, though
only mildly, for a measured reason: the people who own the most of an
organization are also the people who appear in the most of it, and discounting
them heavily for that hands their own subjects to whoever passed through once.
Removing the discount is worse again, since then whoever appears most often
wins everything. The discount comes off a person's weight on the subject before
that weight is compressed, so it costs the same share however much work stands
behind it, and never more than 1.75 times. Recency decay and feedback votes
then scale the result.

How often somebody touched a subject counts one for one at first and
logarithmically after that, so an owner with three hundred commits in an area
is listed above somebody with four, while no single subject can run away with a
person's whole profile.

Both of those are tuned against real repositories rather than by taste. The
measure is a project's own CODEOWNERS file: index only its commit history, hold
the ownership file out, and ask whotoask who to ask about each area. The labels are
written by that project's maintainers, so the answer is not graded by us.

A topic reason can note that the person's record on it has no recent activity.
Being the lead on record is not the same as still being in it: measured against
a real repository, the lead on record of two subjects in five had already
stopped touching them, and such a lead was less than half as likely to still
hold the subject six months on. The note appears when every source that dates the
person's work on the subject dates it more than 180 days ago. A source that holds
the subject without a date, such as CODEOWNERS or an on-call, claims nothing
either way and keeps the note from being said.

A term that matches nothing falls back to fuzzy matching: the closest indexed
term within one edit (words of four letters and up) or two edits (nine letters and
up, and two swapped letters count as two) scores instead, at a penalty per edit so an exact match is always listed above a
corrected one. A corrected term says so in the reasons and names what it
was read as, e.g. `terraform (topic, read for "terrafrom")`, so a lucky save can
be told from a wrong guess. A synonym the question brings in is matched as it is,
never corrected.

## Recency

Dated work loses half its weight per half-life, 180 days by default, so today's
owner is listed above one from years ago. Each subject decays from the latest
activity on that subject, not from the person's latest activity anywhere, so a
commit to one area does not freshen years-old work in another. An index built
before 3.0.0 keeps per-person dating until each source is read again with
`--full`. Tune with `--half-life-days` at index time; `0` disables decay.
Undated sources (org chart, CODEOWNERS, on-call) describe the present and never
decay.

## Policy

The egress policy decides what whotoask may send to a model. `strict` (default)
permits nothing beyond a local model server; non-local `--ollama-url` and
`--openai-url` values and the cloud providers count as egress and are refused.
`redacted` permits only the known provider hosts (`api.anthropic.com`,
`api.openai.com`, `generativelanguage.googleapis.com`) and strips identifiers:
the question goes out as typed,
people leave as numbered roles (title, team, and the words of the question they
matched, with people in the index named in a title or team replaced by `[name]`),
channels leave as numbers with only those words and no names or topics, the model returns numbers, and
the summary is written locally. `open` sends full candidate detail to any
host. The policy does not gate indexing, which talks only to the sources you
name with your tokens when you run `whotoask index`, or the bot posting answers
back to your Slack workspace.

An organization can also pin `"private_channels": "deny"` to keep private
channels out of the index, and `"archive": "deny"` to forbid keeping the words
of any conversation, whatever flags a user passes.

An organization can pin the policy with a locked file. A locked
`/etc/whotoask/policy.json` always wins: `WHOTOASK_POLICY_FILE` and `--policy` are
then ignored. The lock constrains the installed binary for regular users; it
is not a security boundary against an administrator. Private-channel ingest
can be denied the same way. See `examples/policy.json`.

## App core

The `core` package is the surface the Mac and iPhone apps call, bound with
`gomobile bind ./core` as the WhoToAskCore framework. Calls take strings and
integers and return the same JSON `--json` prints, or an error.

The host supplies every secret. `Open(dir, key)` takes the base64 index key
from `whotoask vault keygen`, or empty for a plain index. Source tokens come
from a `Secrets` the host sets with `SetSecrets`: one method, `Get(name)`,
returning the secret stored under an environment variable name such as
`WHOTOASK_JIRA_TOKEN`, or empty when unset. Without one, every token reads as
empty. The core never reads the environment or a keychain, and `make
core-deps` fails the build when it links the command line or a keychain
package.

A person read from the Slack API carries `links` in the profile JSON: a
`slack://user?team=<workspace id>&id=<user id>` link per workspace that opens
a direct message with them in the Slack app, sorted. The field is absent for
anyone with no Slack identity, and for a Slack export, which has no workspace
id. When `auth.test` fails during an index, the read goes on without links
and logs that they are unavailable; the next index that reaches it adds them.

`ChangesSince(sinceUnix)` merges the change log entries written after
`sinceUnix` into `{"as_of", "entries", "changes"}`: the newest counted run's
time, how many runs it merged, and the people, teams, and channels that joined
or left, where a later run wins over an earlier one for the same name. Zero
means the whole log. The app keeps its own last-look time.

A directory with no index yet, or none at all, opens unbuilt. Questions return
a "no index yet" error, `Status` reports zero counts and no build time, and
`Index` or `Refresh` builds the index.

`Index(source, flags, nowUnix, offline)` reads one source and merges it into the index.
`flags` holds the flags `whotoask index` takes, one argument per line, so a
path with a space needs no quoting: `--repo-path`, then the path on the next
line, or `--file=/path/people.csv` on one. Every run merges, so to start over
call `Wipe` and index again. `--policy` is refused, since the core runs only
under the strict policy, and so is a source that would read standard input.
The run is recorded in `refresh.json` the way the command line records it,
and the answer is `{"source", "scope", "log"}`, the log being the last 64 KiB
of progress output. `offline` says the host had no network when the run
started. A failure that would stop the source's recorded runs too, such as a
rejected token or a host that cannot be reached, is saved on each of them.

`Refresh(sources, nowUnix, onItsOwn, offline)` replays every recorded run of the comma-separated
sources, or of all of them when `sources` is empty. One run failing, such as
on an expired token, does not stop the others: the answer is `{"ok",
"results", "log"}`, each result naming its source, scope, time, and error,
and `ok` is false when any failed. A run whose source is read at most once a day and
was read since is listed in `held`, with its source, scope, and when it is read
again, and has no result. `onItsOwn` says no person asked for the run,
and `offline` that the host had no network when it started. The call returns an error only when nothing
could run, such as when nothing was ever indexed. Questions asked while either
call runs answer from the index as it was until the new one is loaded.

`Wipe(dir)` is a function, not a handle method, so a lost key never blocks
it. It deletes the files `whotoask wipe` deletes and then the directory when it
is left empty, and returns `{"removed": [...]}`. Credentials in the app's own
Keychain are the app's to delete. `ClearIndex(dir, key)` deletes what `Wipe`
deletes except the exclusion list, and returns `removed`, `excluded`, how many
people the list keeps out, and `list_lost`, true when the key could not open the
list and it was deleted too.

| Call                             | Returns                                                     |
| -------------------------------- | ----------------------------------------------------------- |
| `Open(dir, key)`                 | A handle on the data directory, or an error naming the key. |
| `Handle.SetSecrets(s)`           | Nothing. Sets where source tokens are read from.            |
| `Handle.Ask(q, limit)`           | The `ask --json` answer, keyword order only.                |
| `Handle.Search(q, limit)`        | The `search --json` results.                                |
| `Handle.Person(id)`              | The full profile of one person, as JSON, with `links`.      |
| `Handle.Recall(q, limit)`        | The `recall --json` answer for your own record, refused when none is tied. |
| `Handle.Status(nowUnix)`         | Counts, seal state, and index age at the host's clock.      |
| `Handle.ChangesSince(sinceUnix)` | Who and what joined or left after the host's last look.     |
| `Handle.Index(src, flags, now)`  | The source, its refresh scope, and the progress log.        |
| `Handle.Refresh(srcs, now)`      | Each replayed run with its result, and the progress log.    |
| `Wipe(dir)`                      | The files it removed from the data directory.               |
| `ClearIndex(dir, key)`           | The files it removed, and how many people stay kept out.    |

## Files

Everything lives under `--data-dir` (default `~/.whotoask`):

| File            | What it holds                                                                    |
| --------------- | -------------------------------------------------------------------------------- |
| `index.json`    | The graph, channel topics, search terms, embeddings, aliases, and the half-life its weights were worked out with. No message text. |
| `feedback.json` | Votes and the queries behind them, kept apart so they survive re-indexing. Encrypted with the same key as the index. |
| `changes.json`  | Who and what joined or left in each of the last 100 index runs that changed anything, stamped with the run's time. A first index logs nothing. Encrypted with the same key as the index. |
| `episodes.json` | Past conversations: who took part, where, when, the link back, and matched terms. Written by `whotoask index --episodes`, and by `whotoask connect`, which records conversations as a matter of course. Holds the words themselves only after an `--archive` index. Encrypted with the same key as the index. |
| `index.sources.json` | The per-source records the index was built from, redacted to stemmed terms, so a `--merge` rebuilds without re-reading every source. Encrypted with the same key as the index. |
| `index.state.json` | Where each source's last read stopped, for each scope and for each channel or repository within it, so a `--merge` fetches only what changed. Encrypted with the same key as the index. |
| `refresh.json` | The flags each source and scope was last indexed with, when each last ran, why its last try failed, and whether the source is marked as failed, so a refresh replays them. Encrypted with the same key as the index. |
| `excluded.json` | The people `forget` removed, as HMAC-SHA256 hashes of each identifier and of their full name under a random per-install salt, so every index leaves them out. Encrypted with the same key as the index. |
| `self.json` | Which record in the index is yours: the person a GitHub, Jira, or Confluence token named on its last index run, and any record picked by hand in the app, with when. Encrypted with the same key as the index. |
| `stale.json` | The subjects you marked out of date in the app, each with when. It holds subject names only, and only that subject's own page reads it. No ranking, count, command, or export does. Encrypted with the same key as the index. |
| `saved.json` | Your pins, saved asks, and pages from the app. Subject and channel names and questions only, never a person. Encrypted with the same key as the index. |
| `history.json` | Questions you asked in the app, each with when, unless History is off. A question that holds a person's name is not kept. A first name of one or two letters on its own is not recognized. Encrypted with the same key as the index. |
| `hosts.json` | The hosts each source contacted in its last 30 runs: the source, when each run started, and each host by name, marked failed when no request to it got an answer. No path, query, port, token, or anything a host sent back. Encrypted with the same key as the index. |
