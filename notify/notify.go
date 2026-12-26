// Package notify sends trade alerts to Telegram and email. Secrets come from environment
// variables, so they never end up in config.json or git.
package notify

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"strings"
	"sync"
	"time"
)

type channel struct {
	name string
	send func(subject, body string) error
}

// Notifier queues alerts and delivers them in the background, so a slow or failing
// service never holds up the monitor.
type Notifier struct {
	channels []channel
	queue    chan string
	done     chan struct{}
	retry    time.Duration

	mu     sync.Mutex
	closed bool
	failed map[string]string // latest failure by channel; cleared by a success
}

const (
	telegramAPI = "https://api.telegram.org"
	timeout     = 15 * time.Second
	attempts    = 3
)

// FromEnv sets up each channel whose variables are present. It returns nil if none are,
// and an error if a channel is only partly set up.
func FromEnv(getenv func(string) string) (*Notifier, error) {
	var chs []channel
	token, chat := getenv("TELEGRAM_BOT_TOKEN"), getenv("TELEGRAM_CHAT_ID")
	switch {
	case token != "" && chat != "":
		chs = append(chs, channel{"Telegram", telegram(telegramAPI, token, chat)})
	case token != "" || chat != "":
		return nil, errors.New("telegram alerts need both TELEGRAM_BOT_TOKEN and TELEGRAM_CHAT_ID")
	}

	host, user, pass, to := getenv("SMTP_HOST"), getenv("SMTP_USER"), getenv("SMTP_PASS"), getenv("ALERT_EMAIL_TO")
	switch {
	case host != "" && user != "" && pass != "" && to != "":
		port := getenv("SMTP_PORT")
		if port == "" {
			port = "587"
		}
		chs = append(chs, channel{"email", email(host, port, user, pass, strings.Split(to, ","))})
	case host != "" || user != "" || pass != "" || to != "":
		return nil, errors.New("email alerts need SMTP_HOST, SMTP_USER, SMTP_PASS and ALERT_EMAIL_TO")
	}
	if len(chs) == 0 {
		return nil, nil
	}
	return start(chs, 2*time.Second), nil
}

func start(chs []channel, retry time.Duration) *Notifier {
	n := &Notifier{channels: chs, queue: make(chan string, 100), done: make(chan struct{}), retry: retry, failed: map[string]string{}}
	go n.run()
	return n
}

// Channels names what alerts go to.
func (n *Notifier) Channels() string {
	names := make([]string, len(n.channels))
	for i, c := range n.channels {
		names[i] = c.name
	}
	return strings.Join(names, " and ")
}

// Send queues a message. The first line is used as the email subject.
func (n *Notifier) Send(text string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return
	}
	select {
	case n.queue <- strings.TrimSpace(text):
	default:
		n.failed["queue"] = "alerts are backed up; one was dropped"
	}
}

// Close stops taking messages and waits up to wait for queued ones to go out.
func (n *Notifier) Close(wait time.Duration) {
	n.mu.Lock()
	if !n.closed {
		n.closed = true
		close(n.queue)
	}
	n.mu.Unlock()
	select {
	case <-n.done:
	case <-time.After(wait):
	}
}

// Warnings lists the channels whose last alert couldn't be delivered.
func (n *Notifier) Warnings() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []string
	for name, msg := range n.failed {
		out = append(out, name+" alert failed: "+msg)
	}
	return out
}

func (n *Notifier) run() {
	defer close(n.done)
	for text := range n.queue {
		subject, _, _ := strings.Cut(text, "\n")
		var wg sync.WaitGroup
		for _, c := range n.channels {
			wg.Add(1)
			go func() {
				defer wg.Done()
				var err error
				for try := 0; try < attempts; try++ {
					if try > 0 {
						time.Sleep(time.Duration(try) * n.retry)
					}
					if err = c.send(subject, text); err == nil {
						break
					}
				}
				n.mu.Lock()
				defer n.mu.Unlock()
				if err != nil {
					n.failed[c.name] = err.Error()
				} else {
					delete(n.failed, c.name)
				}
			}()
		}
		wg.Wait()
	}
}

func telegram(api, token, chat string) func(string, string) error {
	client := &http.Client{Timeout: timeout}
	return func(_, body string) error {
		resp, err := client.PostForm(api+"/bot"+token+"/sendMessage", url.Values{"chat_id": {chat}, "text": {body}})
		if err != nil {
			// The error quotes the address, which contains the token.
			return errors.New(strings.ReplaceAll(err.Error(), token, "<token>"))
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			detail, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
			return fmt.Errorf("%s %s", resp.Status, detail)
		}
		return nil
	}
}

// email sends over SMTP with STARTTLS, usually port 587.
func email(host, port, user, pass string, to []string) func(string, string) error {
	for i := range to {
		to[i] = strings.TrimSpace(to[i])
	}
	return func(subject, body string) error {
		conn, err := (&net.Dialer{Timeout: timeout}).DialContext(context.Background(), "tcp", net.JoinHostPort(host, port))
		if err != nil {
			return err
		}
		_ = conn.SetDeadline(time.Now().Add(timeout))
		c, err := smtp.NewClient(conn, host)
		if err != nil {
			conn.Close()
			return err
		}
		defer c.Close()
		if err := c.StartTLS(&tls.Config{ServerName: host}); err != nil {
			return fmt.Errorf("secure connection: %w", err)
		}
		if err := c.Auth(smtp.PlainAuth("", user, pass, host)); err != nil {
			return err
		}
		if err := c.Mail(user); err != nil {
			return err
		}
		for _, addr := range to {
			if err := c.Rcpt(addr); err != nil {
				return err
			}
		}
		w, err := c.Data()
		if err != nil {
			return err
		}
		if _, err := w.Write(message(user, to, subject, body)); err != nil {
			return err
		}
		if err := w.Close(); err != nil {
			return err
		}
		return c.Quit()
	}
}

func message(from string, to []string, subject, body string) []byte {
	return []byte("From: " + from + "\r\nTo: " + strings.Join(to, ", ") +
		"\r\nSubject: " + mime.QEncoding.Encode("utf-8", subject) +
		"\r\nDate: " + time.Now().Format(time.RFC1123Z) +
		"\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" +
		strings.ReplaceAll(body, "\n", "\r\n") + "\r\n")
}
