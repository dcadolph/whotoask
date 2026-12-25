# Apps

The Mac and iPhone apps call the Go core in `core/` through gomobile, bound as the
`WhoToAskCore` framework. The core takes every secret from the host: the index key is an
argument to `CoreOpen`, and source tokens come through a `CoreSecrets` the host sets on the
handle. `make core-deps` fails if the core ever links the command line or a keychain.

## Layout

`mac/` is one Swift package. `WhoToAskKit` is the library both apps share: the Keychain,
security-scoped bookmarks, the `CoreSecrets` that reads the Keychain, and `Core`, which
runs every core call off the main thread and decodes its JSON into Swift types. `Host` is
the test host below. `WhoToAsk` is the Mac app. The `WhoToAskKitTests` decode one saved
answer per core call from `core/testdata/swift`, which the Go test `TestSwiftFixtures`
writes and checks, so a field renamed in Go fails in Go first and then in Swift:

```sh
go test ./core -run TestSwiftFixtures -update-swift
make -C mac test
```

The two apps share nothing at run time. Each keeps its Keychain items under its own bundle
id and its index in its own container, and neither can read the command line's
`~/.whotoask`.

## The Mac app

`mac/Sources/WhoToAsk` is the Mac app. It runs on macOS 26 and later and draws the system's glass
sidebar and toolbar. Anyone on macOS 14 or 15 keeps v4.4.1, the last release that ran there. The
app is an owl in the menu bar and a main window. The owl is Socrates. In the menu bar it is a
template image drawn from the site's mark, so macOS paints it to suit the bar.

Opening the app from Finder or Spotlight opens the main window. A launch at login leaves it shut.
While the window is open the app shows in the Dock and Command Tab, and it leaves both when the
window closes. The window is a sidebar, a list pane on sections that list things, and the page.
Its sections today are Search (⌘F), Home (⌘1), Subjects (⌘2), Areas (⌘3), Channels (⌘4), Teams
(⌘5), People (⌘6), Pages (⌘7), My record (⌘8), History (⌘Y), and Sources and data (⌘9), each in
the Go menu. The window
opens on Home the first time and on the section last shown after that. Search
takes a question or a name and shows every reason a person is on record in full, best match
first, with Copy as Text (⇧⌘C) for the answer. People lists everyone by name, with a filter
(⌥⌘F) on name, title, and team, and opens one person's page at a time. A subject's page shows its
heading, where to ask, its declared owners apart, related subjects, facts, and everyone on record
by name with why. Mark Out of Date in the toolbar marks the subject shown out of date on this
Mac, and its page then says so with the day and an Undo link. Nothing else reads the mark. A
channel's page shows its topic and the subjects it matches, and never its
members. A team's page shows its members by name and what it is declared to own. Areas takes
subjects and folders the index offers and files each subject under how many people with an open
account are on record for it, the four counts the `risk --area` command prints. Back and Forward (⌘[ and
⌘]) walk the pages shown. A closed account is marked "Account closed" in ink beside a name that
keeps its full strength. A source that failed its last run is named in crimson with a symbol
near the top of each page, with a link to Sources and data, and the Sources and data row in the
sidebar carries the same symbol until the source works again. A source that is only waiting to be
tried again carries no symbol, as below. A read that fails shows why with Retry.

The window's colors come from the theme in use, Socrates unless a person picks another on the
Appearance tab in Settings, as Themes below describes. Socrates is WhoToAsk's warm browns and
oranges, in light and dark and with Increase Contrast. It is built from the kit's `Palette`, held
to its values and contrast floors by a test. The accent is the one color the system reads itself,
so it also ships as the `AccentColor` set in `mac/Assets.xcassets`, which `make -C mac app`
compiles with `actool`.

Clicking the owl opens its panel, 400 points wide: a brown band holding the color owl, rendered
from `site/logo.svg` when the app is built, and the question, then the answer on the page color,
then the keys that act on it. Typing asks who to talk to. Return opens a Slack DM with the marked
person, or shows them when the index has no Slack link for them, and Up and Down move the mark.
Command Return shows a short card for the marked person, and Command O opens the window on the
same question or person. Tab moves the mark from the people to the channels to ask in, Shift Tab
moves it back, and Return on a marked channel opens it. With an empty field the panel lists the
pins and saved asks, with More on Home when there are more. Return opens a marked pin in the
window and asks a marked question in the panel. When the index changed since the panel was last
open, one line says so, names nobody, and links to Home.

