package discordwebhook

// Component represents a message component (button, select menu, etc.).
type Component map[string]interface{}

// ComponentEmoji represents an emoji used in a component.
type ComponentEmoji struct {
	ID       string `json:"id,omitempty"`
	Name     string `json:"name,omitempty"`
	Animated bool   `json:"animated,omitempty"`
}

// Button styles.
const (
	ButtonPrimary   = 1 // Blurple
	ButtonSecondary = 2 // Grey
	ButtonSuccess   = 3 // Green
	ButtonDanger    = 4 // Red
	ButtonLink      = 5 // Link (requires URL, not customID)
)

// NewButton creates a button component.
func NewButton(style int, label, customID, url string, emoji *ComponentEmoji, disabled bool) Component {
	btn := Component{
		"type":     2,
		"style":    style,
		"label":    label,
		"disabled": disabled,
	}
	if customID != "" {
		btn["custom_id"] = customID
	}
	if url != "" {
		btn["url"] = url
	}
	if emoji != nil {
		btn["emoji"] = emoji
	}
	return btn
}
