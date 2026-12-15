package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	pkgplugins "github.com/goharbormaster/harbormaster/pkg/plugins"
)

type captured struct {
	payloads []map[string]any
	statuses []int
}

// newTestBarrelman points the barrelman at a fake Telegram API.
// respond is called per request (1-based) and returns the HTTP
// status + body to send back.
func newTestBarrelman(t *testing.T, parseMode string, respond func(call int) (int, string)) (*TelegramBarrelman, *captured) {
	t.Helper()
	cap := &captured{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(raw, &payload)
		cap.payloads = append(cap.payloads, payload)
		status, body := respond(len(cap.payloads))
		cap.statuses = append(cap.statuses, status)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(ts.Close)

	tb := &TelegramBarrelman{}
	if err := tb.Init(map[string]string{
		"botToken":  "test-token",
		"chatId":    "424366780",
		"parseMode": parseMode,
	}); err != nil {
		t.Fatal(err)
	}
	tb.apiBase = ts.URL
	return tb, cap
}

const parseErrBody = `{"ok":false,"error_code":400,"description":"Bad Request: can't parse entities: Character '.' is reserved and must be escaped with the preceding '\\'"}`

// rejectFirstParse returns a Telegram-style parse rejection for the
// first call, then 200 — simulating the reported production failure.
func rejectFirstParse(call int) (int, string) {
	if call == 1 {
		return http.StatusBadRequest, parseErrBody
	}
	return http.StatusOK, `{"ok":true}`
}

func TestMarkdownV2EscapesReservedCharacters(t *testing.T) {
	tb, cap := newTestBarrelman(t, "MarkdownV2", rejectFirstParse)
	err := tb.Notify(pkgplugins.Alert{
		Severity:    "critical",
		Title:       "Job failed.",
		Body:        "VM test-control-plane-01.k8s.local exited (code 255): pi=3.14!",
		ClusterName: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(cap.payloads) != 2 {
		t.Fatalf("requests = %d, want 2 (as-is rejected, escaped retry)", len(cap.payloads))
	}
	// First attempt sends the text as-is (intentional markup contract).
	if first, _ := cap.payloads[0]["text"].(string); !strings.Contains(first, "Job failed.") || strings.Contains(first, `Job failed\.`) {
		t.Errorf("first attempt text = %q, want unescaped", first)
	}
	got := cap.payloads[1]
	if got["parse_mode"] != "MarkdownV2" {
		t.Fatalf("parse_mode = %v, want MarkdownV2", got["parse_mode"])
	}
	text, _ := got["text"].(string)
	for _, want := range []string{
		`Job failed\.`,
		`test\-control\-plane\-01\.k8s\.local`,
		`\(code 255\)`,
		`pi\=3\.14\!`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("text %q does not contain escaped %q", text, want)
		}
	}
	// No unescaped '.' may remain (every dot must be preceded by '\').
	for i := 0; i < len(text); i++ {
		if text[i] == '.' && (i == 0 || text[i-1] != '\\') {
			t.Errorf("unescaped '.' at %d in %q", i, text)
			break
		}
	}
	// Spaces must NOT be escaped (invalid in MarkdownV2).
	if strings.Contains(text, `\ `) {
		t.Errorf("space was escaped in %q", text)
	}
}

func TestParseModeRejectedRetriesAsPlainText(t *testing.T) {
	respond := func(call int) (int, string) {
		if call <= 2 {
			return http.StatusBadRequest, parseErrBody
		}
		return http.StatusOK, `{"ok":true}`
	}
	tb, cap := newTestBarrelman(t, "MarkdownV2", respond)
	if err := tb.Notify(pkgplugins.Alert{Severity: "warning", Title: "odd <entity>", Body: "x"}); err != nil {
		t.Fatalf("Notify = %v, want success after plain retry", err)
	}
	if len(cap.payloads) != 3 {
		t.Fatalf("requests = %d, want 3 (as-is, escaped, plain)", len(cap.payloads))
	}
	last := cap.payloads[2]
	if _, ok := last["parse_mode"]; ok {
		t.Errorf("plain retry payload must omit parse_mode: %v", last)
	}
	if text, _ := last["text"].(string); !strings.Contains(text, "odd <entity>") {
		t.Errorf("plain retry text = %q, want unescaped original", text)
	}
}

func TestHTMLEscapesMarkupCharacters(t *testing.T) {
	tb, cap := newTestBarrelman(t, "HTML", rejectFirstParse)
	if err := tb.Notify(pkgplugins.Alert{Severity: "info", Title: "a <b> & c", Body: "x > y"}); err != nil {
		t.Fatal(err)
	}
	if len(cap.payloads) != 2 {
		t.Fatalf("requests = %d, want 2 (as-is rejected, escaped retry)", len(cap.payloads))
	}
	text, _ := cap.payloads[1]["text"].(string)
	for _, want := range []string{"&lt;b&gt;", "&amp;", "x &gt; y"} {
		if !strings.Contains(text, want) {
			t.Errorf("text %q does not contain %q", text, want)
		}
	}
	if strings.Contains(text, "<b>") {
		t.Errorf("text %q still contains raw markup", text)
	}
}

func TestOtherErrorsAreNotRetried(t *testing.T) {
	tb, cap := newTestBarrelman(t, "MarkdownV2", func(int) (int, string) {
		return http.StatusUnauthorized, `{"ok":false,"description":"Unauthorized"}`
	})
	err := tb.Notify(pkgplugins.Alert{Severity: "info", Title: "x"})
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("Notify err = %v, want HTTP 401", err)
	}
	if len(cap.payloads) != 1 {
		t.Fatalf("requests = %d, want 1 (no retry on non-parse errors)", len(cap.payloads))
	}
}