Control Option Space opens the owl's panel from any app, as a click on the owl does, and pressing
it again closes the panel. When the owl cannot be found in the menu bar, the shortcut opens the
main window on Search instead. The General tab in Settings turns the shortcut off and records a
new one from the next key pressed, with Escape to cancel. A shortcut needs Control, Option, or
Command, so typing in other apps keeps working. When the system will not give a shortcut, the tab
says another app is using it. It is taken through the Carbon hot key call, which needs no permission prompt and no
entitlement in the sandbox. The switch and the keys are kept in the app's defaults.

A person's page in the window shows their manager and team, each opening its own page, and
how to reach them. Under that is what `whotoask risk PERSON` prints, through the core's
`Departure` call: the subjects where they are the only active person on record, and the subjects
they lead where others are also on record. A third group holds the subjects they are on record
for without being the lead. Each subject lists everyone else on record for it. A person with
direct reports also gets a list of them by name. Subjects and names are alphabetical, with no
share, weight, level, or count beside a name, and the use notice sits under the lists. People
opens first on the first person by name who is on record for a subject. A name that matches
several people is refused as the command line refuses it, and a team of record is refused
because it is not a person. The owl's card never shows these lists.

Every page fills the window's width. Past the default size its columns widen together, so a wide
window shows wider tables rather than empty space. Only sentences that stand outside a table keep
a reading width.

Home shows the user's pins in named groups, their saved asks, and what joined or left the index
since they last looked, under the index's age and any source that failed. Changes are names in
groups, alphabetical, with no count and no date. When everything in the index is new, one line
says so instead. Pin (⌘D) on a subject or a channel puts it on Home and in the owl, and a pin's
menu on Home moves it between groups. Save Ask (⌘S) on Search keeps the question, and clicking it
asks it again. On a first run, with an empty index, Home is the app icon, one sentence, and three
ways to start: Choose Folder… for a git repository, Add a Source…, and Load Sample Company.

A page on Pages is a name, a note, and the subjects, channels, and saved asks the user added with
Add to Page in the toolbar. It never holds a person or a team. New Page (⌘N), Edit Page, and
Delete Page sit in the toolbar, and deleting a page asks first and removes only the page. History
lists the questions asked on this Mac, newest first, with a Keep history switch and Clear
History…. A question is kept only once its answer was used, and not when it holds a person's name.
History shows in the window only, never in the owl. Pins, saved asks, pages, and history live in
the data directory under the index's key. Clear Index and Reset delete them with the rest, and
forgetting a person removes every pin, saved ask, page item, and question that names them.

Links open the window and never change anything. The app registers the `whotoask` scheme, and
Copy Link to This Page in the Edit menu copies the link to the page shown. It is offered on Home,
Pages, History, a subject, and a channel, so a link never names a person, a team, or a question
the user asked. A link that does not parse is dropped with no window and no sound.

| Link                                  | Opens                                      |
|---------------------------------------|--------------------------------------------|
| `whotoask://home`                     | Home                                       |
| `whotoask://pages`                    | Pages                                      |
| `whotoask://history`                  | History                                    |
| `whotoask://search?q=who%20runs%20ci` | Search asking the question, or empty       |
| `whotoask://subject/services%2Fpay`   | That subject, by any of its names          |
| `whotoask://channel/infra`            | That channel, by id or name                |
| `whotoask://page/9f2c41d07a3be815`    | That page, or "Page not found"             |

Sources and data says what this Mac reads and what it holds. Each recorded run of a source shows
its scope, the day and time it last worked, and what it found, or "Failed." in crimson with the
reason, the time of the try, and Retry, which runs that source again. A source that is only waiting
to be tried again says so in text color, with Retry. Under it are the hosts each
source contacted, from the host log, with the source and when, and a host that gave no answer
marked failed. Then the totals the index holds: people, people kept out, subjects, channels,
conversations, the policy in force, and whether it is sealed. None of it names a person. Copy as
Text (⇧⌘C) copies the page as plain text, Refresh Now (⌘R) reads every source again, and Clear
Index… deletes the index after asking. The page reads and never edits a source. Tokens, folders,
and the unlock stay in Settings, which Open Settings in the toolbar opens.

