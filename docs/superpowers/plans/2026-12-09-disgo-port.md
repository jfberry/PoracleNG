# disgo Port Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Move the processor's Discord gateway/command side from discordgo (jfberry fork) to `github.com/disgoorg/disgo`, with no change users can see except the deliberate `GUILDS` intent.

**Architecture:**
- Phase 1, on discordgo: move slash interaction options and autocomplete output onto Poracle-owned types, put a small client interface in front of Discord access outside `internal/discordbot`, and route every cache read through `Bot` accessors.
- Phase 2: port the REST callers to a disgo `rest.Rest` client while the discordgo gateway still runs, then swap the gateway, events, interactions and definitions in one task, and remove discordgo.
- Everything happens on one branch and goes out as one PR. Each task passes the gate before the next starts.

**Tech Stack:** Go 1.27.4, disgo (newest tag; see Task 7), golangci-lint v2.15.0, Docker for the toolchain.

**Spec:** `docs/superpowers/specs/2026-12-09-disgo-port-design.md`

## Global Constraints

- One branch (`feat/disgo-port`, which also carries the spec and this plan), one PR to `develop`. No separate discordgo PRs.
- Work only in the worktree `/home/james/PoracleNG/.worktrees/disgo-port`. Never switch branches in the main checkout.
- Gate after every task, from `processor/`:
  `go build ./... && go vet ./... && go test -count=1 ./... && golangci-lint run ./...`
  Run it in Docker:
  `docker run --rm -v /home/james/PoracleNG:/home/james/PoracleNG -w /home/james/PoracleNG/.worktrees/disgo-port/processor -v poracle-gomod:/go/pkg/mod -v poracle-gocache:/root/.cache/go-build -v poracle-gobin:/go/bin golang:1.27.4 bash -c 'git config --global --add safe.directory "*"; <gate>'`
- Commit with `git -c "user.name=James Berry" -c user.email=james@coppermoth.com commit …`, ending the message with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
- IDs stay `string` everywhere outside `internal/discordbot` (and its subpackages) and `internal/discordroles`. A string that fails to parse as a snowflake is treated as "not found", never a panic.
- No config, DB, on-disk cache, slash command name/option/choice/localization, or permission-model changes.
- Intents after the cutover: guild messages, direct messages, guild members, message content, guild message reactions, **plus `GUILDS`**.
- Keep `recoverHandler` (or an equivalent Poracle recover) around every event handler after the swap.
- `internal/delivery` and the Telegram bot are out of scope.
- From Task 2 onward, the mapper and parity tests' **expected token outputs never change**. Only how their inputs are built may change.
- Rebase on `origin/develop` after Task 6 and before opening the PR.

## Review Focus

1. **An autocomplete value for an integer or boolean option arrives as a partial string.** It must still reach the focused handler as text, as today. Pinned in Task 1 (`TestFromDiscordgo_FocusedNonStringKeepsText`).
2. **A slash command with no options, or a subcommand group with a bare subcommand** (`/summary quest now`, `/area show`). It must map exactly as today. Pinned in Task 1 (converter) and the Task 2 parity fixtures.
3. **An ID from config or the DB that isn't a valid snowflake** (typo, Telegram ID in a Discord field). Lookups must report not-found, not panic. Pinned in Task 7 (`TestParseID_Invalid`) and the Task 9 callers.
4. **Discord REST errors keep their meaning** (50007 cannot DM, 10003 unknown channel, 10007 unknown member, 10013 unknown user), so disable and cleanup paths still fire. Pinned in Task 7 (`TestRESTErrorCode`).
5. **A gateway reconnect must resume without replaying commands**, and split-bot startup with a bad `command_token` must stay fatal. Pinned in Task 11 (`TestStartup_SplitBotBadTokenFatal`), plus the manual smoke test in Task 12.

---

## Phase 1: seams on discordgo

### Task 1: Flat slash `Invocation` type and discordgo converter

