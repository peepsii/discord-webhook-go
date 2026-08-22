package discordwebhook

// Component represents a Discord message component such as a button or a
// select menu. It is a raw map so that any component type can be constructed
// without a rigid struct hierarchy.
type Component map[string]interface{}

// ComponentEmoji represents an emoji displayed inside a component (e.g. on
// a button label).
type ComponentEmoji struct {
	ID       string `json:"id,omitempty"`
	Name     string `json:"name,omitempty"`
	Animated bool   `json:"animated,omitempty"`
}

// Button style constants accepted by NewButton.
const (
	// ButtonPrimary is the blurple (brand) style.
	ButtonPrimary = 1
	// ButtonSecondary is the grey style.
	ButtonSecondary = 2
	// ButtonSuccess is the green style.
	ButtonSuccess = 3
	// ButtonDanger is the red style.
	ButtonDanger = 4
	// ButtonLink is a link button that navigates to a URL instead of sending
	// a custom ID interaction. Requires a non-empty url argument.
	ButtonLink = 5
)

// NewButton creates a button component. Pass a customID for interactive
// buttons (styles 1–4) or a url for link buttons (style 5). The emoji
// argument is optional and may be nil.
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