My record is its own section in the main window's sidebar: the one record in the index that is
the user's own. The core's `MyRecord` call says which it is and how that is known. An index run of GitHub, Jira, or
Confluence asks that source once, through the token already saved, whose token it is, and ties
the record the answer names. Slack and Microsoft Teams are never asked, and PagerDuty is not either, since its
current-user call refuses the account-level key setup asks for. Two sources naming two different
people tie nothing, and the page says which sources disagree. With no tie, the page offers a
one-time pick from the list through `ClaimSelf`, and only Clear Index or Reset takes the pick back. The page
shows what the index says about the user, and Remove Me from This Index runs `ForgetPerson`, the same
purge as `whotoask forget`, exclusion list included. It is a view of the user's own Mac and gives
nobody else a view of anything.

Settings holds the tokens, Jira and Confluence sites, and scopes for each source, and the
git folder, org chart CSV, and CODEOWNERS file it reads. Its Sources tab lists the sources down
the left: Folders and files, Slack, Microsoft Teams, GitHub, Jira, Confluence, and PagerDuty.
Under each name the list says Set up, Not set up, or what the source still needs, such as Needs
a repository, after a green, orange, or gray mark, and that is the only place the tab says it.
Beside the list is the picked source's card, its rows over a line saying what the source reads.
The list's box takes the card's fill and corner, the two share their top edge, the card keeps its
place for every source, and every row of a card is at least as tall as one with a button. The
list holds the keyboard focus as the tab opens, its picked row filled with the accent color while
it does, and Up and Down move through it. A divider sits over the strip at the bottom where the
running action and the last outcome show.
Each card that takes a typed token says how to get one, in the words `whotoask connect` prints: who
can make it, numbered steps, and a button that opens the page it is made on in the browser. The
Slack steps carry Copy Scopes. Once a token is saved the help folds to How to get a token. A Slack
card with an app's token also says to invite the app to channels, until a read finds one. Empty
fields show the shape of what goes in them. A Jira or Confluence address is tidied as it is saved,
a page on an .atlassian.net site is cut back to the site, and the field then shows what was saved.
With Server or Data Center on, the card asks for no email and its steps are for a personal access
token.
Tokens go to the app's Keychain under the same names the command line reads from the
environment. Scopes and picked places go there too, since they name what a person reads and the
preferences file is plain.

Microsoft Teams takes no typed token. Its card asks for the tenant ID and the client ID of the app
registration your organization made, the recipe in `docs/CONNECT.md`, whose redirect URIs
include `msauth.com.dcadolph.whotoask://auth`. Until a sign-in is stored, its first row, Ask
your admin for the two IDs, holds Copy Request, which copies a note for the admin with that
recipe, the redirect URI, the six permissions, and the two IDs to send back. The two IDs are
plain fields whose prompts are the names the registration's Overview page gives them, Directory
(tenant) ID and Application (client) ID. Each is saved to the Keychain as it is typed, so a
person who closes Settings while waiting on their admin keeps them, and emptying a field forgets
its ID. An ID counts only with the right shape: the client ID is 36 hex digits and dashes, and the
tenant ID is that or a domain such as contoso.onmicrosoft.com. A field holding something else
shows a short hint under it. With both IDs of the right shape stored and no sign-in the list says
Needs sign-in, and Sign In… turns on. No button on the card is the default, so Return never opens
Microsoft's page. Sign In… opens that page through the system's web sign-in, which macOS shows
over the settings window or in the default browser after asking. While it is open the two fields
hold still, and Cancel in the bottom strip closes it. The page sends its answer back to that
address, which the system catches, so the app runs no listener and needs no entitlement beyond
the network client one it has. The core
checks that the answer carries the state this sign-in drew, trades its code for a refresh token
with the PKCE verifier and no secret, and stores the tenant, the client ID, and the refresh token
in the Keychain under the names `whotoask connect teams` uses. The trade is a teams run in the
host log. Once signed in, the two IDs show as read-only text and the account row holds Sign Out,
which deletes the stored sign-in and stops refreshing Teams, as forgetting a token does, and keeps
the two IDs so Sign In works again at once. When the last read of Teams after the sign-in was made
was refused for its sign-in, as when it ran out or the admin revoked it, the list says Needs
sign-in in orange and Sign In Again… sits beside Sign Out. The app keeps the time of the last
sign-in among its preferences for this, and Reset forgets it. A sign-in that does not go through
leaves a note under the account row instead of a line in the bottom strip. It says in plain words
what happened and what to do, read from the core's sentence and naming only what the card shows,
with Copy Details when the fix is the admin's, such as consent the admin has not granted or a
registration without offline_access. Editing an ID clears a note about an ID. A sign-in that
closed before Microsoft answered leaves a plain note with no warning mark. It still offers Copy
Details, since Microsoft keeps a missing consent or a redirect URI that does not match on its own
page, and the details name both fixes. Each index and refresh of Teams stores the renewed refresh
token Microsoft hands back, so a sign-in used at least once in 90 days does not expire, which the
card says under its rows once signed in. Before that the line under its rows says neither ID is a
secret.

