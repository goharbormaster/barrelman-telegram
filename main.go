package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	pkgplugins "github.com/goharbormaster/harbormaster/pkg/plugins"
	"github.com/hashicorp/go-plugin"
)

const telegramAPIBase = "https://api.telegram.org"

// TelegramBarrelman delivers alerts via the Telegram Bot API.
// Connection fields (Settings → Barrelmen): botToken, chatId,
// optional parseMode (HTML | MarkdownV2).
type TelegramBarrelman struct {
	botToken  string
	chatID    string
	parseMode string
	client    *http.Client
	// apiBase is overridable in tests; Init defaults it.
	apiBase string
}

// canonicalParseMode normalizes the configured parse mode (Telegram
// is case-sensitive) and reports whether we escape for it.
func canonicalParseMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "markdownv2":
		return "MarkdownV2"
	case "html":
		return "HTML"
	default:
		return strings.TrimSpace(mode)
	}
}

// markdownV2Reserved are the characters Telegram's MarkdownV2 style
// treats as syntax; in plain text each must be backslash-escaped or
// sendMessage fails with HTTP 400 ("can't parse entities: Character
// '.' is reserved...") — alert titles/bodies/names routinely contain
// dots, underscores and hyphens.
const markdownV2Reserved = "\\_*[]()~`>#+-=|{}.!"

func escapeMarkdownV2(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 16)
	for _, r := range s {
		if strings.ContainsRune(markdownV2Reserved, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// escapeTelegramHTML escapes plain text for Telegram's HTML parse
// mode (& < > are markup there and would break or inject formatting).
func escapeTelegramHTML(s string) string {
	return strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
	).Replace(s)
}

func (t *TelegramBarrelman) GetSchema() ([]pkgplugins.ConnFieldSchema, error) {
	return []pkgplugins.ConnFieldSchema{
		{Key: "botToken", Hint: "Bot token from @BotFather for the alert bot (stored write-only).", Label: "Bot token", Labels: map[string]string{"en": "Bot token"}, Type: "password", Required: true},
		{Key: "chatId", Hint: "Target chat ID (user, group, or channel, e.g. -1001234567890) the bot posts alerts to.", Label: "Chat ID", Labels: map[string]string{"en": "Chat ID"}, Type: "text", Required: true},
		{Key: "parseMode", Hint: "Parse mode for message formatting: HTML or MarkdownV2 (empty = plain text, safest; formatted templates retry unescaped on parse errors).", Label: "Parse mode (optional)", Labels: map[string]string{"en": "Parse mode (optional)"}, Type: "select", Options: []string{"HTML", "MarkdownV2"}},
	}, nil
}

func (t *TelegramBarrelman) Init(config map[string]string) error {
	t.botToken = strings.TrimSpace(config["botToken"])
	t.chatID = strings.TrimSpace(config["chatId"])
	t.parseMode = canonicalParseMode(config["parseMode"])
	t.client = &http.Client{Timeout: 30 * time.Second}
	if t.apiBase == "" {
		t.apiBase = telegramAPIBase
	}
	return nil
}

// postMessage sends one sendMessage payload and returns the HTTP
// status + a bounded slice of the response body.
func (t *TelegramBarrelman) postMessage(payload map[string]any) (int, string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, "", err
	}
	base := t.apiBase
	if base == "" {
		base = telegramAPIBase
	}
	url := fmt.Sprintf("%s/bot%s/sendMessage", base, t.botToken)
	resp, err := t.client.Post(url, "application/json", bytes.NewReader(raw))
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, strings.TrimSpace(string(body)), nil
}

func (t *TelegramBarrelman) Notify(alert pkgplugins.Alert) error {
	if t.botToken == "" || t.chatID == "" {
		return fmt.Errorf("telegram barrelman: botToken and chatId are required")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[%s] %s", strings.ToUpper(alert.Severity), alert.Title)
	if alert.Body != "" {
		fmt.Fprintf(&b, "\n%s", alert.Body)
	}
	if alert.ClusterName != "" {
		fmt.Fprintf(&b, "\nCluster: %s", alert.ClusterName)
	}
	if alert.JobID != "" {
		fmt.Fprintf(&b, "\nJob: %s (%s)", alert.Action, alert.JobID)
	}
	text := b.String()
	// Delivery chain for formatted modes:
	//  1. text as-is (templates may intentionally emit markup);
	//  2. on Telegram's HTTP 400 "can't parse entities", the same
	//     text escaped for the mode (plain alert text routinely
	//     contains MarkdownV2-reserved characters like '.', '_');
	//  3. on a further parse rejection, plain text without
	//     parse_mode, so the alert still gets delivered.
	// Unknown/empty modes send the text verbatim in one attempt.
	type attempt struct {
		text       string
		parseMode  string
		escapeName string
	}
	attempts := []attempt{{text: text, parseMode: t.parseMode}}
	if t.parseMode != "" {
		escaped := text
		switch t.parseMode {
		case "MarkdownV2":
			escaped = escapeMarkdownV2(text)
		case "HTML":
			escaped = escapeTelegramHTML(text)
		}
		if escaped != text {
			attempts = append(attempts, attempt{text: escaped, parseMode: t.parseMode, escapeName: "escaped"})
		}
		attempts = append(attempts, attempt{text: text, escapeName: "plain"})
	}
	var status int
	var body string
	for i, att := range attempts {
		payload := map[string]any{
			"chat_id":                  t.chatID,
			"text":                     att.text,
			"disable_web_page_preview": true,
		}
		if att.parseMode != "" {
			payload["parse_mode"] = att.parseMode
		}
		var err error
		status, body, err = t.postMessage(payload)
		if err != nil {
			return err
		}
		if status >= 200 && status < 300 {
			return nil
		}
		// Only parse rejections advance the chain; other errors
		// (401, 429, 5xx) are reported as-is.
		if !(status == http.StatusBadRequest && strings.Contains(body, "parse")) {
			break
		}
		if i+1 < len(attempts) {
			slog.Warn("telegram parse_mode rejected, retrying", "from", att.escapeName, "to", attempts[i+1].escapeName, "error", body)
		}
	}
	return fmt.Errorf("telegram sendMessage HTTP %d: %s", status, body)
}

// pluginLoggerHandler renders JSON log lines in the hclog shape the
// go-plugin host expects (@message/@level keys, lowercase level).
func pluginLoggerHandler() slog.Handler {
	return slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{
		Level: slog.LevelDebug,
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			switch a.Key {
			case slog.MessageKey:
				a.Key = "@message"
			case slog.LevelKey:
				a.Key = "@level"
				a.Value = slog.StringValue(strings.ToLower(a.Value.String()))
			}
			return a
		},
	})
}

func main() {
	slog.SetDefault(slog.New(pluginLoggerHandler()))
	plugin.Serve(&plugin.ServeConfig{
		HandshakeConfig: pkgplugins.Handshake,
		Plugins: map[string]plugin.Plugin{
			pkgplugins.AlerterPluginName: &pkgplugins.AlerterPlugin{Impl: &TelegramBarrelman{}},
		},
	})
}
