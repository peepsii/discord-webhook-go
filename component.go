package discordwebhook

// Component represents a Discord message component such as an action row,
// a button or a select menu. It is a raw map so that any component type can
// be constructed without a rigid struct hierarchy.
type Component map[string]any

// Component type constants.
const (
	ComponentTypeActionRow = 1
	ComponentTypeButton    = 2
)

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

// NewActionRow wraps components (up to 5 buttons) in an action row, which is
// the top-level container Discord requires for buttons in Message.Components.
func NewActionRow(components ...Component) Component {
	if components == nil {
		components = []Component{}
	}
	return Component{
		"type":       ComponentTypeActionRow,
		"components": components,
	}
}

// NewButton creates a button component. Pass a customID for interactive
// buttons (styles 1–4) or a url for link buttons (style 5). The emoji
// argument is optional and may be nil.
func NewButton(style int, label, customID, url string, emoji *ComponentEmoji, disabled bool) Component {
	btn := Component{
		"type":     ComponentTypeButton,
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

// NewLinkButton is a shortcut for a link button (ButtonLink style).
func NewLinkButton(label, url string) Component {
	return NewButton(ButtonLink, label, "", url, nil, false)
}
