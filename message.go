package discordwebhook

import (
	"encoding/json"
)

// Message represents a Discord webhook message payload.
type Message struct {
	// Content is the message text (max 2000 chars).
	Content string `json:"content,omitempty"`

	// Username overrides the webhook's display name (max 80 chars).
	Username string `json:"username,omitempty"`

	// AvatarURL overrides the webhook's avatar.
	AvatarURL string `json:"avatar_url,omitempty"`

	// TTS makes the message be read aloud.
	TTS bool `json:"tts,omitempty"`

	// Embeds is a list of embeds (max 10).
	Embeds []*Embed `json:"embeds,omitempty"`

	// AllowedMentions controls which mentions are processed.
	AllowedMentions *AllowedMentions `json:"allowed_mentions,omitempty"`

	// Components is a list of message components (buttons, select menus).
	Components []Component `json:"components,omitempty"`

	// Attachments is metadata for files sent via multipart.
	// Use NewAttachmentFrom* helpers to create them.
	Attachments []*Attachment `json:"attachments,omitempty"`

	// Flags sets message flags.
	Flags int `json:"flags,omitempty"`

	// ThreadName creates a new thread in a forum channel.
	ThreadName string `json:"thread_name,omitempty"`

	// ThreadID sends the message to a specific thread.
	ThreadID string `json:"thread_id,omitempty"`
}

// hasFiles returns true if any attachment has an actual file reader.
func (m *Message) hasFiles() bool {
	if m == nil {
		return false
	}
	for _, a := range m.Attachments {
		if a.reader != nil {
			return true
		}
	}
	return false
}

// AllowedMentions controls which mentions are processed in the message.
type AllowedMentions struct {
	// Parse is a list of mention types: "roles", "users", "everyone".
	Parse []string `json:"parse,omitempty"`

	// Roles is a list of role IDs to mention (max 100).
	Roles []string `json:"roles,omitempty"`

	// Users is a list of user IDs to mention (max 100).
	Users []string `json:"users,omitempty"`

	// RepliedUser determines whether to mention the author of the replied message.
	RepliedUser bool `json:"replied_user,omitempty"`
}

// Message flag constants.
const (
	FlagSuppressEmbeds        = 1 << 2
	FlagSuppressNotifications = 1 << 12
	FlagIsComponentV2         = 1 << 15
)

func (m *Message) MarshalJSON() ([]byte, error) {
	type Alias Message
	return json.Marshal((*Alias)(m))
}