**Files:**
- Create: `processor/internal/discordbot/slash/slashopt/invocation.go`. This is a leaf package, so `mappers` (imported by `slash`) can use it without an import cycle.
- Create: `processor/internal/discordbot/slash/invocation_discordgo.go` (deleted in Task 11)
- Test: `processor/internal/discordbot/slash/slashopt/invocation_test.go` (the `Value`/`Invocation` getters) and `processor/internal/discordbot/slash/invocation_test.go` (the converter and format)

**Interfaces:**
- Produces (package `slashopt`):

```go
package slashopt

type OptionType int // Discord numeric option types
const (
    OptionString  OptionType = 3
    OptionInteger OptionType = 4
    OptionBoolean OptionType = 5
)

type Value struct {
    Type OptionType
    Str  string  // string options; also the raw text of a focused non-string option
    Num  float64 // integer options (Discord sends JSON numbers)
    Bool bool
}
func (v Value) String() string // Str
func (v Value) Int() int64     // int64(Num)
func (v Value) IsZero() bool   // mirrors mappers.hasNonZeroValue: ""/<=0/false

type Invocation struct {
    Command string           // top-level command name as Discord sends it (canonical)
    Group   string           // subcommand group name, "" if none
    Sub     string           // subcommand name, "" if none
    Options map[string]Value // leaf options of the invoked (sub)command, by name
    Focused string           // name of the focused option (autocomplete only), "" otherwise
}
func (i Invocation) Get(name string) (Value, bool)
func (i Invocation) String(name string) string // "" when absent
```

- Produces (package `slash`): `func invocationFromDiscordgo(data discordgo.ApplicationCommandInteractionData) slashopt.Invocation`
- Produces (package `slash`): `func formatInvocation(inv slashopt.Invocation) string`. This replaces `formatSlashInvocation`/`appendSlashOptions` and gives `/cmd group sub name:value …` with leaf options sorted by name, so the DM log is deterministic (the only log-format change).

- [ ] **Step 1: Write the failing tests** in `slash/invocation_test.go`:
  - `TestFromDiscordgo_Flat`: `/track` with string `pokemon=pikachu`, int `iv=90`, bool `shiny=true` gives `Sub==""`, `Options["iv"].Int()==90`, `Options["shiny"].Bool`, `String("pokemon")=="pikachu"`.
  - `TestFromDiscordgo_Sub`: `/area add area="a,b"` gives `Sub=="add"`, `String("area")=="a,b"`.
  - `TestFromDiscordgo_GroupBareSub`: `/summary quest now` (group `quest`, subcommand `now`, no leaves) gives `Group=="quest"`, `Sub=="now"`, `len(Options)==0`.
  - `TestFromDiscordgo_FocusedNonStringKeepsText`: integer option `distance` focused with raw value `"12"` (string) gives `Focused=="distance"`, `Options["distance"].Str=="12"`.
  - `TestFormatInvocation_Deterministic`: options `b:2`, `a:x` give `"/track a:x b:2"`.
- [ ] **Step 2: Run them and confirm they fail.** `go test ./internal/discordbot/slash/ -run 'FromDiscordgo|FormatInvocation'`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** `slashopt` and the converter. The converter walks at most two levels (group → sub → leaves). A non-string raw value stored on a string-typed or focused option goes into `Str` via `fmt.Sprint`.
- [ ] **Step 4: Run the tests and confirm they pass,** then run the gate.
- [ ] **Step 5: Commit** `refactor(slash): flat Invocation type for slash options`.

### Task 2: Mappers and parity tests on `Invocation`

**Files:**
- Modify: every non-test file in `processor/internal/discordbot/slash/mappers/` (`registry.go`, `common.go`, and one file per command)
- Modify: every `*_test.go` in that directory (input builders only)
- Modify: `processor/internal/bot/parity_test.go` (`optionsFromMap` → `invocationFromMap`)
- Modify: `processor/internal/bot/commands/slash_token_parity_test.go` (`sopt`/`iopt`/`bopt` build `slashopt.Value`)
- Modify: `processor/internal/discordbot/slash/dispatcher.go:224` (call the mapper with `invocationFromDiscordgo(ic.ApplicationCommandData())`)

