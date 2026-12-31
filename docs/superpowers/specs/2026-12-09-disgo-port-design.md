# Port the Discord bot from discordgo to disgo

Date: 2026-12-09
Status: draft, for approval

## Why

`bwmarrin/discordgo` is effectively unmaintained. One commit landed in 2026, the last release was
v0.29.0 (May 2025), and 234 issues are open. Fix PRs sit unmerged; #1725 has been open since May
2026. On 2026-12-09 a message containing a component type discordgo doesn't know (type 20) crashed
a production processor. The stopgap shipped in #373: the `jfberry/discordgo` fork
(`v0.29.1-poracle.1`, v0.29.0 plus upstream PR #1725) and `recoverHandler` around every gateway
handler. The fork is meant only for crash fixes, not as a library we maintain.

We are moving the gateway/command side to **disgo** (`github.com/disgoorg/disgo`). Other libraries
were considered and rejected:

- **disgord:** archived in March 2024.
- **corde:** HTTP interactions only. It has no gateway, so text commands, member events and
  reactions would be lost.
- **arikawa:** a stable API, but one maintainer and roughly 30 commits in 2026.

disgo had over 100 commits in 2026 from about 20 authors, releases often, and is split into
packages (`rest`, `gateway`, `cache`, `events`, `handler`). It already decodes unknown component
types (`discord.UnknownComponent`) and recovers panics in event listeners (`bot/event_manager.go`).

Success: the processor runs on disgo with no change in behaviour that operators or users can see,
apart from the one deliberate change below (the `GUILDS` intent), and the discordgo dependency and
the fork's `replace` line are gone.

## Goals

- The same behaviour for every Discord feature on the gateway/command side: text commands (DM and
  channel), slash commands and autocomplete, buttons (poracle actions and thread join),
  reconciliation (events and the periodic sweep), role subscription, `!channel`, `!webhook`,
  `!autocreate` (channels and picker threads), `!poracle-clean`, `!poracle-id`, `!poracle-emoji`,
  thread keep-alive, bot presence, split-bot mode (`command_token`), and the admin notices.
- **One deliberate behaviour change (decided): add the `GUILDS` gateway intent in the Phase 2
  cutover.** Today's intents (`bot.go:110`) leave it out, so Discord does not send `CHANNEL_DELETE`
  or `THREAD_DELETE`. As a result, `onChannelDelete` / `onThreadDelete` (which auto-disable a
  deleted registered channel or thread and post an admin notice) never run, and discordgo's caches
  hold only bare guild IDs and no channels. This is inferred from Discord's intent rules, not seen
  on a live bot. With `GUILDS` on, those handlers start working and disgo's guild and channel caches
  are populated. `GUILDS` is not privileged, so operators don't have to do anything. The PR
  description and the changelog must say that deleting a registered channel or thread now disables
  its row and posts an admin notice.
- Config, database, stored IDs and on-disk caches (`autocreate-threads.json`, slash fingerprint
  cache, thread cache) are unchanged.
- Remove `github.com/bwmarrin/discordgo` and the `replace` line from `processor/go.mod`.

## Non-goals

- `internal/delivery`. It already talks to Discord through its own REST client and does not import
  discordgo.
- New Discord features (Components v2, modals, sharding, voice), even where disgo makes them easy.
- Changing command logic, slash command names, options, choices or localizations, or the
  permission model.
- The Telegram bot.

## Anti-goals (a failure even if it works)

- An operator has to change config, re-invite the bot, or enable a privileged intent or new
  permission. (`GUILDS` is not privileged and needs no action.)
- Commands or member events are silently lost: a handler isn't registered, an intent or cache flag
  is missing, or a reconnect fails to resume.
- Repeated slash command re-registration. One re-registration when the fingerprint input changes
  (see Phase 1) is acceptable; churn on every restart is not.
- A Poracle-owned wrapper around all of Discord (approach B below). Outside the agreed seams, the
  port uses disgo's own types.

## Constraints

- **One cutover release** (decided). No config switch between libraries and no period running both
  side by side.
- **One branch, one PR** (decided). Phase 1 and Phase 2 are tasks on a single branch, each its own
  commit(s), and each passing the full gate plus the stage checks below before the next task
  starts. There are no separate discordgo PRs. develop moves fast, so the branch is rebased on
  develop at each phase boundary and before the PR is opened.
- Never run two gateway sessions on one token. Both would receive every event, so commands would
  run twice.
- IDs stay strings everywhere outside the Discord-facing code: humans, `bot.CommandContext`,
  config, API, button `custom_id`s, caches. Conversion to `snowflake.ID` happens only in
  `internal/discordbot` (and its `slash` subpackages) and `internal/discordroles`. An ID that fails
  to parse is treated like the "not found" path the caller already has. It must never panic.
- Every commit passes the gate in `CLAUDE.md` (build, vet, `go test -count=1 ./...`,
  golangci-lint).
- disgo needs Go 1.24 (the project is on Go 1.27).

## Current state (measured on develop @ 0f091d2d)

- 65 non-test and 43 test files import discordgo; there are 477 non-test references.
- The slash subsystem is the largest part:
  - 43 files in `slash/mappers` turn the option tree
    (`[]*discordgo.ApplicationCommandInteractionDataOption`) into the same token list a text command
    would produce. That type has 261 uses, including in `internal/bot/parity_test.go` and
    `internal/bot/commands/slash_token_parity_test.go`.
  - 14 files are in `slash/autocomplete`.
  - `definitions.go` (103 references) and `localization.go` (22) build the command definitions as
    `*discordgo.ApplicationCommand`.
  - `Fingerprint` hashes the JSON encoding of those discordgo structs.
- Outside `internal/discordbot`:
  - `internal/api/roles.go`: a `SessionFunc func() *discordgo.Session`.
  - `internal/api/config_resolve.go`: reads `State.Guilds` and the channel-type constants.
  - `internal/discordroles/roles.go`: four functions that take `*discordgo.Session`.
  - `cmd/processor/main.go`: wiring.
  - Two parity tests in `internal/bot`.
- Uses of discordgo's built-in cache (`State`):
  - `State.User` (bot identity) in bot.go, clean.go and autocreate_sync.go;
  - `State.Guilds` in bot.go:221 and api/config_resolve.go;
  - `State.Member` in bot.go:565;
  - `State.Channel` in channel_ancestors.go.
- REST calls used, by count:
  - message send/complex/embed/edit/delete/bulk-delete/pin, message history: ~95
  - reactions: 22
  - DM channel create: 12
  - guild/channel/roles/emojis reads; channel create/edit/delete;
  - member get, member page (`GuildMembers`, 1000 per page), member role add/remove;
  - role create; webhooks list/create/delete;
  - threads: start/member add/member get/active/private archived;
  - interaction respond/edit/followup; presence (`UpdateGameStatus`).
- The error checks against `discordgo.RESTError` (4 uses) inspect Discord JSON error codes.

## Approaches considered

- **A. Prepare the code on discordgo, then port the core directly (chosen).** Phase 1 moves the
  code that doesn't really need a library behind small Poracle-owned types and interfaces. Phase 2
  rewrites the rest of `internal/discordbot` against disgo. This gives most of B's safety
  at about C's cost, and the mapper/parity suite ends up checking the port instead of changing
  alongside it.
- **B. A full Poracle Discord interface implemented on both libraries.** The easiest to test step
  by step, but it recreates most of disgo's types and writes the code twice, with no rollback
  benefit since we're doing one cutover. Rejected.
- **C. A straight port with no preparation.** The least total work, but one huge diff that also
  rewrites the mappers and their tests, so a regression can't be traced to either the port or the
  mapper rewrite. Rejected.

Rollout (decided): one cutover release, with no side-by-side period and no opt-in config.

**Poracle-owned slash command definitions (dropped).** An earlier draft also gave the definitions
registered with Discord (commands, options, choices, localizations) our own types, with converters
to each library. Dropped as an interface too far:
- disgo models options as one struct per option type (`ApplicationCommandOptionString`,
  `…Integer`, each with its own choice type), and discordgo uses one flat struct. Our own types
  would be a third model plus two converters: approach B in miniature.
- It doesn't save a re-registration. Changing the fingerprint input and porting directly both
  re-register the commands once.
- `definitions_test` / `localization_test` check the structure of the definitions and port just as
  easily to disgo's types.

`definitions.go` and `localization.go` therefore port directly in Phase 2.

## Design

### Phase 1: seams on discordgo (tasks on the branch, no behaviour change)

**1a. Slash interaction options, in a flat Poracle shape.**
- New Poracle type in `slash`, shaped like disgo's interaction data rather than discordgo's
  tree: e.g. `Invocation{Command, Group, Sub string; Options map[string]Value; Focused string}`.
  `Value` carries the option type and the raw value, with the string/int/bool getters the mappers
  already need.
- Why this matters for testing: the mappers and the `internal/bot` parity tests (slash ↔ text
  token parity) are the safety net for the port. They have to change anyway, because disgo gives
  a flat subcommand plus option map while the mappers walk discordgo's nested tree today. Doing
  that rewrite once, in Phase 1 on discordgo, means:
  - the token output can be checked unchanged against the current library;
  - Phase 2 doesn't touch the net that is meant to catch its mistakes.
- The discordgo converter flattens the tree, in the dispatcher, for both commands and
  autocomplete. The Phase 2 disgo converter is a near-direct copy of disgo's own fields.
- The mappers, the autocomplete routing helpers (`focusedOption`, `siblingOptionString`,
  `subCommandName`, …) and both `internal/bot` parity tests switch to the Poracle type. After this,
  none of them import discordgo.
- Converter tests cover nested groups/subcommands, the focused option, and each option type.

**1b. Discord access outside `internal/discordbot`.**
- `internal/discordroles` gets a small interface: the handful of reads and writes it does (guild
  roles, member, member role add/remove, guild channels), with string IDs and Poracle return types
  it already exposes (`GuildRoleInfo`, `RoleInfo`, `ChannelInfo`).
- A Poracle channel-type enum replaces the discordgo constants used by `discordroles` and
  `api/config_resolve.go`.
- `api.RoleDeps` / `ConfigResolveDeps` depend on that interface plus a "list guild IDs/names"
  accessor instead of `*discordgo.Session`.
- `internal/discordbot` provides the discordgo implementation, and `main.go` wires it.
- After 1b, nothing outside `internal/discordbot` imports discordgo.

**1c. Cache access in one place.**
- Small `Bot` methods (`botUserID()`, `botUserName()`, `cachedGuildIDs()`, `cachedMember()`,
  `cachedChannel()`) replace direct `State.*` reads, so Phase 2 changes one spot per cache use.
- `channel_ancestors.go` keeps its existing lookup interface.
- In Phase 1 the accessors behave exactly as today, with no `GUILDS` intent: guild IDs come from
  READY, and channel and member lookups return a miss when the cache is empty. Callers keep their
  current REST fallbacks (guild names in `logGuildPresence` and `api/config_resolve.go`, the
  channel lookup in `channel_ancestors.go`).
- In Phase 2 the same accessors read disgo's caches, which `GUILDS` populates. The REST fallbacks
  stay in place for a cache miss.

**Phase 1 stage checks** (on top of the gate, after each task):
- After 1a: the mapper and parity tests pass with their **expected token outputs unchanged**.
  The diff may change how test inputs are built, but not what the tests expect.
- After 1b: nothing outside `internal/discordbot` imports discordgo (a grep check).
- At the end of Phase 1: a quick live check on a test guild on discordgo (a text command, a slash
  command with autocomplete, a button), and confirm on this build that deleting a registered
  channel does *not* disable it today.

The order of 1a–1c within Phase 1 is the builder's call.

### Phase 2: the cutover (tasks on the same branch)

- **Client.**
  - `bot.New` (or `disgo.New`) with today's intents (guild messages, direct messages, guild
    members, message content, guild message reactions) **plus `GUILDS`** (see Goals).
  - Cache flags enabled for what 1c reads: guilds, channels including threads, members, and our
    own user from the ready event.
  - Token selection stays in `DiscordGatewayToken()`. Split-bot startup failure stays fatal, and
    single-bot failure stays log-and-continue, matching today's `openWithRetry` behaviour.
  - Presence is set as today.
