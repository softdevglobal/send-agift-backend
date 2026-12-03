package services

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"
)

// ModerationAlert is what the team is told about a new report.
type ModerationAlert struct {
	ReportID    string
	TargetLabel string // "a reel comment", "a review"…
	Reason      string // human wording, "Harassment or bullying"
	FromBlock   bool
	Author      string
	Snippet     string
	ReviewURL   string
}

// SendModerationAlert emails one admin about a new report, so it is acted on
// within 24 hours. Each admin and report is sent once.
func (s *EmailService) SendModerationAlert(ctx context.Context, toEmail, toName string, a ModerationAlert) error {
	if s == nil {
		return nil
	}
	content, err := renderModerationAlert(a)
	if err != nil {
		return err
	}
	key := fmt.Sprintf("moderation_alert:%s:%s", a.ReportID, strings.ToLower(toEmail))
	return s.queue(ctx, "moderation_alert", key, toEmail, toName, content)
}

func shortSnippet(text string, max int) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	runes := []rune(text)
	return strings.TrimSpace(string(runes[:max])) + "…"
}

func renderModerationAlert(a ModerationAlert) (*EmailContent, error) {
	heading := "Someone reported " + a.TargetLabel
	if a.FromBlock {
		heading = "Someone blocked the author of " + a.TargetLabel
	}
	lines := []string{"Hi,", "Reason: " + a.Reason}
	if a.Author != "" {
		lines = append(lines, "Posted by: "+a.Author)
	}
	if a.Snippet != "" {
		lines = append(lines, "“"+shortSnippet(a.Snippet, 280)+"”")
	}
	intro := strings.Join(lines, "\n")
	data := map[string]any{
		"Eyebrow": "Content report",
		"Heading": heading,
		"Intro":   intro,
		"CTA":     emailButton{Label: "Review the report", URL: a.ReviewURL},
		"Callout": emailCallout{
			Label: "Act within 24 hours",
			Body:  "Remove the content if it breaks the rules, and suspend the account that posted it.",
		},
	}
	text := fmt.Sprintf("%s\n\n%s\n\nReview the report: %s\n\nAct within 24 hours: remove the content if it breaks the rules, and suspend the account that posted it.",
		heading, strings.Join(lines[1:], "\n"), a.ReviewURL)
	return renderEmail("", emailChangeNoticeContent, "SendAGift report: "+heading,
		"A report is waiting for review.", data, text)
}