**Interfaces:**
- Consumes: `slashopt.Invocation`, `slashopt.Value` (Task 1).
- Produces: `type Mapper func(inv slashopt.Invocation) ([]string, error)`. `Lookup` is unchanged otherwise. `flattenOptions` is deleted. `getString`, `appendDistance`, `hasNonZeroValue`, `emitFlag`, `appendCommonTail` and `appendLocationArea` take `slashopt.Value` / `slashopt.Invocation`.

- [ ] **Step 1: Record the baseline.** Run `go test ./internal/discordbot/slash/mappers/ ./internal/bot/... -count=1 -v 2>&1 | grep -c '^--- PASS'` and note the count.
- [ ] **Step 2: Switch the test input builders first** (mapper tests, `invocationFromMap`, `sopt/iopt/bopt`). Keys `"sub.opt"` / `"group.sub.opt"` / `_bare` map to `Group`/`Sub`/`Options`. Leave every expected token slice untouched. The tests now fail to compile.
- [ ] **Step 3: Port the mappers.**
  - `opts[0]` subcommand checks become `inv.Sub` / `inv.Group`. A missing subcommand returns the same `MapperError` key as today.
  - `sub.Options[0]` and `range sub.Options` name lookups become `inv.String("<name>")`. The leaf names come from `definitions.go`: area→`area`, location→`name`/`place`, info→first option name, profile→`name`/`times`/`profile`, summary→`times`, untrack→`tracking`.
- [ ] **Step 4: Run the tests.** Same command as Step 1. Expected: the same PASS count and no FAIL. `git diff --stat -- '*_test.go'` must show no edits to `want`/expected literals. Check this with `git diff -U0 -- '*_test.go' | grep -E '^\+.*(want|expected)'`, which should return nothing.
- [ ] **Step 5: Run the gate** and check `grep -rl bwmarrin/discordgo internal/discordbot/slash/mappers internal/bot` returns nothing.
- [ ] **Step 6: Commit** `refactor(slash): mappers and parity tests take Invocation`.

### Task 3: Autocomplete on Poracle types

**Files:**
- Modify: the 12 non-test files in `processor/internal/discordbot/slash/autocomplete/` that build `discordgo.ApplicationCommandOptionChoice`, plus their tests
- Modify: `processor/internal/discordbot/slash/dispatcher.go` (`HandleAutocomplete`, `routeAutocomplete`, `focusedOption`, `focusedStringValue`, `siblingOptionString`, `subCommandName`, `userstate*`, `listerChoices`)
- Create: `processor/internal/discordbot/slash/choices_discordgo.go` (deleted in Task 11)

**Interfaces:**
- Consumes: `slashopt.Invocation` (Task 1).
- Produces: every autocomplete function returns `[]autocomplete.Choice` (the existing `{Label, Value string}`), keeping today's label truncation and 25 cap inside the package.
  - `routeAutocomplete(inv slashopt.Invocation, userID, userLang string) []autocomplete.Choice`
  - `func choicesToDiscordgo([]autocomplete.Choice) []*discordgo.ApplicationCommandOptionChoice` is used only at the response.
- The dispatcher helpers are replaced:
  - `focusedOption`/`focusedStringValue` become `inv.Focused` / `inv.Options[inv.Focused].Str`
  - `siblingOptionString(ic, n)` becomes `inv.String(n)`
  - `subCommandName(ic)` becomes `inv.Sub`
  - `HandleCommand`'s `/untrack` reroute uses `inv.Sub`.