Index Now reads every source set up, Refresh Now replays every scope indexed before, and Clear Index deletes the index
with the pins, saved asks, pages, and history, through `CoreClearIndex`. The hashed list of people
removed from the index stays, so a person removed once stays out of the next index.
While either runs, Settings shows the source it is on and its newest progress line, and Cancel
stops it. A canceled Index saves nothing for the source it was on, and a canceled Refresh keeps
the scopes that finished and records no failed try for the one it stopped.
Tokens and picked folders stay until forgotten one by one.
Forgetting a picked place, or picking another in its slot, stops refreshing the old one, since it
could only fail from then on, and Index Now stops refreshing a scope taken out of Settings. What
they put in the index stays until it is cleared. Forgetting a token keeps its scopes, so saving the token
again picks the source back up.

Settings also shows, per source, when it last indexed and why its last try failed, if it did.

A site that does not answer reads the same wherever it shows: "Jira: couldn't reach
jira.company.com. Check the site address and your connection." A site outside Atlassian's cloud
adds what to do about a VPN, and a source whose address nobody typed, such as Slack, says only to
check the connection. A certificate the Mac does not trust, a server error, and a spent rate limit
each have a sentence of their own. The app never shows the request. The command line adds the cause
in brackets, such as "(connection refused)".

With an empty index, Settings offers Load Sample Company: a simulated company of 220 people,
63 subjects, and seven code owner groups across eight sources, so every part of the app can be tried without a token. `make mac` builds
it with `whotoask demo --big --save-index` and bundles only `index.json` and `episodes.json` in
the app as data, so the core links none of the simulator, which `make core-deps` enforces.
Loading seals it under the app's key and writes a `sample.json` marker. Settings, the owl, and
Search all say it is sample data. Index and Refresh refuse while it is there, automatic refresh skips
it, and Wipe removes it like any index. A load never replaces real data.

The app refreshes on its own when the index is older than six hours: when the menu opens,
when the Mac wakes, when the network comes back, and on a timer while it runs. The owl's panel and
the window say which sources failed their last try until one works again, leaving out a source
whose token was forgotten. A failed refresh waits a full interval before it runs again.

Being offline is not a failure. With no network the app starts no refresh that needs one and
records nothing, and it checks again 10 seconds after the network returns. An index of picked
folders and files alone still refreshes. When the Mac is online and one site cannot be reached,
only that site is tried again, 15 minutes later and then every hour until it answers. Any first miss
starts those tries, whether the app or a person asked, and pressing a button again puts the next one
15 minutes after the last press. A miss the app had on its own is not marked failed until 24 hours
after the site last worked. Until then Settings and Sources and data say "Couldn't reach
jira.company.com 5 minutes ago. WhoToAsk will try again."

A site that answers with a server error or a spent rate limit follows the same rules, and says "Jira
had a problem on its end 5 minutes ago." or "Jira asked WhoToAsk to slow down 5 minutes ago." in
place of the host it could not reach. The count of tries carries on from one to the other. A rejected
token, a wrong address, or an untrusted certificate is marked at once and waits the full interval.

