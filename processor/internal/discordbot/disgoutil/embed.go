package disgoutil

import (
	"encoding/json"
	"time"

	"github.com/disgoorg/disgo/discord"
	log "github.com/sirupsen/logrus"
)

// JSONEmbed is the lenient decode shape for embed JSON written by DTS
// templates and command replies. It keeps the timestamp as text, so one that
// is not RFC 3339 does not fail the whole embed the way decoding straight
// into discord.Embed would. It matches the embed JSON Poracle accepted before
// the disgo port field for field.
type JSONEmbed struct {
	URL         string             `json:"url,omitempty"`
	Type        string             `json:"type,omitempty"`
	Title       string             `json:"title,omitempty"`
	Description string             `json:"description,omitempty"`
	Timestamp   string             `json:"timestamp,omitempty"`
	Color       int                `json:"color,omitempty"`
	Footer      *JSONEmbedFooter   `json:"footer,omitempty"`
	Image       *JSONEmbedMedia    `json:"image,omitempty"`
	Thumbnail   *JSONEmbedMedia    `json:"thumbnail,omitempty"`
	Video       *JSONEmbedMedia    `json:"video,omitempty"`
	Provider    *JSONEmbedProvider `json:"provider,omitempty"`
	Author      *JSONEmbedAuthor   `json:"author,omitempty"`
	Fields      []*JSONEmbedField  `json:"fields,omitempty"`
}

// JSONEmbedFooter is an embed footer.
type JSONEmbedFooter struct {
	Text         string `json:"text,omitempty"`
	IconURL      string `json:"icon_url,omitempty"`
	ProxyIconURL string `json:"proxy_icon_url,omitempty"`
}

// JSONEmbedMedia is an embed image, thumbnail or video.
type JSONEmbedMedia struct {
	URL      string `json:"url,omitempty"`
	ProxyURL string `json:"proxy_url,omitempty"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
}

// JSONEmbedProvider is an embed provider.
type JSONEmbedProvider struct {
	URL  string `json:"url,omitempty"`
	Name string `json:"name,omitempty"`
}

// JSONEmbedAuthor is an embed author.
type JSONEmbedAuthor struct {
	URL          string `json:"url,omitempty"`
	Name         string `json:"name,omitempty"`
	IconURL      string `json:"icon_url,omitempty"`
	ProxyIconURL string `json:"proxy_icon_url,omitempty"`
}

// JSONEmbedField is an embed field.
type JSONEmbedField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline,omitempty"`
}

// embedTimestampLayouts are the timestamp forms accepted from reply JSON:
// RFC 3339, a numeric zone without a colon, and no zone (read as UTC).
var embedTimestampLayouts = []string{time.RFC3339, "2006-01-02T15:04:05Z0700", "2006-01-02T15:04:05"}

func parseEmbedTimestamp(s string) (time.Time, bool) {
	for _, layout := range embedTimestampLayouts {
		if ts, err := time.Parse(layout, s); err == nil {
			return ts, true
		}
	}
	return time.Time{}, false
}

// Embed converts e field by field. disgo keeps the timestamp as a time; one
// that doesn't parse is dropped (with a warning) rather than dropping the
// embed. A footer with no text is left out: Discord requires the text.
func (e *JSONEmbed) Embed() discord.Embed {
	out := discord.Embed{
		URL:         e.URL,
		Type:        discord.EmbedType(e.Type),
		Title:       e.Title,
		Description: e.Description,
		Color:       e.Color,
	}
	if e.Timestamp != "" {
		if ts, ok := parseEmbedTimestamp(e.Timestamp); ok {
			out.Timestamp = &ts
		} else {
			log.Warnf("discord bot: embed timestamp %q not recognised, dropped", e.Timestamp)
		}
	}
	if f := e.Footer; f != nil && f.Text != "" {
		out.Footer = &discord.EmbedFooter{Text: f.Text, IconURL: f.IconURL, ProxyIconURL: f.ProxyIconURL}
	}
	if i := e.Image; i != nil {
		out.Image = &discord.EmbedResource{URL: i.URL, ProxyURL: i.ProxyURL, Width: i.Width, Height: i.Height}
	}
	if t := e.Thumbnail; t != nil {
		out.Thumbnail = &discord.EmbedResource{URL: t.URL, ProxyURL: t.ProxyURL, Width: t.Width, Height: t.Height}
	}
	if v := e.Video; v != nil {
		out.Video = &discord.EmbedResource{URL: v.URL, Width: v.Width, Height: v.Height}
	}
	if p := e.Provider; p != nil {
		out.Provider = &discord.EmbedProvider{Name: p.Name, URL: p.URL}
	}
	if a := e.Author; a != nil {
		out.Author = &discord.EmbedAuthor{Name: a.Name, URL: a.URL, IconURL: a.IconURL, ProxyIconURL: a.ProxyIconURL}
	}
	for _, f := range e.Fields {
		if f == nil {
			continue
		}
		field := discord.EmbedField{Name: f.Name, Value: f.Value}
		if f.Inline {
			inline := true
			field.Inline = &inline
		}
		out.Fields = append(out.Fields, field)
	}
	return out
}

// DecodeEmbed decodes one embed object. ok is false when the JSON does not
// decode.
func DecodeEmbed(raw json.RawMessage) (discord.Embed, bool) {
	var e JSONEmbed
	if json.Unmarshal(raw, &e) != nil {
		return discord.Embed{}, false
	}
	return e.Embed(), true
}

// DecodeEmbeds decodes an array of embed objects, skipping nulls. ok is false
// when the JSON does not decode.
func DecodeEmbeds(raw json.RawMessage) ([]discord.Embed, bool) {
	var list []*JSONEmbed
	if json.Unmarshal(raw, &list) != nil {
		return nil, false
	}
	out := make([]discord.Embed, 0, len(list))
	for _, e := range list {
		if e != nil {
			out = append(out, e.Embed())
		}
	}
	return out, true
}
