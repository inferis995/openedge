package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/netguard"
)

// slackChannel sends alarm notifications to a Slack channel via Incoming Webhook.
type slackChannel struct {
	enabled    bool
	webhookURL string
	client     *http.Client
}

func newSlackChannel(cfg map[string]string) Channel {
	url := strings.TrimSpace(cfg["notif_slack_webhook_url"])
	enabled := strings.EqualFold(cfg["notif_slack_enabled"], "true") && url != ""
	return &slackChannel{
		enabled:    enabled,
		webhookURL: url,
		// The URL is an administrator's: dialed under the outbound policy.
		client: netguard.NewClient(10 * time.Second),
	}
}

func (s *slackChannel) Name() string  { return "slack" }
func (s *slackChannel) Enabled() bool { return s.enabled }

func (s *slackChannel) Send(ctx context.Context, e *Event) error {
	emoji := severityEmoji(e.Severity)
	color := severityColor(e.Severity)
	statusText := "🔴 ACTIVE"
	if e.Status == "CLEARED" {
		statusText = "✅ CLEARED"
		color = "#278F5B"
	}

	payload := map[string]interface{}{
		"attachments": []map[string]interface{}{
			{
				"color": color,
				"blocks": []map[string]interface{}{
					{
						"type": "section",
						"text": map[string]string{
							"type": "mrkdwn",
							"text": fmt.Sprintf(
								"%s *OpenEdge Alarm — %s*\n*Tag*: %s\n*Status*: %s\n*Severity*: %s\n*Message*: %s\n*Value*: %.4g (threshold: %.4g)\n*Time*: %s",
								emoji,
								strings.ToUpper(e.Severity),
								e.TagAlias,
								statusText,
								e.Severity,
								e.Description,
								e.Value,
								e.Threshold,
								e.OccurredAt.Format(time.RFC3339),
							),
						},
					},
				},
			},
		},
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("slack marshal: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.webhookURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("slack request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("slack post: %w", withoutURL(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return refused(resp.StatusCode, "slack returned %d", resp.StatusCode)
	}
	return nil
}

func severityEmoji(sev string) string {
	switch sev {
	case "critical":
		return "🚨"
	case "high":
		return "⚠️"
	case "medium":
		return "🔶"
	default:
		return "ℹ️"
	}
}

func severityColor(sev string) string {
	switch sev {
	case "critical":
		return "#D82018"
	case "high":
		return "#D57113"
	case "medium":
		return "#F09800"
	default:
		return "#1674CA"
	}
}
