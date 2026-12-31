package web

import "github.com/HenryQW/music-flow/internal/flow"

// settingStep is one step of the path at the top of Settings.
type settingStep struct {
	Icon, Name, Text string
	Settings         []settingNow
}

// settingNow is the present value of one setting. Effects name what the setting
// does, for the template "effect".
type settingNow struct {
	ID, Anchor, Name, Value string
	Effects                 []string
}

// SettingSteps puts each setting at its step, with its present value, so that the
// first screen shows what leaves the app and what works without a person.
func (p Page) SettingSteps() []settingStep {
	match := settingNow{"now-matching", "auto-match-title", "Automatic matching", "Off", []string{"sends"}}
	if p.AutoMatchUnavailable {
		match.Value = "Not readable"
	} else if p.AutoMatchEnabled {
		match.Value = "On"
	}
	approval := settingNow{"now-approval", "automation-title", "Automatic approval", approvalMode(p.Automation), []string{"approves", "sends"}}
	if p.AutomationUnavailable {
		approval.Value = "Not readable"
	}
	find, decide := "Looks for the data of each new song", "You decide"
	if match.Value == "Off" {
		find = "You match each song by hand"
	}
	if approval.Value == "On" {
		decide = "The app approves songs that pass each check. You decide the others"
	}
	steps := []settingStep{
		{"find", "Find", "Source folder, read only", nil},
		{"match", "Match", find, []settingNow{match}},
		{"review", "Review", decide, []settingNow{approval}},
		{"convert", "Convert and check", "Makes and checks the copy", nil},
		{"publish", "Publish", "Library folder", nil},
	}
	if !p.SettingsUnavailable {
		steps[2].Settings = append(steps[2].Settings, settingNow{"now-order", "priority-title", "Which source wins", p.FirstSource(), []string{"keeps-approved"}})
		worker := "Running"
		if p.Settings.Paused {
			worker = "Paused"
		}
		steps[3].Settings = []settingNow{
			{"now-format", "format", "Format of new copies", profileSummary(p.Settings.Profile), []string{"keeps-copies"}},
			{"now-worker", "worker", "Worker", worker, []string{"pause"}},
		}
	}
	return steps
}

// FirstSource names the source that wins first.
func (p Page) FirstSource() string {
	if len(p.Settings.Priority) == 0 {
		return "No source"
	}
	return p.Settings.Priority[0] + " first"
}

// approvalMode is the present mode of automatic approval in plain words.
func approvalMode(a flow.AutomationPolicy) string {
	switch {
	case a.Active():
		return "On"
	case a.DryRun():
		return "Test only"
	case a.Mode == flow.AutomationDryRun:
		return "Test stopped"
	case a.Mode == flow.AutomationActive:
		return "Stopped"
	}
	return "Off"
}
