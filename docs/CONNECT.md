# Connect your tools

A copy-paste recipe for every source WhoToAsk can read. Each one is self-contained:
what you get, the exact credential to create, the command to run, how to verify it
worked, and the fixes for the errors you are most likely to hit.

New to WhoToAsk? Read [GETTING_STARTED.md](GETTING_STARTED.md) first for the big
picture, then come back here to wire in each tool.

## The pattern

Every source works the same way. You index it, then you ask.

    whotoask index --source SOURCE [scope flags] --merge
    whotoask ask "who owns billing retries"

Three things hold for all of them:

- **`--merge` adds a source onto what you already have.** Leave it off only on the
  first source, when you want a clean index. People join across every source by
  email, so one human stays one entry.
- **Credentials are read only from the environment, never a flag.** Nothing is
  logged, and no token is written to disk. The index itself lives at
  `~/.whotoask/index.json`, created readable only by you (mode `0600`), and is never
  uploaded. Everything WhoToAsk learns about your coworkers stays on your machine,
  so you can wire it into work tools and keep that data private. Encrypt the index
  at rest with a key; see [PRIVACY.md](PRIVACY.md).
- **Verify the same way every time.** After any index, run a `whotoask ask` and look
  for the people you expect. `whotoask serve` opens the same data in a browser.

A good order is org chart first, then everything else merged on top:

    whotoask index --source org-csv --file people.csv
    whotoask index --source slack --merge
    whotoask index --source github --github-org your-org --merge

## The guided way: `whotoask connect`

Rather be walked through it? `whotoask connect` is an interactive wizard that does
everything on this page for you, one source at a time. It explains the source,
shows how to create the credential, reads the token without echoing it, validates
it against the API before indexing, runs the first index, and prints the `export`
line to save.

    whotoask connect            # menu of every source, marked configured or not
    whotoask connect slack      # set up one source
    whotoask connect --status   # report what is configured, without prompting

connect keeps the same privacy promise as everything else. The token you type is
held in memory for that one run and never logged. To keep it for later, connect
offers to store it in your OS keychain, the encrypted secret store your other
credentials live in, so future runs read it with no environment variable set.
Decline and it prints the `export` line for your shell profile instead. Either
way it never edits your dotfiles. An environment variable, when set, always wins
over the keychain, so a one-off run can override a stored value. connect needs a
terminal, so scripts and CI keep setting the variables and using `whotoask index`
directly.

The rest of this page is the reference connect automates, and the copy-paste path
for when you would rather not use the wizard.

## No credentials needed

Start here. These read files or local clones and need no tokens.

### Org chart (CSV)

What you get: the backbone of the graph. Names, titles, teams, and topics that
every other source joins onto by email.

    whotoask index --source org-csv --file people.csv

The CSV needs a header row. Column order does not matter and names are matched
loosely, so `Job Title` and `role` both map to title. A minimal file:

    name,email,title,team,topics
    Angela Malone,angela@example.com,Staff Engineer,Payments,billing;retries