- **Events.** The six handlers (message create, member update/remove, channel delete, thread
  delete, interaction create) move to disgo event listeners. Keep a Poracle-side recover:
  disgo has its own, but our handlers' logging and the behaviour `recoverHandler` documents
  should stay ours. Before switching, the nil-guard semantics are re-checked against disgo's event
  types.
- **Slash definitions.** `definitions.go` / `localization.go` (and their tests) port directly to
  disgo's `discord.ApplicationCommandCreate` and option types, as their own commit. `Fingerprint`
  hashes the new definitions. The changed JSON re-registers commands once per scope in the
  cutover release, which is a harmless bulk overwrite.
- **Interactions.**
  - Slash dispatch converts disgo's slash interaction data into the Phase 1 `Option` tree.
  - Autocomplete returns choices through disgo.
  - Deferred responses, edits and follow-ups, and ephemeral flags behave as today
    (`reply.go`, `buttons.go`, thread-join).
  - Registration bulk-overwrites the definitions, globally or per guild as today.
- **REST.** Every call listed under Current state moves to disgo's `rest` client, including
  `GuildMembers` paging (1000 per page, `after` cursor) in reconciliation, threads, webhooks,
  emoji, bulk delete and pins.
  - Discord error-code checks move from `discordgo.RESTError` to disgo's REST error type, with the
    same codes (e.g. 50007, 10003, 10013) leading to the same outcomes.
