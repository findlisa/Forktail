package pty

import (
	"regexp"
	"strings"
)

var ansiRegexp = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[()][0-9A-Za-z]|\x1b[@-Z\\-_]`)

var waitingPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\[y/n\]`),
	regexp.MustCompile(`(?i)\(y/n\)`),
	regexp.MustCompile(`(?i)\[yes/no\]`),
	regexp.MustCompile(`(?i)\b(approve|allow once|allow always|continue\?|proceed\?|do you want to|press enter|enter to confirm)\b`),
	regexp.MustCompile(`确认|是否继续|允许|批准`),
}

// StripANSI removes common ANSI/VT escape sequences for lightweight prompt detection.
func StripANSI(s string) string {
	return ansiRegexp.ReplaceAllString(s, "")
}

// InferQuietStatus determines whether a quiet alive terminal is waiting for confirmation or idle.
func InferQuietStatus(recentOutput []byte) string {
	clean := StripANSI(string(recentOutput))
	clean = strings.ReplaceAll(clean, "\r", "\n")
	lines := strings.Split(clean, "\n")

	// Inspect the last few non-empty lines.
	checked := 0
	for i := len(lines) - 1; i >= 0 && checked < 4; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		checked++
		if strings.HasPrefix(line, "? ") {
			return "waiting"
		}
		for _, re := range waitingPatterns {
			if re.MatchString(line) {
				return "waiting"
			}
		}
	}
	return "idle"
}
