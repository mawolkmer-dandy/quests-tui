# Glossary — Quests TUI and Herdr guild

One word, one meaning, in both apps. The TUI owns the quest words; Herdr's
guild mod (`~/.config/herdr-app/mods/guild`) uses them as-is.

| Term | Meaning | Where |
|---|---|---|
| **Tavern** | Home / planning view: areas, campaigns, rooms | TUI home; Herdr's home page (hosts the TUI) |
| **Wilds** | Working view: out on one quest | TUI focus view; Herdr's session view |
| **Venture** | Go from the Tavern/Camp into the Wilds | both |
| **Camp** | Taken-up (active) quests — today's agenda | TUI Camp; Herdr CAMP section |
| **Take up / Set down** | Make a quest active / not active | Herdr quest actions |
| **Resting** | Not active, but sessions still open | Herdr RESTING section |
| **Dismissed** | Sessions put away to resume later | Herdr DISMISSED section |
| **Party** | Agents serving a quest | TUI Sigils section; Herdr quest/space pages |
| **Crew** | Background AI helpers only: Pathfinder, Chronicler, Scribe, Warden, Herald | Herdr |
| **Companions** | Always-on sessions, outside Camp (label `guild=companion`) | Herdr |
| **Wanderers** | Sessions on no quest yet (label `guild=wanderer`) | Herdr |
| **Area** | Persistent sphere grouping campaigns (Errands is the pinned one) | TUI (`model.Area`; on disk still `banners` / `bannerId`) |
| **Campaign** | A project of quests | both |
| **Quest** (main / side) | A unit of work | both |
| **Objective** | A `- ` checklist line in a quest | both |
| **Questboard** | Inbox: quests with no campaign | both |
| **Vault** | Archive | both |
| **Epilogues** | Quests whose PRs all merged | Herdr |
| **Rite** / **Muster** / **Errand** | Recurring quest / scheduled start date / quest under Errands | TUI |
| **Sigils** | A quest's connection panel: Party, Scrolls (Jira), Trails (PRs), Runes (flags), Lookouts (dashboards) | TUI |
| **Guild Hall** | The Herdr layout itself | Herdr |
| **Directory** | The Tavern's left column (code name) | TUI code |

Kept for compatibility: the TUI config key `open_npc` (sound), the JSON keys
`banners` / `bannerId`, Herdr's internal kind values `hall` / `scout`, and the
old `guild=hall` / `guild=scout` labels (still read).