Recognized columns: `name`, `email`, `title`, `team`, `org`, `manager`, and
`topics` (semicolon-separated). A row needs at least a name or an email. See the
full column table in [GETTING_STARTED.md](GETTING_STARTED.md#index-your-own-org-chart).

Verify:

    whotoask ask --pretty "who do I talk to about billing retries"

### CODEOWNERS

What you get: who owns which paths, straight from a repository's CODEOWNERS file.

    whotoask index --source codeowners --file ~/src/your-repo --merge

Point `--file` at a repo root or directly at a CODEOWNERS file. Owners that are
GitHub handles join real people through the [alias file](REFERENCE.md#identity-aliases).

### Git history

What you get: who actually commits to what. Reads local clones directly, so it
works for any repo you can clone, including ones with no CODEOWNERS.

    whotoask index --source git --repo-path ~/src/billing --repo-path ~/src/infra --merge

Each author gets the topics of the paths they touch, weighted by how often. Authors
join other sources by their commit email. Bot accounts like dependabot are skipped.
`--git-since-days` bounds the window (default 365) and `--max-commits` caps each repo
(default 2000).

### Slack export (zip)

What you get: everything the live Slack connector reads, from the export zip a
workspace admin downloads at Settings, Import/Export Data. No token, no bot, no
network. This is also the path for indexing a data-room export you were handed.

    whotoask index --source slack-export --file export.zip --episodes --merge

Point `--file` at the zip itself or a folder it was unzipped into. Public
channels are read by default. Pass `--include-private` to read the private
channels a corporate export contains; direct and group messages are never
read, and the run names whatever it skipped. Standard exports omit member
emails unless the admin enabled them, and without emails Slack activity will
not merge with the same people from other sources.

## JSON import  ·  anything else

Any system that can emit JSON can feed WhoToAsk without a dedicated connector.
Produce a JSON array of records and pipe it in:

    curl -s "$CATALOG/people" \
      | jq '[.items[] | {name, email, title, team}]' \
      | whotoask index --source json --file - --merge

Each object may set name, email, title, team, org, manager, topics, and a source
label. It needs no credentials.

## Slack (index)  ·  5 minutes

What you get: the strongest single source. Which channels exist, what they are
about, and who is active on each topic.

**1. Create the app.** Go to https://api.slack.com/apps, choose **Create New App**,
then **From scratch**, and pick your workspace.

**2. Add bot scopes.** Open **OAuth & Permissions**. Under **Bot Token Scopes** add:

    channels:read      channels:history      users:read      users:read.email

To index private channels too, also add `groups:read` and `groups:history`.

**3. Install and copy the token.** Click **Install to Workspace**, then copy the
**Bot User OAuth Token**. It starts with `xoxb-`.

**4. Invite the app.** In each public channel it should read, type `/invite` and pick
your app. An app reads only the channels it is in.

**5. Connect:**

    export WHOTOASK_SLACK_TOKEN=xoxb-your-token
    whotoask index --source slack --merge

Channels the app is not in are skipped with a warning, never fatal.

Tune the depth (defaults: public channels, last 180 days, 5000 messages per channel):

    whotoask index --source slack --merge --since-days 90 --max-messages 2000
    whotoask index --source slack --merge --include-private

Verify:

    whotoask ask "who owns billing retries"

Common fixes:

| Error                              | Fix                                                  |
| ---------------------------------- | ---------------------------------------------------- |
| `api error: invalid_auth`          | Token is wrong or missing a scope. Recreate it with the four scopes above and re-export. |
| A channel you expected is missing  | In that channel, type `/invite` and pick your app. |
| Private channels not showing       | Add `groups:read` + `groups:history`, then `--include-private`. Denied if org policy pins `private_channels: deny`. |

## GitHub  ·  5 minutes

What you get: contributors, PR authors, reviewers, assignees, labels and titles,
issues, repo topics, and CODEOWNERS, weighted by how much each person works on a topic.

**1. Create a token.** Go to https://github.com/settings/tokens. A fine-grained token
with read-only access is the safest choice: choose the repositories WhoToAsk may read and
give it **Read-only** on **Contents**, **Metadata**, **Pull requests**, and **Issues**. A
classic token works too, but its `repo` scope can also write. Copy it (`github_pat_...`
or `ghp_...`).

**2. Connect** a single repo, or a whole org:

    export WHOTOASK_GITHUB_TOKEN=ghp_your-token
    whotoask index --source github --repo your-org/your-repo --merge
    whotoask index --source github --github-org your-org --github-emails --merge

`--repo` is repeatable. `--github-org` indexes every repo in the org; cap it with
`--max-repos N`. `--github-emails` resolves user emails so GitHub people merge with
Slack and the org chart.

Verify:

    whotoask ask "who do I talk to about the payments service"

Common fixes:

| Error                    | Fix                                                          |
| ------------------------ | ------------------------------------------------------------ |
| `401` / `Bad credentials`| Token is wrong or expired. Recreate and re-export.           |
| `404` on a private repo  | Token lacks read access to it. Add the repo (fine-grained) or the `repo` scope (classic). |
| People show as handles   | Add `--github-emails`, or join handles with an [alias file](REFERENCE.md#identity-aliases). |

## Jira  ·  5 minutes

What you get: issue assignees and reporters, weighted by components, labels, summary
words, and project.

**1. Create an API token.** Go to https://id.atlassian.com/manage-profile/security/api-tokens,
choose **Create API token**, not the one with scopes, and copy it. The same token works for
Confluence.

**2. Connect.** Jira uses your site URL, your account email, and the token:

    export WHOTOASK_JIRA_URL=https://your-site.atlassian.net
    export WHOTOASK_JIRA_EMAIL=you@example.com
    export WHOTOASK_JIRA_TOKEN=your-api-token
    whotoask index --source jira --jira-project SEC --jira-project OPS --merge

`--jira-project` is repeatable. For anything more specific, use `--jira-jql` with a
raw JQL query. `--max-issues` caps how many issues are read (default 1000).

**Server and Data Center** use a personal access token from your own site. In Jira, open your
profile picture, then **Profile**, open **Personal Access Tokens**, and create one. If you don't
see Personal Access Tokens, ask your Jira admin. It needs no email:

    export WHOTOASK_JIRA_URL=https://jira.company.com
    export WHOTOASK_JIRA_TOKEN=your-personal-access-token
    whotoask index --source jira --jira-server --jira-project SEC --merge

Verify:

    whotoask ask "who works on the OPS project"

Common fixes:

| Error                    | Fix                                                          |
| ------------------------ | ------------------------------------------------------------ |
| `401` / `403`            | Check `WHOTOASK_JIRA_EMAIL` matches the account that owns the token, and the URL is the site alone. `whotoask connect` and the Mac app cut a pasted .atlassian.net page address back to the site. |
| No people returned       | The project key is wrong or you lack access. Confirm the key in Jira and try `--jira-jql`. |

## Confluence  ·  2 minutes (if Jira is already set up)

What you get: page creators and last editors, weighted by labels, title words, and space.

Confluence uses the **same Atlassian site and token as Jira**, so if you set up Jira
above, the credentials already work:

    whotoask index --source confluence --confluence-space ENG --confluence-space OPS --merge

To use a different site or token, set the Confluence-specific variables (they fall
back to the Jira ones when unset):

    export WHOTOASK_CONFLUENCE_URL=https://your-site.atlassian.net
    export WHOTOASK_CONFLUENCE_EMAIL=you@example.com
    export WHOTOASK_CONFLUENCE_TOKEN=your-api-token

On **Server and Data Center** one token does not cover both. Make a personal access token in
Confluence the same way as in Jira, set the Confluence URL and token, and add
`--confluence-server`.

`--confluence-space` is repeatable. Use `--confluence-cql` for a raw CQL query, and
`--max-pages` to cap pages read (default 2000).

Verify:

    whotoask ask "who wrote the onboarding docs"

## PagerDuty  ·  2 minutes

What you get: every service and the people currently on call, so each on-call person
gets the topics of the services they answer for. This source describes the present,
so it never decays.

**1. Create a key.** An account admin can make a read-only one. In PagerDuty, open
**Integrations**, then **API Access Keys**, create a key, and tick **Read-only**.

**2. Connect:**

    export WHOTOASK_PAGERDUTY_TOKEN=your-api-token
    whotoask index --source pagerduty --merge

Verify:

    whotoask ask "who is on call for search"

## Matters (billing or practice-management CSV)  ·  2 minutes

What you get: who billed time to which matter, in which practice area, doing
what. Billing narratives are the richest record of work a professional-
services firm has: people describe their own work, per matter, dated. Every
practice-management and billing system exports this as CSV, so no API
integration is needed.

**1. Export time entries.** Any range works; the last year or two is plenty.
Recognized columns, matched case-insensitively in any order: timekeeper email,
timekeeper or attorney name, matter, practice area, narrative, date.

**2. Connect:**

    whotoask index --source matters --file time-entries.csv --merge

Try it on the sample first:

    whotoask index --source matters --file examples/matters.csv --data-dir ~/whotoask-sample

Practice areas and matter names count as stated subjects. Narrative words are
mined and only corroborate. Entries from the last 180 days feed recency, so
current work is listed above history.

## Microsoft Graph (org chart)  ·  2 minutes

What you get: the live org chart, every person and their reporting line, read from
Microsoft Graph (Entra ID). It is the org-chart source that stays current without
re-exporting a CSV.

**1. Get a token.** Obtain a bearer token that can read `User.Read.All`.

**2. Connect:**

    whotoask connect graph

Or by hand:

    export WHOTOASK_GRAPH_TOKEN=your-graph-token
    whotoask index --source graph --merge

For a sovereign or national cloud, point `WHOTOASK_GRAPH_URL` at that tenant's Graph
root.

## Slack bot  ·  let your team ask from Slack

Once the index is built, run the bot so teammates can ask WhoToAsk in Slack directly,
by mentioning it, sending a direct message, or using `/whotoask`. This is separate from
indexing Slack: it needs a few more scopes on the same app.

**1. Add bot scopes.** On top of the read scopes above, add:

    chat:write      app_mentions:read      im:history      im:read

**2. Subscribe to events.** Under **Event Subscriptions**, subscribe the bot to
`app_mention` and `message.im`.

**3. Add the slash command (optional).** Under **Slash Commands**, create `/whotoask`.
Over Socket Mode the request URL can be any placeholder; over the Events API, point it
at `https://your-host/slack/commands`.

**4. Run it.** Pick a transport.

Socket Mode needs no public URL, best for a laptop or internal host. Enable Socket
Mode, create an app-level token (`xapp-`) with the `connections:write` scope, then:

    export WHOTOASK_SLACK_TOKEN=xoxb-...
    export WHOTOASK_SLACK_APP_TOKEN=xapp-...
    whotoask bot --transport socket

Events API serves a public HTTP endpoint, best for a hosted deployment. Point the
Slack request URL at `https://your-host/slack/events`, then:

    export WHOTOASK_SLACK_TOKEN=xoxb-...
    export WHOTOASK_SLACK_SIGNING_SECRET=...
    whotoask bot --transport events --addr 0.0.0.0:8766

In Slack, `--llm` or `--keyword` at the end of a message picks the mode for that one
answer. See [GETTING_STARTED.md](GETTING_STARTED.md#slack-bot) for the answer-mode and
rate-limit details.

## Microsoft Teams  ·  10 minutes

What you get: the channels of the teams you belong to, what they are about, and
who is active on each topic, read the way Slack is read. Chats, files, and who
belongs to a team are never read.

WhoToAsk reads Teams as you, through an app registration your own organization
makes. No client secret is created, and nothing goes through a WhoToAsk server.

**1. Register the app.** An admin does steps 1 to 5 once per organization, as a
Cloud Application Administrator or higher. In the Microsoft Entra admin center,
open **App registrations**, then **New registration**. Name it `WhoToAsk`. Under
**Supported account types** choose **Single tenant only**. If you look for the
registration later, it is under **All applications**.

**2. Add the redirect URIs.** Open **Authentication**, **Add Redirect URI**,
**Mobile and desktop applications**. Add two redirect URIs, one at a time, spelled
exactly: `http://localhost` for the command line, and
`msauth.com.dcadolph.whotoask://auth` for the Mac app. Microsoft may list the
second under **iOS / macOS**, which works the same. Leave **Allow public client
flows** off.

**3. Add the permissions.** Open **API permissions**, **Add a permission**,
**Microsoft Graph**, **Delegated permissions**. Add these six:

    offline_access      User.Read      Team.ReadBasic.All
    Channel.ReadBasic.All      ChannelMessage.Read.All      User.ReadBasic.All

**4. Grant consent.** Select **Grant admin consent for** your organization.
`ChannelMessage.Read.All` needs an admin, so no one can sign in until this is done.
After it, any member signs in with no consent prompt.

**5. Copy the ids.** From **Overview**, copy the **Application (client) ID** and
the **Directory (tenant) ID**.

**6. Connect:**

    whotoask connect teams

It asks for the two ids, opens your browser to sign in to Microsoft, and keeps the
sign-in in your OS keychain. Run it on the machine that has your browser: the
sign-in comes back to a listener on that machine, so it does not work over SSH.
The sign-in is never printed and gets no `export` line. Decline the keychain and
it lasts for that one run.

Each run renews the sign-in, and one that is not used for 90 days runs out. After
that, run `whotoask connect teams` again. To take the access away, remove the
WhoToAsk app at https://myapps.microsoft.com or have an admin delete the
registration.

Tune the depth (defaults: standard channels, last 180 days, 5000 messages per channel):

    whotoask index --source teams --merge --since-days 90 --max-messages 2000
    whotoask index --source teams --merge --include-private

A refresh reads Teams at most once a day, since Microsoft allows one check a day.
`whotoask index --source teams --merge` always reads.

Verify:

    whotoask ask "who owns billing retries"
    whotoask status

`whotoask status` lists the Microsoft sign-in host and the Graph host under `teams`.

Common fixes:

| Error                                         | Fix                                                                                     |
| --------------------------------------------- | --------------------------------------------------------------------------------------- |
| `AADSTS65001`, consent required               | An admin has not granted consent. Step 4.                                               |
| `AADSTS50011`, redirect URI mismatch          | Add both redirect URIs of step 2, spelled exactly.                                      |
| `AADSTS700016`, application not found         | The client id or the tenant id is wrong.                                                |
| `AADSTS53003`, blocked by Conditional Access  | Your organization's policy blocks the sign-in. Ask your admin.                          |
| A team you expected is missing                | The person who signed in is not a member of it.                                         |
| Private or shared channels are missing        | Add `--include-private`. Denied if org policy pins `private_channels: deny`.             |
| "read less than a day ago"                    | A refresh reads Teams once a day. `whotoask index --source teams --merge` reads it now. |

Someone whose Microsoft account was removed before Teams was first read cannot be tied to their org chart entry by Teams alone, and an org chart read from Microsoft Graph while their account still existed ties them by id.

There is no Teams bot. The Slack bot and the web UI cover the same ask-from-chat need.

## Connect everything

A full internal setup, org chart first, then every tool merged onto it:

    export WHOTOASK_SLACK_TOKEN=xoxb-...
    export WHOTOASK_GITHUB_TOKEN=ghp_...
    export WHOTOASK_JIRA_URL=https://your-site.atlassian.net
    export WHOTOASK_JIRA_EMAIL=you@example.com
    export WHOTOASK_JIRA_TOKEN=...
    export WHOTOASK_PAGERDUTY_TOKEN=...
    whotoask connect teams   # signs in to Microsoft Teams once, kept in the keychain

    whotoask index --source org-csv --file people.csv
    whotoask index --source slack      --merge
    whotoask index --source teams      --merge
    whotoask index --source github     --github-org your-org --github-emails --merge
    whotoask index --source jira       --jira-project ENG --merge
    whotoask index --source confluence --confluence-space ENG --merge
    whotoask index --source pagerduty  --merge
    whotoask index --source git        --repo-path ~/src/billing --merge

    whotoask ask "who do I talk to about the billing service"
    whotoask serve

Each run prints what joined and left since the last index, like `+3 people, -1 people,
+1 channels`. Re-running any single source with `--merge` refreshes just that slice.

## Where to go next

- [REFERENCE.md](REFERENCE.md): every command, flag, and environment variable.
- [GETTING_STARTED.md](GETTING_STARTED.md): the narrative walkthrough, ask modes,
  the web UI, MCP, and organization policy.
- Joining one person across sources: [identity aliases](REFERENCE.md#identity-aliases).
