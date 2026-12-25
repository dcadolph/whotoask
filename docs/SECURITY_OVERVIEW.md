# Security overview

This page is for a security team deciding whether WhoToAsk can run at their company. It
describes how the tool is built and points to the detail elsewhere. [Privacy and
encryption](PRIVACY.md) lists every file WhoToAsk writes and what each one holds.

## The short version

- WhoToAsk runs on the person's own machine. There is no WhoToAsk account and no WhoToAsk
  server. The seller holds no customer data, because none is ever sent to the seller.
- It reads each source with credentials the person supplies and sees only what those can
  see. For Slack that is a bot token, which sees the public channels the app is invited to.
- With no AI model turned on, asking a question makes no network request at all, and a test
  in the repository proves it.
- An organization can pin what may reach a model, and whether private channels and message
  text may be read, in a locked file that user flags cannot loosen.
- Every release is signed, and every archive carries build provenance you can check.

## Where data lives

The command line tool keeps its files in `~/.whotoask`, each created readable only by its
owner (mode `0600`). The Mac app keeps them in its own sandbox container, under
`Application Support/whotoask`. Nothing in either place is uploaded.

The index holds people, teams, channels, and the words each person's work matched on. It does
not hold message text. Message text is kept only when someone runs the command line tool with
`--archive`, which refuses to run without an encryption key and can be forbidden for every
user on a machine by the policy file.

**Encryption at rest.** The Mac app seals what it writes with AES-256-GCM, under a key it
makes on first run and keeps in the macOS keychain. Only the time a sample company was loaded
and the app's settings stay plain. The command line tool seals its files the
same way once a key or passphrase is set. A passphrase is stretched with Argon2id. Without a
key, its files rely on file permissions alone.

## Network traffic

WhoToAsk contacts three kinds of host, and nothing else.

| Contact                | When                                                         |
| ---------------------- | ------------------------------------------------------------ |
| Your sources           | While indexing, while `connect` checks a credential, and while signing in to Microsoft Teams. Only the sources you name, with your own credentials. |
| A model provider       | Only when someone turns a model on, and only as the policy allows. |
| Your Slack workspace   | Only when the Slack bot runs, to post its answers.           |

With no model set, asking makes no request, and neither does indexing a local file such as an
org chart or a Slack export. A test in the suite runs both while refusing every request the
process tries to make.

**Host log.** Every index run records which hosts each source contacted, for the last 30 runs
of each source. The log never holds a path, a query, a token, or anything a host sent back.
`whotoask status` and the app's Sources and data page show it.

## Credentials and source access

Credentials are read from the OS keychain or the environment, never from a command line flag,
and are never logged. Credentials that people pasted into messages or tickets are replaced
with `[redacted]` before anything reaches the index.

| Source             | How it signs in                                               |
| ------------------ | ------------------------------------------------------------- |
| Microsoft Teams    | Delegated sign-in through an app registration your own organization creates in Entra ID, with admin consent. The refresh token stays in the keychain. |
| Slack              | A bot token from a Slack app your workspace installs, with read scopes. Private channels need extra scopes and a flag. |
| GitHub             | A token. A fine-grained token needs read-only access.         |
| Jira, Confluence   | An API token for the person's own account.                    |
| PagerDuty          | A read-only API key.                                          |
| Microsoft Graph    | A bearer token that can read `User.Read.All`, for the org chart. |
| Git, CODEOWNERS, CSV | Local files. No network.                                    |

[Connecting sources](CONNECT.md) lists the exact scopes for each.

## Model policy

Answers are computed on the machine by default. A model is used only when someone turns one
on, and the egress policy decides what it may see.

| Mode       | What leaves the machine                                              |
| ---------- | -------------------------------------------------------------------- |
| `strict`   | Nothing. Only the keyword engine and a local model. The default.     |
| `redacted` | The question as typed and numbered candidates described by title, team, and the words of the question they matched. Never emails, channel names, or message text, and people in the index named in a title or team name are replaced with `[name]`. |
| `open`     | Full candidate detail, to a model the team chooses.                  |

A locked `/etc/whotoask/policy.json` pins the mode, and can also deny private channels, the
message archive, and the feedback bundle. User flags and environment variables cannot loosen
it. It binds regular users of the command line tool. It is not a boundary against an
administrator of the machine. See [the sample policy](../examples/policy.json).

The Mac app needs no policy file. It never sends anything to a model, never reads private
channels, and never keeps message text.

## The shared web server

`whotoask serve` can run for a team, for example in Docker inside your own network. It refuses
to listen beyond the local machine without a token, and every request must carry it. Use a
long random value. One token cannot tell two people apart, so features that answer about the person asking
stay off on a shared server. The token guards access, not transport, so put TLS in front of
it. [Deploying](DEPLOY.md) has the details.

## Removing data

- `whotoask forget <email or name>` removes one person's records from everything stored and
  keeps them out of later index runs. What other people wrote stays and can still name them,
  such as a channel's topic. The app's Remove Me from This Index button does the same for
  your own record.
- `whotoask wipe` deletes every file WhoToAsk wrote and every credential it saved in the
  keychain.

## Releases

- Release checksums are signed with Sigstore keyless signing from the release workflow.
- Every archive carries SLSA build provenance, checkable with `gh attestation verify`.
- The Mac app is signed with a Developer ID and notarized by Apple.

The [README](../README.md) has the commands to check a download.

## The website

whotoask.app counts page views on the server as each page is sent: the page, the linking
site, the country, and whether a browser or a program asked. It runs no script, sets no cookie, and keeps no IP
address. The app and the command line tool send nothing to the website.

## What WhoToAsk is not for

WhoToAsk shows who has a record of work on a subject. It is not a measure of anyone, and it
must not be used in performance reviews, pay, discipline, or layoffs. Nothing in it records
who asked about whom for anyone else to see.
