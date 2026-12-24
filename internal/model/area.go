package model

// Area is an Area: a persistent sphere (a team, a domain, "Home") that groups
// campaigns and can hold ongoing loose quests directly. Unlike a Campaign a
// Area never "completes" — it's the standing container work flows through.
// A campaign with an empty AreaID is ungrouped (shown at the top of the directory).
type Area struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Icon string `json:"icon,omitempty"`
}
