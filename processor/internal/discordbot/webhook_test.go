package discordbot

import (
	"encoding/json"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	_ "github.com/go-sql-driver/mysql"
	"github.com/jmoiron/sqlx"

	"github.com/pokemon/poracleng/processor/internal/bot"
	"github.com/pokemon/poracleng/processor/internal/config"
	"github.com/pokemon/poracleng/processor/internal/store"
)

// webhookRESTStub adds channel webhook listing and creation to the
// messaging stub. Other REST calls panic on the nil embedded interface.
type webhookRESTStub struct {
	messagingRESTStub
	existing []discord.Webhook
	created  []discord.WebhookCreate
	createIn []snowflake.ID
	newHook  string // JSON for the webhook CreateWebhook returns
}

func (s *webhookRESTStub) GetWebhooks(channelID snowflake.ID, _ ...rest.RequestOpt) ([]discord.Webhook, error) {
	return s.existing, nil
}

func (s *webhookRESTStub) CreateWebhook(channelID snowflake.ID, wc discord.WebhookCreate, _ ...rest.RequestOpt) (*discord.IncomingWebhook, error) {
	s.createIn = append(s.createIn, channelID)
	s.created = append(s.created, wc)
	var wh discord.IncomingWebhook
	if err := json.Unmarshal([]byte(s.newHook), &wh); err != nil {
		return nil, err
	}
	return &wh, nil
}

func unmarshalWebhook(t *testing.T, raw string) discord.Webhook {
	t.Helper()
	var w discord.UnmarshalWebhook
	if err := json.Unmarshal([]byte(raw), &w); err != nil {
		t.Fatal(err)
	}
	return w.Webhook
}

// webhookTestBot builds a bot whose DB is unreachable, so the "name in use"
// count query fails fast and leaves the count at 0.
func webhookTestBot(t *testing.T, stub rest.Rest) (*Bot, *store.MockHumanStore) {
	t.Helper()
	db, err := sqlx.Open("mysql", "u:p@tcp(127.0.0.1:1)/x")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	humans := store.NewMockHumanStore()
	cfg := &config.Config{}
	cfg.Discord.Admins = []string{"444"}
	b := &Bot{rest: stub}
	b.Cfg = cfg
	b.DB = db
	b.Humans = humans
	return b, humans
}

func TestWebhookAdd_CreatesAndStoresExactURL(t *testing.T) {
	stub := &webhookRESTStub{
		messagingRESTStub: messagingRESTStub{dmChannel: 555},
		existing: []discord.Webhook{
			unmarshalWebhook(t, `{"id":"700","type":1,"name":"Other","token":"other-token"}`),
		},
		newHook: `{"id":"123456789012345678","type":1,"name":"Poracle","token":"tok-ABC_def"}`,
	}
	b, humans := webhookTestBot(t, stub)

	b.handleWebhook(guildMessage("111", "222", "333", "444"), []string{"add", "name:hooky"})

	const wantURL = "https://discord.com/api/webhooks/123456789012345678/tok-ABC_def"
	if len(stub.created) != 1 || stub.created[0].Name != bot.PoracleWebhookName || stub.createIn[0] != 222 {
		t.Fatalf("CreateWebhook calls = %+v in %v", stub.created, stub.createIn)
	}
	h, _ := humans.Get(wantURL)
	if h == nil {
		t.Fatalf("no human stored under %q", wantURL)
	}
	if h.Type != bot.TypeWebhook || h.Name != "hooky" || !h.Enabled {
		t.Errorf("stored human = %+v", h)
	}
	if len(stub.sent) != 1 || stub.sent[0].channel != 555 ||
		stub.sent[0].msg.Content != "I created a new webhook Poracle "+wantURL {
		t.Errorf("DM sends = %+v", stub.sent)
	}
	if len(stub.reactions) != 1 || stub.reactions[0] != "222/111/✅" {
		t.Errorf("reactions = %v", stub.reactions)
	}
}

func TestWebhookAdd_ReusesExistingPoracleWebhook(t *testing.T) {
	stub := &webhookRESTStub{
		messagingRESTStub: messagingRESTStub{dmChannel: 555},
		existing: []discord.Webhook{
			unmarshalWebhook(t, `{"id":"987654321098765432","type":1,"name":"Poracle","token":"existing-tok"}`),
		},
	}
	b, humans := webhookTestBot(t, stub)

	b.handleWebhook(guildMessage("111", "222", "333", "444"), []string{"add", "name:hooky"})

	const wantURL = "https://discord.com/api/webhooks/987654321098765432/existing-tok"
	if len(stub.created) != 0 {
		t.Errorf("created a webhook although one exists: %+v", stub.created)
	}
	if h, _ := humans.Get(wantURL); h == nil {
		t.Fatalf("no human stored under %q", wantURL)
	}
	if len(stub.sent) != 1 || stub.sent[0].msg.Content != "There is an existing Poracle webhook "+wantURL {
		t.Errorf("DM sends = %+v", stub.sent)
	}
}

func TestWebhookCreate_InvalidChannelIDMakesNoRequest(t *testing.T) {
	stub := &webhookRESTStub{}
	b, _ := webhookTestBot(t, stub)

	// A channel ID that is not a snowflake is "not found": the existing
	// "Failed to fetch webhooks" path, whose reply also can't be sent.
	b.handleWebhookCreate(guildMessage("111", "not-a-snowflake", "333", "444"), "")

	if len(stub.created) != 0 || len(stub.sent) != 0 {
		t.Errorf("requests made: created=%v sent=%v", stub.created, stub.sent)
	}
}
