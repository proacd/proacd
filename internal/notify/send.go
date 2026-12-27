// Package notify delivers the messages of the hub to Slack, Telegram and, through Resend, email.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

// SecretKey is the key of the Secret of a channel.
const SecretKey = "token"

const (
	keyText   = "text"
	slackHost = "hooks.slack.com"
	timeout   = 10 * time.Second
)

// The names and versions of a message are marked, so each service can show them as code.
const (
	codeStart = "\x02"
	codeEnd   = "\x03"
)

var (
	unmarked  = strings.NewReplacer(codeStart, "", codeEnd, "")
	backticks = strings.NewReplacer(codeStart, "`", codeEnd, "`")
	codeTags  = strings.NewReplacer(codeStart, "<code>", codeEnd, "</code>")
)

func code(value string) string { return codeStart + unmarked.Replace(value) + codeEnd }

// asHTML writes a text for the services that read HTML.
func asHTML(text string) string { return codeTags.Replace(html.EscapeString(text)) }

// Message is what is sent: a title, the details, and where to look in the hub.
type Message struct {
	Title string
	Body  string
	URL   string
}

func (m Message) text() string {
	return strings.TrimSpace(m.Title + "\n" + m.Body + "\n" + m.URL)
}

// Sender delivers messages. The addresses of the services are only changed by tests.
type Sender struct {
	Client      *http.Client
	TelegramAPI string
	ResendAPI   string
}

// NewSender gives a Sender that talks to the real services and follows no redirect.
func NewSender() *Sender {
	return &Sender{
		Client: &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
		TelegramAPI: "https://api.telegram.org",
		ResendAPI:   "https://api.resend.com",
	}
}

// CheckSlackWebhook refuses an address that is not an incoming webhook of Slack.
func CheckSlackWebhook(address string) error {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Host != slackHost {
		return errors.New("the webhook must be an address of https://" + slackHost)
	}
	return nil
}

// Send delivers a message to a channel. An error never carries the token, which some addresses hold.
func (s *Sender) Send(ctx context.Context, spec gitopsv1alpha1.NotificationChannelSpec, token string, m Message) error {
	switch spec.Type {
	case gitopsv1alpha1.ChannelSlack:
		if err := CheckSlackWebhook(token); err != nil {
			return err
		}
		escape := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
		return s.post(ctx, "Slack", token, "", map[string]any{keyText: backticks.Replace(escape.Replace(m.text()))})
	case gitopsv1alpha1.ChannelTelegram:
		return s.post(ctx, "Telegram", s.TelegramAPI+"/bot"+url.PathEscape(token)+"/sendMessage", "",
			map[string]any{"chat_id": spec.ChatID, keyText: asHTML(m.text()), "parse_mode": "HTML"})
	case gitopsv1alpha1.ChannelEmail:
		return s.post(ctx, "Resend", s.ResendAPI+"/emails", token,
			map[string]any{
				"from": spec.From, "to": spec.To, "subject": unmarked.Replace(m.Title),
				keyText: unmarked.Replace(m.text()), "html": strings.ReplaceAll(asHTML(m.text()), "\n", "<br>"),
			})
	default:
		return fmt.Errorf("unknown kind of channel %q", spec.Type)
	}
}

func (s *Sender) post(ctx context.Context, service, address, bearer string, body any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(data))
	if err != nil {
		return errors.New("the address of " + service + " is not valid")
	}
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	res, err := s.Client.Do(req)
	if err != nil {
		return errors.New("could not reach " + service)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= http.StatusOK && res.StatusCode < http.StatusMultipleChoices {
		return nil
	}
	// The answer says what is wrong, such as a chat that was not found or a domain that is not verified.
	answer, _ := io.ReadAll(io.LimitReader(res.Body, 300))
	return fmt.Errorf("%s answered %d: %s", service, res.StatusCode, strings.TrimSpace(string(answer)))
}