- [ ] **Step 1: Write the failing test** `TestRouteAutocomplete_UsesInvocation` in `dispatcher_test.go`. A `/raid` invocation with `Focused:"form"`, `Options{"boss":{Str:"mewtwo"}, "form":{Str:"arm"}}` must return the same choices as today's form autocomplete for that input. Assert the labels and values that the existing form test fixture yields.
- [ ] **Step 2: Run it and confirm it fails** (signature mismatch).
- [ ] **Step 3: Port the autocomplete package and dispatcher helpers** as specified. Existing autocomplete tests change only in the slice element type they compare.
- [ ] **Step 4: Run the gate.** `grep -rl bwmarrin/discordgo internal/discordbot/slash/autocomplete` must return nothing.
- [ ] **Step 5: Commit** `refactor(slash): autocomplete returns Poracle choices`.

### Task 4: `discordroles.Client` and the outside-package seam

**Files:**
- Create: `processor/internal/discordroles/client.go`
- Create: `processor/internal/discordbot/discordroles_client.go` (the discordgo implementation, rewritten in Task 9)
- Modify: `processor/internal/discordroles/roles.go`
- Modify: `processor/internal/api/roles.go`, `api/v2_roles.go`, `api/config_resolve.go`, `api/v2_roles_test.go`
- Modify: `processor/cmd/processor/main.go:21,542,1214`
- Modify: callers `internal/discordbot/bot.go:577`, `role.go:99`, `slash/dispatcher.go:712` (the dispatcher gets a `discordroles.Client` field set in `Attach`)
- Test: `processor/internal/discordroles/roles_test.go`

**Interfaces:**
- Produces (package `discordroles`):

```go
type ChannelType int
const (
    ChannelText ChannelType = 0; ChannelVoice = 2; ChannelCategory = 4; ChannelNews = 5
    ChannelNewsThread = 10; ChannelPublicThread = 11; ChannelPrivateThread = 12
    ChannelStageVoice = 13; ChannelForum = 15
) // Discord's numeric values

type Role    struct{ ID, Name string }
type Guild   struct{ ID, Name string; Roles []Role }
type Member  struct{ Roles []string }
type Channel struct{ ID, Name, GuildID, ParentID string; Type ChannelType }
type User    struct{ ID, Username, GlobalName string }

type Client interface {
    Guild(id string) (*Guild, error)
    GuildRoles(guildID string) ([]Role, error)
    GuildMember(guildID, userID string) (*Member, error)
    GuildMemberRoleAdd(guildID, userID, roleID string) error
    GuildMemberRoleRemove(guildID, userID, roleID string) error
    GuildChannels(guildID string) ([]Channel, error)
    Channel(id string) (*Channel, error)
    User(id string) (*User, error)
    GuildIDs() []string // guilds the gateway knows about (READY list today)
}
```

- `ListUserRolesAcrossGuilds`, `SetUserRole`, `GetUserRoleIDs` and `GetAllChannelIDs` take `c Client` instead of `*discordgo.Session`, with bodies otherwise unchanged.
- `api.RoleDeps.SessionFunc` becomes `ClientFunc func() discordroles.Client`.
- In `api.ResolveDeps`, `DiscordSession`/`DiscordSessionFunc` become `Discord discordroles.Client` / `DiscordFunc func() discordroles.Client`, and `channelTypeName(discordroles.ChannelType)`.
- `func (b *Bot) RolesClient() discordroles.Client` returns the discordgo-backed implementation. `main.go` wires `ClientFunc` from it and returns nil when the bot isn't running. Watch for the typed-nil trap: return an untyped `nil` interface.

- [ ] **Step 1: Write the failing tests** in `roles_test.go`, using a `fakeClient` that implements `Client`:
  - `TestSetUserRole_AddsAndRemovesExclusive`: an exclusive group swap calls `GuildMemberRoleAdd` for the new role and `GuildMemberRoleRemove` for the other.
  - `TestGetAllChannelIDs_FiltersTypes`: text, news, threads and forum are kept; voice and category are dropped.
