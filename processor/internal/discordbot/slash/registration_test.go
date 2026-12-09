package slash

import (
	"errors"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
)

// fakeSession stands in for the disgo rest.Rest application-command calls.
type fakeSession struct {
	// called records the scope of every bulk overwrite: "" = global, else
	// the guild id.
	called []string
	// sent records the payload of every bulk overwrite, parallel to called.
	sent [][]discord.ApplicationCommandCreate
	// appIDs records the application id of every call.
	appIDs []snowflake.ID
	// registered is what the Get*Commands calls read back, keyed by guild
	// id ("" = global), so list tests can seed a scope.
	registered map[string][]discord.ApplicationCommand
	listErr    error
}

func (f *fakeSession) SetGlobalCommands(appID snowflake.ID, cmds []discord.ApplicationCommandCreate, _ ...rest.RequestOpt) ([]discord.ApplicationCommand, error) {
	f.called = append(f.called, "")
	f.sent = append(f.sent, cmds)
	f.appIDs = append(f.appIDs, appID)
	return nil, nil
}

func (f *fakeSession) SetGuildCommands(appID, guildID snowflake.ID, cmds []discord.ApplicationCommandCreate, _ ...rest.RequestOpt) ([]discord.ApplicationCommand, error) {
	f.called = append(f.called, guildID.String())
	f.sent = append(f.sent, cmds)
	f.appIDs = append(f.appIDs, appID)
	return nil, nil
}

func (f *fakeSession) GetGlobalCommands(_ snowflake.ID, _ bool, _ ...rest.RequestOpt) ([]discord.ApplicationCommand, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.registered[""], nil
}

func (f *fakeSession) GetGuildCommands(_, guildID snowflake.ID, _ bool, _ ...rest.RequestOpt) ([]discord.ApplicationCommand, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.registered[guildID.String()], nil
}

func TestSyncGlobal(t *testing.T) {
	d := NewDispatcher(Config{Enabled: true, Global: true})
	d.appID = "123"
	fs := &fakeSession{}
	d.commandsAPI = fs

	err := d.SyncCommands()
	if err != nil {
		t.Fatal(err)
	}
	if len(fs.called) != 1 || fs.called[0] != "" {
		t.Errorf("expected global call, got %v", fs.called)
	}
	if fs.appIDs[0] != snowflake.ID(123) {
		t.Errorf("app id = %v, want 123", fs.appIDs[0])
	}
}

func TestSyncGuilds(t *testing.T) {
	d := NewDispatcher(Config{Enabled: true, Global: false, Guilds: []string{"111", "222"}})
	d.appID = "123"
	fs := &fakeSession{}
	d.commandsAPI = fs

	err := d.SyncCommands()
	if err != nil {
		t.Fatal(err)
	}
	if len(fs.called) != 2 || fs.called[0] != "111" || fs.called[1] != "222" {
		t.Errorf("expected guild calls 111,222, got %v", fs.called)
	}
}

// An application or guild id that doesn't parse as a snowflake must never be
// registered under (it would become id 0); the scope is skipped instead, and
// an unparseable application id is reported as ErrSlashNotConfigured.
func TestSyncSkipsUnparseableIDs(t *testing.T) {
	for _, appID := range []string{"", "0", "-5", "app123", "99999999999999999999999"} {
		d := NewDispatcher(Config{Enabled: true, Global: true})
		d.appID = appID
		fs := &fakeSession{}
		d.commandsAPI = fs
		if err := d.SyncCommands(); !errors.Is(err, ErrSlashNotConfigured) {
			t.Errorf("appID %q: err = %v, want ErrSlashNotConfigured", appID, err)
		}
		if len(fs.called) != 0 {
			t.Errorf("appID %q: expected no registration, got %v", appID, fs.called)
		}
	}

	d := NewDispatcher(Config{Enabled: true, Guilds: []string{"g1", "0", "222"}})
	d.appID = "123"
	fs := &fakeSession{}
	d.commandsAPI = fs
	if err := d.SyncCommands(); err != nil {
		t.Errorf("unexpected error %v", err)
	}
	if len(fs.called) != 1 || fs.called[0] != "222" {
		t.Errorf("expected only guild 222, got %v", fs.called)
	}
}

// Clearing sends an empty JSON array, never null.
func TestClearSendsEmptyArray(t *testing.T) {
	d := NewDispatcher(Config{Enabled: true, Guilds: []string{"111"}})
	d.appID = "123"
	fs := &fakeSession{}
	d.commandsAPI = fs
	if err := d.ClearGlobalCommands(); err != nil {
		t.Fatal(err)
	}
	if err := d.ClearGuildCommands(); err != nil {
		t.Fatal(err)
	}
	if err := d.ClearSingleGuild("333"); err != nil {
		t.Fatal(err)
	}
	if len(fs.called) != 3 || fs.called[0] != "" || fs.called[1] != "111" || fs.called[2] != "333" {
		t.Fatalf("calls = %v", fs.called)
	}
	for i, cmds := range fs.sent {
		if cmds == nil || len(cmds) != 0 {
			t.Errorf("call %d sent %v, want empty non-nil slice", i, cmds)
		}
	}
	if err := d.ClearSingleGuild("nope"); err == nil {
		t.Error("expected error clearing an unparseable guild id")
	}
	if len(fs.called) != 3 {
		t.Errorf("unparseable guild must not be cleared, calls = %v", fs.called)
	}
}

// An application ID that is not a snowflake makes no request and returns an
// error wrapping ErrSlashNotConfigured, so !pa slash reports it instead of
// claiming success.
func TestInvalidAppIDReturnsNotConfigured(t *testing.T) {
	d := NewDispatcher(Config{Enabled: true, Global: true, Guilds: []string{"111"}})
	d.appID = "not-a-snowflake"
	fs := &fakeSession{}
	d.commandsAPI = fs
	for name, fn := range map[string]func() error{
		"SyncCommands":        d.SyncCommands,
		"ClearGlobalCommands": d.ClearGlobalCommands,
		"ClearGuildCommands":  d.ClearGuildCommands,
	} {
		err := fn()
		if !errors.Is(err, ErrSlashNotConfigured) {
			t.Errorf("%s: err = %v, want ErrSlashNotConfigured", name, err)
		}
	}
	if len(fs.called) != 0 {
		t.Errorf("requests made with an invalid app ID: %v", fs.called)
	}
}