Index Now, Refresh Now, and Retry always try, and a site they cannot reach or that has trouble of its
own is marked at once. With no network they mark no new source they cannot reach: the source waits,
and their line ends with "This Mac isn't online." in place of the online sources it could not read. A
source that never worked still shows its mark.

Index Now can also ask for something new, so it saves a failure only on a source that was read before
and only when the failure would stop every run of it: a site it cannot reach, a server error, a spent
rate limit, an untrusted certificate, a web page in place of data, an HTTP 401, a Slack token that is
rejected or missing a scope, or a refused Microsoft sign-in. Any other failure, such as an HTTP 403 or
a project the site does not know, shows in its result lines alone.

A mark stays until the source works. Another failure changes its words to the latest one and never
takes it down. `refresh.json` keeps the mark with the run, and the core says in each status whether a
failed source is waiting or marked.

The interval is a default in seconds, and one shorter than those waits wins:

```sh
defaults write com.dcadolph.whotoask WhoToAskRefreshIntervalSeconds -int 3600
```

Settings has an Open at login switch, off until a person turns it on, which adds the app to the
system's Login Items. A person who turned the app off in System Settings has to approve it there,
and the switch says so. About WhoToAsk shows the version and copyright.

The index lives in
`~/Library/Containers/com.dcadolph.whotoask/Data/Library/Application Support/whotoask`, sealed
with a key the app makes on first launch and keeps in its Keychain. It is the app's own
index, and the sandbox keeps it from reading the command line's `~/.whotoask`.

Reset WhoToAsk on the Privacy tab deletes the index, every token and site address, every picked
folder and file, and the app's settings, custom themes, the theme in use, and the owl's shortcut
among them. The shortcut goes back to Control Option Space, turned on. It asks first, and when custom themes exist its dialog says how many go with it, such as "Your 2 custom
themes are deleted too." Clear Index keeps themes.

### Themes

A theme sets 21 colors, each with a light and a dark value: the page, the list pane, the backdrop
behind the glass sidebar, fields, buttons, the muted row, text, second text, the row rule, the
control edge, the link, the selection and the text on it, the main button and the text on it,
failure, the owl band with its text and its prompt, and the Set up and Needs marks in Settings. A
color may also carry an Increase Contrast value for each appearance, which is used in place of
the plain one when Increase Contrast is on. A theme also says whose accent it uses: the system's,
or its own selection color. Theming covers the main window, the owl panel, and the marks and
picked row in Settings. The menu bar owl, the glass sidebar and toolbar, the
Settings window's ground, cards, and labels, field prompts, focus rings, and the windows AppKit
draws, such as dialogs and the open panel, keep the system's look.

Five themes ship with the app. Socrates, the default, is the browns and oranges above and follows
the system accent. Moss is green with raspberry, Tide is teal with coral, Dusk is blue with yellow,
and Heather is plum with marigold. Each of the four draws its first color on the window and the
picked row and uses it as its accent, and draws its second color on links, the main button, and
the question line. Every built-in holds the same red for failure and
the same green and orange for the marks, so a failed source and a set-up source read the same in
every theme.

The Appearance tab, second after General, lists the themes down the left, the built-ins first and
then My Themes, in a box drawn like the source list. Picking a row, or moving through the list with
Up and Down, puts that theme in use in the whole app at once. Beside the list a preview draws one of
everything a theme colors, in light and in dark side by side, and under it are the theme's colors,
light then dark. A built-in is read-only and offers Duplicate to Edit. Under the list, Add holds
Duplicate, Import…, and Paste JSON, and Delete removes a custom theme after asking, which puts
Socrates back in use. A line under the list says how the last action went.

A custom theme's rows are its editor: a name field that renames on Return or when it is left, a
Follow the system accent switch, Reset Colors, which puts every color and the accent back to the
built-in the theme came from, and for each color a well and a hex field for light and for dark. The
well opens the system color panel with opacity off, and a picked color is stored as sRGB with 8 bits
a channel. A hex field takes `#RRGGBB` or `RRGGBB` in either case, stores a color as soon as it is
typed in full, and shows a short hint for anything else, which stores nothing. Changing a color's
light or dark value drops its Increase Contrast values, so the change shows with Increase Contrast
on too. Changes save and apply as they are made, with no Save button. A name is 1 to 40 characters
and no two themes share one, case ignored. WhoToAsk holds at most 50 custom themes.