- [ ] **Step 2: Run them and confirm they fail** (undefined `Client`).
- [ ] **Step 3: Implement** the types, the interface, the port of `roles.go`, the discordgo adapter, the API deps and the `main.go` wiring.
- [ ] **Step 4: Run the gate.** `grep -rl bwmarrin/discordgo --include=*.go cmd internal | grep -v internal/discordbot` must return nothing.
- [ ] **Step 5: Commit** `refactor(discord): discordroles.Client seam; api and main no longer import discordgo`.

### Task 5: Cache reads through `Bot` accessors

**Files:**
- Create: `processor/internal/discordbot/cache_access.go`
- Modify: `bot.go:158,165-166,221,490,494,565`, `clean.go:57`, `autocreate_sync.go:439-440`, `channel_ancestors.go:20`
- Test: `processor/internal/discordbot/cache_access_test.go`

**Interfaces:**
- Produces (on `*Bot`):
  - `botUserID() string`, `botUserName() string` (both "" before READY)
  - `cachedGuildIDs() []string`
  - `cachedMember(guildID, userID string) (roles []string, ok bool)`
  - `cachedChannel(id string) (discordroles.Channel, bool)`
- `channel_ancestors.go` keeps its lookup interface; its cache source calls `cachedChannel` and falls back to REST exactly as today.
- `onMessageCreate`'s nil guard keeps checking `m`, `m.Message` and `m.Author`; the `s.State.User` check becomes `b.botUserID() == ""`.

- [ ] **Step 1: Write the failing test.** `TestCacheAccessors_EmptyBeforeReady`: a `Bot` with a fresh `discordgo.NewState()` gives `botUserID()==""`, `cachedGuildIDs()` empty, and `cachedMember`/`cachedChannel` returning `ok=false`.
- [ ] **Step 2: Run it and confirm it fails.**
- [ ] **Step 3: Implement the accessors** and replace every direct `State.` read listed above. Check with `grep -rn '\.State\.' internal/discordbot internal/api cmd | grep -v _test | grep -v 'state\.State'`, which must return only `cache_access.go`.
- [ ] **Step 4: Run the gate.**
- [ ] **Step 5: Commit** `refactor(discordbot): cache reads go through Bot accessors`.

### Task 6: Phase 1 checkpoint

- [ ] **Step 1: Rebase on develop.** `git fetch origin && git rebase origin/develop`, then fix conflicts and rerun the gate.
- [ ] **Step 2: Confirm the parity outputs are unchanged since the branch base.**
  `git diff origin/develop -- processor/internal/bot/testdata processor/internal/discordbot/slash/testdata` must be empty, and no expected-token literals may have changed (same grep as Task 2 Step 4, against `origin/develop`).
- [ ] **Step 3: Ask the user to run the live check on a test guild with this build:**
  - a text command in a DM;
  - `/track` with pokemon autocomplete;
  - an alert button;
  - deleting a registered channel, which must **not** auto-disable it today.

  Record the results in the plan.

---

## Phase 2: cutover to disgo

### Task 7: disgo dependency and conversion helpers

**Files:**
- Modify: `processor/go.mod`, `processor/go.sum`
- Create: `processor/internal/discordbot/disgoutil/ids.go`, `errors.go`, `slog.go`
- Test: `processor/internal/discordbot/disgoutil/disgoutil_test.go`