- **Logging.** disgo logs through `slog`. Route it into the existing logrus logger at matching
  levels so operators see gateway warnings and errors as they do today.
- **Dependencies.** Remove discordgo and the `replace`; `go mod tidy`.
- **disgo version.** Use the newest tagged release at the time of the port. v0.20.0 (6 Nov 2026)
  is current, and `main` is 28 commits ahead with gateway close/reconnect fixes (#538, #676, #680,
  #686). If those are still unreleased when Phase 2 starts, pin a `main` commit and say why in a
  `go.mod` comment.
- **Tests.** The 43 test files that build discordgo values move to disgo values, or to Phase 1
  types where that is what they test. The mapper/parity suites must not change in Phase 2; if they
  need to, the port has changed behaviour.

### Verification for Phase 2

The full gate after each task, plus a manual smoke test on a test guild before the PR is opened.
The PR includes the checklist with results:

- `!command` in a DM and in a registered channel; refused in an unregistered channel.
- A slash command with autocomplete; a deferred reply with follow-ups.
- Button clicks: a poracle action and a thread join.
- A member gaining and losing a role (event path), and one `!poracle-admin reconcile` sweep.
- `!autocreate` creating channels and a picker thread; `!channel add/remove`; `!webhook add`;
  `!role`; `!poracle-clean`; `!poracle-emoji`.
- Thread keep-alive.
- Deleting a registered channel and a registered thread: the row is auto-disabled and the admin
  notice is posted. This is new behaviour from `GUILDS`; before the port, check once on the current
  release that it really doesn't happen today.
- `/api/config` guild resolution and the startup guild log still list guild names.
- Split-bot mode with a bad `command_token` stops startup with a fatal error.
- Gateway reconnect after the network drops (resume, no duplicated commands).
- A message with an unknown component type is handled with no error.

## Left to the builder

- The exact shape and names of the Phase 1 types and interfaces, and how each phase is split into
  tasks and commits.
- How to bridge slog to logrus.
- Which disgo client constructor and options to use, and the event listener style
  (`bot.NewListenerFunc` vs `handler` router).
- Where the snowflake/string conversion helpers live.

## Calls made while writing this (check these)

- Slash commands are re-registered once, in the cutover release.
- An ID that fails to convert to a snowflake is treated as "not found", never as a panic.
- Keep our own panic recover around handlers even though disgo has one.
- disgo version: the newest tag, or a pinned `main` commit if the gateway fixes since v0.20.0
  are still unreleased.
- slog output from disgo goes into the logrus logger.
