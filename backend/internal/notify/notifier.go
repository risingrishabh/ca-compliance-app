package notify

import (
	"context"
	"fmt"
	"log/slog"
	"net/smtp"
	"strings"

	"github.com/google/uuid"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/sse"
)

type Alert struct {
	CompanyID uuid.UUID
	Recipient string
	Subject   string
	Body      string
	EventType string
	EntityID  string
}

// Notifier abstracts alert delivery: SMTP email in Web mode and SSE/desktop notifications in Offline mode.
type Notifier interface {
	Send(ctx context.Context, alert Alert) error
}

type SSENotifier struct {
	Broker *sse.Broker
}

func (n *SSENotifier) Send(_ context.Context, alert Alert) error {
	if n.Broker == nil {
		return nil
	}
	evt := alert.EventType
	if evt == "" {
		evt = "alert.notification"
	}
	n.Broker.Publish(sse.Event{
		Type:      evt,
		CompanyID: alert.CompanyID.String(),
		EntityID:  alert.EntityID,
	})
	return nil
}

type SMTPConfig struct {
	Host string
	Port int
	User string
	Pass string
	From string
}

type SMTPNotifier struct {
	Cfg    SMTPConfig
	Logger *slog.Logger
}

func (n *SMTPNotifier) Send(_ context.Context, alert Alert) error {
	if strings.TrimSpace(n.Cfg.Host) == "" || strings.TrimSpace(alert.Recipient) == "" {
		return nil
	}
	addr := fmt.Sprintf("%s:%d", n.Cfg.Host, n.Cfg.Port)
	var auth smtp.Auth
	if n.Cfg.User != "" {
		auth = smtp.PlainAuth("", n.Cfg.User, n.Cfg.Pass, n.Cfg.Host)
	}
	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s\r\n",
		n.Cfg.From, alert.Recipient, alert.Subject, alert.Body)
	if err := smtp.SendMail(addr, auth, n.Cfg.From, []string{alert.Recipient}, []byte(msg)); err != nil {
		if n.Logger != nil {
			n.Logger.Warn("smtp alert dispatch failed", slog.String("recipient", alert.Recipient), slog.String("error", err.Error()))
		}
		return err
	}
	return nil
}

// MultiNotifier dispatches to all configured channels (e.g. SSE + SMTP) without failing if one is unconfigured.
type MultiNotifier struct {
	Channels []Notifier
}

func (m *MultiNotifier) Send(ctx context.Context, alert Alert) error {
	var firstErr error
	for _, ch := range m.Channels {
		if ch == nil {
			continue
		}
		if err := ch.Send(ctx, alert); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