**Interfaces:**
- Produces (package `disgoutil`):
  - `func ParseID(s string) (snowflake.ID, bool)`
  - `func IDString(id snowflake.ID) string`
  - `func RESTErrorCode(err error) int` (0 when the error isn't a Discord API error)
  - `func NewSlogLogger() *slog.Logger`, which routes into logrus with slog Debug/Info/Warn/Error mapped to the matching logrus levels

**disgo version:** take the newest tag. If `git log <newest-tag>..main` in disgo still lists #538, #676, #680 or #686 unreleased, pin that `main` commit instead, with a `go.mod` comment naming those PRs.

- [ ] **Step 1: Write the failing tests:**
  - `TestParseID_Invalid`: `""`, `"abc"`, `"-1"` and `"99999999999999999999999"` give `ok=false`.
  - `TestParseID_RoundTrip`: `"123456789012345678"` round-trips through `IDString`.
  - `TestRESTErrorCode`: a `*rest.Error` with code 50007 gives 50007; `errors.New("x")` gives 0; a wrapped `*rest.Error` gives its code.
  - `TestSlogToLogrus`: a slog Warn record appears in a logrus test hook at `WarnLevel` with the message.
- [ ] **Step 2: Run them and confirm they fail.**
- [ ] **Step 3: `go get github.com/disgoorg/disgo@<version>` and implement the helpers.**
- [ ] **Step 4: Run the gate and commit** `build: add disgo; id, error and slog helpers`.

### Task 8: disgo REST client alongside the discordgo gateway

**Files:**
- Modify: `processor/internal/discordbot/bot.go` (add a `rest rest.Rest` field to `Bot`, built in the constructor from the gateway token via `rest.New(rest.NewClient(token, rest.WithLogger(disgoutil.NewSlogLogger())))`)
- Test: `processor/internal/discordbot/bot_rest_test.go`

**Interfaces:**
- Produces: `b.rest rest.Rest`, which all of Task 9 uses. In Task 11 it is replaced by the `bot.Client`'s own `Rest`, with the same field and type.

Temporary state, never released on its own: two REST clients on one token keep separate client-side rate-limit buckets. Both retry on 429, so this is acceptable on the branch until Task 11.

- [ ] **Step 1: Write the failing test.** `TestNewBot_HasRESTClient`: the constructor sets `b.rest != nil` for a non-empty token.
- [ ] **Step 2: Implement, run the gate, and commit** `refactor(discordbot): disgo REST client`.

### Task 9: Port REST callers to disgo (one commit per group)

Each group moves its `s.<RESTCall>` uses to `b.rest`, converting IDs with `disgoutil`. Error-code checks use `disgoutil.RESTErrorCode`. The handler signatures keep receiving discordgo event types until Task 11. Each group ends with the gate and a commit.

| Group | Files | discordgo calls replaced |
|---|---|---|
| 9a roles adapter | `discordroles_client.go` (rewrite of Task 4's adapter on `b.rest` plus `cachedGuildIDs`) | Guild, GuildRoles, GuildMember, GuildMemberRoleAdd/Remove, GuildChannels, Channel, User |
| 9b messaging helpers | `bot.go` reply/DM helpers, `id_export.go`, `clean.go` | ChannelMessageSend/SendComplex/SendEmbed/Delete/Pin, ChannelMessages, ChannelMessagesBulkDelete, MessageReactionAdd, UserChannelCreate |
| 9c channel and webhook commands | `channel.go`, `webhook.go` | Channel, ChannelWebhooks, WebhookCreate, WebhookDelete, GuildChannels |
| 9d role and emoji | `role.go`, `emoji.go` | GuildRoles, GuildRoleCreate, GuildEmojis, GuildEmojiCreate, GuildEmojiDelete |
| 9e autocreate | `autocreate*.go` | GuildChannelCreateComplex (with permission overwrites), ChannelEdit, ChannelDelete, ThreadStartComplex, ThreadMemberAdd, ThreadMember |
| 9f thread keep-alive | `threadkeepalive.go` | GuildThreadsActive, ThreadsPrivateArchived, ChannelEdit |
| 9g reconciliation | `reconciliation.go` | GuildMembers paging (`rest.GetMembers(guildID, 1000, after)`, loop until a short page), GuildMember, GuildMemberRoleRemove, UserChannelCreate |

- For each group, first port that group's existing tests so they build disgo values. Then run them and confirm they fail, port the code, and confirm they pass.
- **9a test:** `TestRolesClient_InvalidIDNotFound`. `GuildMember("guild","not-a-snowflake")` returns a not-found error without calling REST. Use a stub `rest.Rest` whose calls fail the test.
- **9g test:** `TestReconcileMembers_PagesUntilShortPage`. A stub returns pages of 1000, 1000 and 3 members. Assert three calls with `after` = the last ID of each page, and 2003 members gathered.
- After 9g, `grep -n 's\.\(Channel\|Guild\|User\|Thread\|Webhook\|MessageReaction\)' internal/discordbot/*.go | grep -v _test` must list nothing.

### Task 10: Slash definitions and registration on disgo types

**Files:**
- Modify: `processor/internal/discordbot/slash/definitions.go`, `localization.go`, `fingerprint.go`, `registration.go`, `lifecycle.go`, `mentions.go`, plus their tests
- Modify: `processor/internal/discordbot/slash/snapshot_dump_test.go` and `testdata` snapshots if they encode the wire JSON (regenerate them, and check the diff is ordering and omitempty only)

**Interfaces:**
- `Definitions(...)` returns `[]discord.ApplicationCommandCreate`, with each command a `discord.SlashCommandCreate` whose options use disgo's per-type option structs.
- Localization maps become `map[discord.Locale]string`, with the same locale set.
- `Fingerprint([]discord.ApplicationCommandCreate) string` keeps the same algorithm (sort by name, JSON-encode each, sha256, first 16 hex characters).
- Registration bulk-overwrites through `b.rest` (global `SetGlobalCommands`, guild `SetGuildCommands`), keyed and cached as today.

- [ ] **Step 1: Port `definitions_test`/`localization_test` assertions to disgo types first** (same names, descriptions, choices and locales). Confirm they fail to build.
- [ ] **Step 2: Add `TestDefinitionsWireEquivalent`.** For each command, compare the JSON of the old discordgo definition (captured once into `testdata/definitions_wire.json` **before** this change from the current code) with the new disgo JSON, after normalising (unmarshal both into `any`, drop empty fields). They must be equal. This is what proves the port didn't change a name, option or choice.
- [ ] **Step 3: Port the definitions, localization, fingerprint, registration and mentions code.**
- [ ] **Step 4: Run the gate and commit** `refactor(slash): definitions and registration on disgo`.

### Task 11: Gateway, events and interactions swap; remove discordgo

**Files:**
- Modify: `processor/internal/discordbot/bot.go` (session setup, `openWithRetry`, presence, `Close`, the six handlers)
- Modify: `interaction.go`, `buttons.go`, `slash/dispatcher.go`, `slash/context.go`, `slash/reply.go`, `slash/errors.go`, `cache_access.go`, `handler_recover.go`
- Delete: `slash/invocation_discordgo.go`, `slash/choices_discordgo.go`
- Create: `slash/invocation_disgo.go` (`invocationFromDisgo(discord.SlashCommandInteractionData | discord.AutocompleteInteractionData) slashopt.Invocation`)
- Modify: `processor/go.mod` (remove the discordgo require and the `replace` plus its comment; `go mod tidy`)
- Modify: the remaining discordgo-based tests in `internal/discordbot/**`

**Interfaces:**
- **Client:**
  - `disgo.New(token, bot.WithLogger(disgoutil.NewSlogLogger()), bot.WithGatewayConfigOpts(gateway.WithIntents(gateway.IntentGuilds, gateway.IntentGuildMessages, gateway.IntentDirectMessages, gateway.IntentGuildMembers, gateway.IntentMessageContent, gateway.IntentGuildMessageReactions)), bot.WithCacheConfigOpts(cache.WithCaches(cache.FlagGuilds|cache.FlagChannels|cache.FlagMembers)), bot.WithEventListenerFunc(...)×6)`.
  - `Bot.client *bot.Client`; `b.rest = b.client.Rest`.
  - Presence goes through `client.SetPresence`.
- **Events:**

  | Handler | disgo event |
  |---|---|
  | `onMessageCreate` | `*events.MessageCreate` |
  | `onGuildMemberUpdate` | `*events.GuildMemberUpdate` |
  | `onGuildMemberRemove` | `*events.GuildMemberLeave` |
  | `onChannelDelete` | `*events.GuildChannelDelete` |
  | `onThreadDelete` | `*events.ThreadDelete` |
  | `onInteractionCreate` | `*events.ApplicationCommandInteractionCreate`, `*events.AutocompleteInteractionCreate`, `*events.ComponentInteractionCreate` |

  Each listener is wrapped by `recoverHandler`. `recoverHandler` keeps its generic shape, but over `func(E)`.
- **Cache accessors (Task 5)** read `client.Caches` and `client.ID()`. `cachedGuildIDs` returns cached guild IDs plus any still-unready guilds from READY.
- **Replies:**
  - `slash.Send` and the button/thread-join responses use the event's `CreateMessage`/`DeferCreateMessage`, the interaction token REST follow-ups (`rest.CreateFollowupMessage`, `UpdateInteractionResponse`), and the ephemeral flag `discord.MessageFlagEphemeral`.
  - `renderInitial`/`buildReplyPayloads` produce `discord.MessageCreate` / `discord.MessageUpdate`.
- **Startup:**
  - Keep `openWithRetry`'s 1-minute retry, calling `client.OpenGateway(ctx)`.
  - Split-bot mode (`command_token` set) with a failed open still calls `log.Fatalf`; single-bot mode logs and continues.

- [ ] **Step 1: Port the existing handler and reply tests to disgo event values** (`ephemeral_response_test.go`, `buttons_test.go`, `startup_test.go`, `slash/reply_test.go`, `slash/dispatcher_test.go`, `slash/context_test.go`, `handler_recover_test.go`).
- [ ] **Step 2: Add these tests:**
  - `TestStartup_SplitBotBadTokenFatal`: through the existing startup seam in `startup_test.go`, a split-bot open failure takes the fatal path and a single-bot failure doesn't.
  - `TestIntents_IncludeGuilds`: the gateway config built by the bot constructor includes `gateway.IntentGuilds` and the five existing intents.
  - `TestInvocationFromDisgo_MatchesDiscordgoCases`: the same five cases as Task 1, built from disgo interaction data, give identical `Invocation`s.
  - `TestOnChannelDelete_DisablesRegistered`: with a sqlmock DB, `onChannelDelete` runs the `UPDATE humans SET admin_disable = 1 … type = 'discord:channel'` and posts the admin notice. Likewise for `onThreadDelete` with `discord:thread`.
- [ ] **Step 3: Implement the swap and remove discordgo.** `grep -rn bwmarrin --include=*.go --include=go.mod . ` must return nothing.
- [ ] **Step 4: Run the gate.** The mapper/parity tests must pass with no diff to their files since Task 6. Check with `git diff <task-6-commit> -- processor/internal/discordbot/slash/mappers processor/internal/bot/parity_test.go processor/internal/bot/commands/slash_token_parity_test.go`, which must be empty.
- [ ] **Step 5: Commit** `feat(discord): run the gateway on disgo; add GUILDS intent; drop discordgo`.

### Task 12: Docs, changelog, smoke test, PR

**Files:**
- Modify: `CLAUDE.md` (replace discordgo with disgo in the architecture diagram, directory structure, reconciliation and split-bot sections; note `GUILDS`), `README.md` (intents list, if it has one), the changelog/version notes the repo uses for releases
- Modify: this plan (the smoke results)

- [ ] **Step 1: Update the docs.** The changelog entry says: Discord library moved to disgo; deleting a registered channel or thread now auto-disables it and posts an admin notice (new `GUILDS` intent, not privileged, no operator action); slash commands re-register once on first start.
- [ ] **Step 2: Rebase on `origin/develop` and run the gate.**
- [ ] **Step 3: The user runs the smoke checklist** from the spec's "Verification for Phase 2" on a test guild. Record pass/fail for each item here. Any failure goes back to the owning task.
- [ ] **Step 4: Push and open the PR to `develop`** with the smoke results and the changelog text. Link it to the thread.
