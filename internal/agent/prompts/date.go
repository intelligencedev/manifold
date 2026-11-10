package prompts

import (
	"strings"
	"time"
)

const currentDateOpen = "[current_date]"
const currentDateClose = "[/current_date]"

// EnsureCurrentDate adds or refreshes the system clock's local date. Keeping
// this separate from editable instructions prevents base overrides from
// omitting it, while date-only precision keeps prompts stable within a day.
func EnsureCurrentDate(systemPrompt string) string {
	return ensureCurrentDate(systemPrompt, time.Now())
}

func ensureCurrentDate(systemPrompt string, now time.Time) string {
	section := currentDateOpen + "\nCurrent date: " + now.Format(time.DateOnly) +
		"\nTimezone: " + now.Format("MST (UTC-07:00)") + "\n" + currentDateClose
	if start := strings.Index(systemPrompt, currentDateOpen); start >= 0 {
		if end := strings.Index(systemPrompt[start:], currentDateClose); end >= 0 {
			end += start + len(currentDateClose)
			return systemPrompt[:start] + section + systemPrompt[end:]
		}
	}
	return combinePromptSections(systemPrompt, section)
}
