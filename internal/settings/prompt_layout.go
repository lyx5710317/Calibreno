package settings

// PromptLayout stores IDs only, so editions without the assistant can retain
// both layouts. A nil list follows recommendations, an empty list hides all.
type PromptLayout struct {
	Home      []string `json:"home,omitzero"`
	Selection []string `json:"selection,omitzero"`
}

// Ordered returns an editable copy of the visible IDs for one surface.
// Unknown IDs stay in the saved layout in case they become available again.
func (p PromptLayout) Ordered(selection bool, available []string) []string {
	order := p.Home
	if selection {
		order = p.Selection
	}
	if order == nil {
		order = available
	}
	remaining := make(map[string]bool, len(available))
	for _, id := range available {
		if id != "" {
			remaining[id] = true
		}
	}
	visible := make([]string, 0, min(len(order), len(remaining)))
	for _, id := range order {
		if remaining[id] {
			visible = append(visible, id)
			delete(remaining, id)
		}
	}
	return visible
}
