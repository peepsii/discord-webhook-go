package discordwebhook

import "encoding/json"

// Embed represents a Discord rich embed.
type Embed struct {
	// Title is the embed title (max 256 chars).
	Title string `json:"title,omitempty"`

	// Type is always "rich" for webhook embeds.
	Type string `json:"type,omitempty"`

	// Description is the embed description (max 4096 chars).
	Description string `json:"description,omitempty"`

	// URL makes the title clickable.
	URL string `json:"url,omitempty"`

	// Timestamp is an ISO 8601 timestamp.
	Timestamp string `json:"timestamp,omitempty"`

	// Color is the embed color as a decimal integer (e.g. 0xFF5733).
	Color int `json:"color,omitempty"`

	// Footer is the embed footer.
	Footer *EmbedFooter `json:"footer,omitempty"`

	// Image is the embed image.
	Image *EmbedImage `json:"image,omitempty"`

	// Thumbnail is the embed thumbnail.
	Thumbnail *EmbedThumbnail `json:"thumbnail,omitempty"`

	// Video is set by Discord for URL embeds.
	Video *EmbedVideo `json:"video,omitempty"`

	// Provider is set by Discord for URL embeds.
	Provider *EmbedProvider `json:"provider,omitempty"`

	// Author is the embed author.
	Author *EmbedAuthor `json:"author,omitempty"`

	// Fields is a list of embed fields (max 25).
	Fields []*EmbedField `json:"fields,omitempty"`
}

// EmbedFooter represents the footer of an embed.
type EmbedFooter struct {
	Text    string `json:"text"`
	IconURL string `json:"icon_url,omitempty"`
}

// EmbedImage represents an image in an embed.
type EmbedImage struct {
	URL    string `json:"url"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

// EmbedThumbnail represents a thumbnail in an embed.
type EmbedThumbnail struct {
	URL    string `json:"url"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

// EmbedVideo represents a video in an embed (set by Discord).
type EmbedVideo struct {
	URL    string `json:"url,omitempty"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

// EmbedProvider represents a provider in an embed (set by Discord).
type EmbedProvider struct {
	Name string `json:"name,omitempty"`
	URL  string `json:"url,omitempty"`
}

// EmbedAuthor represents the author of an embed.
type EmbedAuthor struct {
	Name    string `json:"name"`
	URL     string `json:"url,omitempty"`
	IconURL string `json:"icon_url,omitempty"`
}

// EmbedField represents a field in an embed.
type EmbedField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline,omitempty"`
}

// NewEmbed creates a new Embed with builder pattern.
func NewEmbed() *Embed {
	return &Embed{}
}

func (e *Embed) SetTitle(title string) *Embed      { e.Title = title; return e }
func (e *Embed) SetDescription(desc string) *Embed { e.Description = desc; return e }
func (e *Embed) SetURL(u string) *Embed            { e.URL = u; return e }
func (e *Embed) SetColor(hex int) *Embed           { e.Color = hex; return e }

func (e *Embed) SetColorFromHex(hex string) *Embed {
	if v, err := parseHexColor(hex); err == nil {
		e.Color = v
	}
	return e
}

func (e *Embed) SetTimestamp(t interface{ Format(string) string }) *Embed {
	e.Timestamp = t.Format("2006-01-02T15:04:05.000Z")
	return e
}

func (e *Embed) SetTimestampNow() *Embed { return e.SetTimestamp(timeNowFunc()) }

func (e *Embed) SetFooter(text, iconURL string) *Embed {
	e.Footer = &EmbedFooter{Text: text, IconURL: iconURL}
	return e
}

func (e *Embed) SetImage(imageURL string) *Embed {
	e.Image = &EmbedImage{URL: imageURL}
	return e
}

func (e *Embed) SetThumbnail(thumbnailURL string) *Embed {
	e.Thumbnail = &EmbedThumbnail{URL: thumbnailURL}
	return e
}

func (e *Embed) SetAuthor(name, url, iconURL string) *Embed {
	e.Author = &EmbedAuthor{Name: name, URL: url, IconURL: iconURL}
	return e
}

func (e *Embed) AddField(name, value string, inline bool) *Embed {
	if e.Fields == nil {
		e.Fields = make([]*EmbedField, 0)
	}
	e.Fields = append(e.Fields, &EmbedField{Name: name, Value: value, Inline: inline})
	return e
}

func (e *Embed) AddInlineField(name, value string) *Embed { return e.AddField(name, value, true) }
func (e *Embed) AddFieldBlock(name, value string) *Embed  { return e.AddField(name, value, false) }

func (e *Embed) MarshalJSON() ([]byte, error) {
	type Alias Embed
	return json.Marshal((*Alias)(e))
}
