package notify

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFromEnv(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if n, err := FromEnv(env(nil)); n != nil || err != nil {
		t.Fatalf("nothing set: %v %v", n, err)
	}
	if _, err := FromEnv(env(map[string]string{"TELEGRAM_BOT_TOKEN": "x"})); err == nil {
		t.Fatal("a token without a chat ID should be an error")
	}
	n, err := FromEnv(env(map[string]string{"TELEGRAM_BOT_TOKEN": "x", "TELEGRAM_CHAT_ID": "1"}))
	if err != nil || n.Channels() != "Telegram" {
		t.Fatalf("telegram: %v %v", n, err)
	}
}

func TestTelegramSend(t *testing.T) {
	var path, chat, text string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, chat, text = r.URL.Path, r.FormValue("chat_id"), r.FormValue("text")
	}))
	defer srv.Close()
	n := start([]channel{{"Telegram", telegram(srv.URL, "tok", "42")}}, 0)
	n.Send("NEW LIMIT ORDER\nLimit 100\n")
	n.Close(5 * time.Second)
	if path != "/bottok/sendMessage" || chat != "42" || text != "NEW LIMIT ORDER\nLimit 100" {
		t.Fatalf("got %q %q %q", path, chat, text)
	}
	if w := n.Warnings(); len(w) != 0 {
		t.Fatal(w)
	}
}

func TestFailureIsRetriedReportedAndHidesToken(t *testing.T) {
	tries := 0
	n := start([]channel{{"test", func(string, string) error { tries++; return errors.New("down") }}}, 0)
	n.Send("x")
	n.Close(5 * time.Second)
	n.Send("after close is ignored")
	if tries != attempts || len(n.Warnings()) != 1 {
		t.Fatalf("tries %d, warnings %v", tries, n.Warnings())
	}
	err := telegram("http://127.0.0.1:1", "secret-token", "1")("", "x")
	if err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("token leaked or no error: %v", err)
	}
}