Every theme passes a contrast check in light and in dark, with Increase Contrast wherever it sets a
value: text on its grounds at 4.5 to 1, marks and large shapes at 3 to 1, and 7 to 1 for the
system's own labels on every ground they are drawn on, black in light and white in dark. The owl
band draws its words in the dark appearance, so they are also checked on the band's light value. A
theme with its own accent has its selection color checked on the Settings card too. A change that
fails is not saved. The preview and the rows show it while the app keeps drawing the last version
that passed, and the line under the list names each pair that fails with its ratio, such as "Link
on Page in light: 4.49 to 1, needs 4.5.", beside Revert. A ratio is never rounded up to its limit.
Picking another theme drops the change.

Copy as JSON, on every theme, puts the theme on the pasteboard as a theme file. Paste JSON reads
one back, and Import… reads one from a `.json` file picked in the open panel, read once with no
bookmark kept. No document type is registered, so a theme file never opens the app on its own and
nothing imports unless a person picks Import… or Paste JSON. An imported theme is put in use, and a
name already taken gets the lowest free number, so a copy of Moss is Moss 2 and a copy of Moss 2 is
Moss 3. A file that is refused changes nothing, and the line says why, naming failing pairs the way
the editor does, up to five and then a count. There is no export to a file, which keeps the
sandbox's access to picked files read-only.

A theme file is one JSON object in UTF-8 of at most 65,536 bytes. It is data only: no value is a
URL, a path, or code, and import makes no network call. `format` is `whotoask-theme`, `version` is
1, and a later version is refused with "This theme needs a newer WhoToAsk." `name` follows the name
rule, and `accent` is `system` or `theme`. `base`, which may be left out, names the built-in that
Reset Colors returns to, and an absent or unknown base means Socrates. `colors` holds all 21 colors
by key, each with `light` and `dark` as `#` and six hex digits, and optionally `lightHigh` and
`darkHigh`, the Increase Contrast values. An unknown key is ignored and named in the line, a wrong
type is refused by name, and nothing is coerced. Copy as JSON writes the keys in this order, the
colors in the order below, and hex in capitals. Socrates as a theme file:

```json
{
  "format": "whotoask-theme",
  "version": 1,
  "name": "Socrates",
  "accent": "system",
  "colors": {
    "page":         { "light": "#FFFDF9", "dark": "#17100B", "lightHigh": "#FFFFFF", "darkHigh": "#120C08" },
    "pane":         { "light": "#F6ECDC", "dark": "#2A1D14", "lightHigh": "#F6ECDC", "darkHigh": "#2A1D14" },
    "backdrop":     { "light": "#EBDDC8", "dark": "#3A2A1D", "lightHigh": "#EBDDC8", "darkHigh": "#3A2A1D" },
    "field":        { "light": "#FFFFFF", "dark": "#120C08", "lightHigh": "#FFFFFF", "darkHigh": "#120C08" },
    "button":       { "light": "#FFFFFF", "dark": "#2E1C12", "lightHigh": "#FFFFFF", "darkHigh": "#2E1C12" },
    "muted":        { "light": "#D9C3A8", "dark": "#5C4330", "lightHigh": "#D9C3A8", "darkHigh": "#5C4330" },
    "text":         { "light": "#2B1A10", "dark": "#F3E9DC", "lightHigh": "#1A0F08", "darkHigh": "#FFFFFF" },
    "secondText":   { "light": "#574333", "dark": "#C2B09C", "lightHigh": "#3A2316", "darkHigh": "#EBDDC8" },
    "rule":         { "light": "#D9C3A8", "dark": "#5C4330", "lightHigh": "#8F745A", "darkHigh": "#8A7662" },
    "edge":         { "light": "#8F745A", "dark": "#8A7662", "lightHigh": "#574333", "darkHigh": "#C2B09C" },
    "link":         { "light": "#B04E18", "dark": "#F08A3C", "lightHigh": "#7A3F1D", "darkHigh": "#FFD2A6" },
    "selection":    { "light": "#B04E18", "dark": "#B04E18", "lightHigh": "#7A3F1D", "darkHigh": "#7A3F1D" },
    "onSelection":  { "light": "#FFFDF9", "dark": "#FFFDF9", "lightHigh": "#FFFFFF", "darkHigh": "#FFFFFF" },
    "main":         { "light": "#E8742A", "dark": "#E8742A", "lightHigh": "#F08A3C", "darkHigh": "#F08A3C" },
    "onMain":       { "light": "#24150C", "dark": "#24150C", "lightHigh": "#120C08", "darkHigh": "#120C08" },
    "failure":      { "light": "#9C1027", "dark": "#FF8E8E", "lightHigh": "#7A0A1C", "darkHigh": "#FFB3B3" },
    "band":         { "light": "#3A2316", "dark": "#2E1C12", "lightHigh": "#24150C", "darkHigh": "#120C08" },
    "bandText":     { "light": "#F6ECDC", "dark": "#F6ECDC", "lightHigh": "#FFFFFF", "darkHigh": "#FFFFFF" },
    "bandPrompt":   { "light": "#D9C3A8", "dark": "#D9C3A8", "lightHigh": "#EBDDC8", "darkHigh": "#EBDDC8" },
    "setUp":        { "light": "#248A3D", "dark": "#30D158" },
    "needs":        { "light": "#C25A00", "dark": "#FF9230" }
  }
}
```

The custom themes and the id of the theme in use live in the app's preferences under
`WhoToAskCustomThemes` and `WhoToAskTheme`. Every stored theme passes the same checks as an
imported file each time the app reads it, a theme that fails is skipped, and an unknown id means
Socrates.

## Release the app

The app's version is stamped from the newest `v*` tag when it is built, so cut the release
first and build from its tag: `make -C mac dmg` refuses a tree that is not clean on the tag the
app says it is. `CFBundleVersion` in `mac/Sources/WhoToAsk/Info.plist` is an integer that goes up
with every build shipped. The notarized disk image and a zip of the stapled app are attached
to that release by hand, since the release workflow does not hold the signing identity. The
`whotoask-app` cask in `dcadolph/homebrew-tap` installs from the zip, as the tap's other app
casks do, and is bumped by hand to the new version and the zip's SHA-256. The site names the
version twice in `site/index.html` and links the disk image by its versioned name, so all three
are bumped with each release and the site deployed. The release workflow
rewrites only the command line cask, `whotoask`. `NOTARY_PROFILE` names a
`notarytool store-credentials` profile for the signing team.

The app is universal, one build per architecture joined with `lipo`, with the core's own arm64
and x86_64 slices inside. `make -C mac app` ends by running `verify-bundle.sh`, which fails on a
missing slice, a wrong version or macOS floor, or a missing category or copyright.

```sh
make mac
ditto -c -k --keepParent mac/.build/WhoToAsk.app mac/.build/WhoToAsk.zip
xcrun notarytool submit mac/.build/WhoToAsk.zip --keychain-profile "$NOTARY_PROFILE" --wait
xcrun stapler staple mac/.build/WhoToAsk.app
make -C mac dmg
xcrun notarytool submit mac/.build/WhoToAsk.dmg --keychain-profile "$NOTARY_PROFILE" --wait
xcrun stapler staple mac/.build/WhoToAsk.dmg
xcrun stapler validate mac/.build/WhoToAsk.app
xcrun stapler validate mac/.build/WhoToAsk.dmg
spctl --assess --type open --context context:primary-signature -v mac/.build/WhoToAsk.dmg
v=$(git describe --tags --exact-match --match 'v*' | sed 's/^v//')
cp mac/.build/WhoToAsk.dmg "mac/.build/WhoToAsk_${v}_macos_universal.dmg"
ditto -c -k --keepParent mac/.build/WhoToAsk.app "mac/.build/WhoToAsk_${v}_macos_universal.zip"
gh release upload "v$v" "mac/.build/WhoToAsk_${v}_macos_universal.dmg" \
  "mac/.build/WhoToAsk_${v}_macos_universal.zip"
shasum -a 256 "mac/.build/WhoToAsk_${v}_macos_universal.zip"
```

`make -C mac dmg` packs the app already built and never rebuilds it, so the stapled app
keeps its ticket inside the image.

## Mac App Store

`make appstore` binds the core and builds `mac/.build/WhoToAsk.pkg`, signed with the team's
Apple Distribution and Mac Installer Distribution identities. It needs the Mac App Store
Connect profile for `com.dcadolph.whotoask`, downloaded from the developer portal, and a build
number higher than the last one uploaded:

```sh
make appstore PROFILE=~/Downloads/WhoToAsk_Mac_App_Store.provisionprofile BUILD=2
open -a Transporter mac/.build/WhoToAsk.pkg
```

`mac/check-profile.sh` refuses a profile that is not a macOS store profile for this app and
team, or that has expired, before anything is built. The store build embeds the profile, adds
the application and team identifiers to the app's four entitlements, and runs the same bundle
checks as `make -C mac app`. Export compliance is answered in App Store Connect for each build.

## The test host

`mac/Sources/Host` is a small sandboxed SwiftUI app that proves, against the real framework, the
things a sandboxed app needs before it can ship:

- A folder or file the user picked survives a relaunch as a security-scoped bookmark, and
  the core can index `git` and `org-csv` through it.
- A token the app saved in its Keychain is read back after a relaunch and reaches a core
  refresh through `CoreSecrets`.
- `CoreWipe` empties the data directory in the app's container, for Reset. `CoreClearIndex` does the
  same and keeps the list of people removed, for Clear Index.

It runs with four entitlements: `app-sandbox`, `files.user-selected.read-only`,
`files.bookmarks.app-scope`, and `network.client`. The data directory is
`~/Library/Containers/com.dcadolph.whotoask.host/Data/Library/Application Support/whotoask`,
separate from the command line's `~/.whotoask`.

## Build

```sh
make mac
```

This binds the core into `mac/Frameworks/` and builds `mac/.build/Host.app` and
`mac/.build/WhoToAsk.app`, signed with the personal Developer ID so Keychain items keep their
access across rebuilds. `make host` is the same target. Pass `SIGN_ID=-` to `make -C mac host
app` for an ad hoc build. Keychain checks need the Developer ID build.

## Run the checks

The host logs every step to the unified log under the subsystem
`com.dcadolph.whotoask.host`. Tokens and keys are never logged, and person names stay in the
window.

```sh
log show --last 2m --style compact --predicate 'subsystem == "com.dcadolph.whotoask.host"'
```

Grant a repository folder and a CSV once, through the window's buttons or by opening them
with the app, which grants the same access:

```sh
open -g -a mac/.build/Host.app ~/src/some-repo examples/people.csv
```

Every launch then resolves both bookmarks, indexes them, asks a fixed question, and
refreshes. Scripted steps run after that, in the order given:

| Argument                                            | Step                                              |
|-----------------------------------------------------|---------------------------------------------------|
| `--save-jira URL EMAIL TOKEN PROJECT server\|cloud` | Save the Jira site, email, and token, index once. |
| `--refresh`                                         | Refresh every recorded scope.                     |
| `--forget-token`                                    | Delete the Jira token from the Keychain.          |
| `--wipe`                                            | Wipe the data directory through the core.         |
| `--quit`                                            | Quit.                                             |

For the token check, `go run ./mac/Host/fakejira -addr 127.0.0.1:18080` serves a fake Jira
Server site that accepts only the bearer token `good`. Then:

```sh
open -g -a mac/.build/Host.app --args \
  --save-jira http://127.0.0.1:18080 me@example.invalid good KAFKA server --quit
open -g -a mac/.build/Host.app --args --quit
open -g -a mac/.build/Host.app --args --forget-token --refresh --quit
open -g -a mac/.build/Host.app --args --wipe --quit
```

The second launch refreshes Jira with the token read back from the Keychain. The third
refreshes Jira without it and fails with Jira's 401. The fourth logs that the data directory
is absent. A sandbox denial shows up as a kernel line naming the host:

```sh
log show --last 2m --style compact \
  --predicate 'process == "kernel" AND eventMessage CONTAINS "Sandbox: Host("'
```
