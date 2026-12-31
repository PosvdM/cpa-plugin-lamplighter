package notify

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/config"
)

// rawServer answers every connection with response as it is and returns its
// base URL.
func rawServer(t *testing.T, response string) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				if req, err := http.ReadRequest(bufio.NewReader(conn)); err == nil {
					io.Copy(io.Discard, req.Body)
					io.WriteString(conn, response)
				}
			}()
		}
	}()
	return "http://" + l.Addr().String()
}

// The body of a failed Bark answer is not shown, whatever it repeats of the
// URL; a reason the Bark server is known to give is named.
func TestBarkErrorsLeaveOutTheAnswer(t *testing.T) {
	for _, c := range []struct {
		name, key    string
		status       int
		answer, want string
	}{
		{"unknown key", "devKEY123", 400, `{"code":400,"message":"failed to get device token: failed to get [devKEY123] device token from database","timestamp":1}`, "Bark HTTP 400：设备密钥无效或未注册"},
		{"code in a 200", "devKEY123", 200, `{"code":400,"message":"failed to get device token: failed to get [devKEY123] device token from database"}`, "Bark 返回 code=400：设备密钥无效或未注册"},
		{"push failed", "devKEY123", 500, `{"code":500,"message":"push failed: BadDeviceToken"}`, "Bark HTTP 500：APNs 拒绝推送（BadDeviceToken）"},
		{"unknown APNs reason", "devKEY123", 500, `{"code":500,"message":"push failed: devKEY123"}`, "Bark HTTP 500：APNs 推送失败"},
		{"no JSON", "devKEY123", 404, `<p>Cannot GET /devKEY123/t/b</p>`, "Bark HTTP 404"},
		{"short key", "ab1", 404, `no ab1`, "Bark HTTP 404"},
		{"encoded key", "a%2Bb", 404, `no a+b, a%2bb`, "Bark HTTP 404"},
		{"cut off", "devKEY123", 502, `{"message":"devKEY1`, "Bark HTTP 502"},
		{"message of another type", "devKEY123", 200, `{"code":400,"message":["devKEY123"]}`, "Bark 返回 code=400"},
		{"other code", "devKEY123", 200, `{"code":500,"message":"devKEY123"}`, "Bark 返回 code=500"},
	} {
		server, _ := captureServer(t, c.status, c.answer)
		err := (&Bark{URL: server.URL + "/" + c.key}).Send(context.Background(), Message{Title: "t", Body: "b"})
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: got %v, want %s", c.name, err, c.want)
		}
	}
}

// What the server sends in place of an HTTP answer, or in a Location that
// does not parse, is not shown either.
func TestTransportErrorsLeaveOutWhatTheServerSent(t *testing.T) {
	for _, response := range []string{
		"no such key: ab1\r\n\r\n",
		"HTTP/1.1 ab1 Bad\r\n\r\n",
		"HTTP/1.1 200 OK\r\nab1 no colon\r\n\r\n",
		"HTTP/1.1 200 OK\r\n ab1: x\r\n\r\n",
		"HTTP/1.1 302 Found\r\nLocation: http://[ab1/%zz\r\nContent-Length: 0\r\n\r\n",
		"HTTP/1.1 200 OK\r\nTransfer-Encoding: ab1\r\n\r\n",
	} {
		base := rawServer(t, response)
		w, err := NewWebhook(config.Webhook{URL: base + "/ab1"})
		if err != nil {
			t.Fatal(err)
		}
		_, webhookErr := w.Deliver(context.Background(), testMessage)
		barkErr := (&Bark{URL: base + "/ab1"}).Send(context.Background(), testMessage)
		for _, err := range []error{webhookErr, barkErr} {
			if err == nil || strings.Contains(err.Error(), "ab1") || !strings.Contains(err.Error(), "推送失败: ") {
				t.Errorf("%q: %v", response, err)
			}
		}
	}
}

// A failure to connect keeps its cause, for the reader and for errors.Is.
func TestTransportErrorsKeepTheCause(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(200 * time.Millisecond) }))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := (&Bark{URL: server.URL + "/key"}).Send(ctx, testMessage); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "deadline exceeded") {
		t.Fatalf("err %v", err)
	}
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	if err := (&Bark{URL: closed.URL + "/key"}).Send(context.Background(), testMessage); err == nil || !strings.Contains(err.Error(), "dial tcp 127.0.0.1") {
		t.Fatalf("err %v", err)
	}
}

// deliver sends the test message with a webhook made of cfg to a server
// that answers with status and response.
func deliver(t *testing.T, cfg config.Webhook, status int, response string) (string, error) {
	t.Helper()
	server, _ := captureServer(t, status, response)
	cfg.URL = server.URL + cfg.URL
	w, err := NewWebhook(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return w.Deliver(context.Background(), testMessage)
}

// The answer to a body that is no JSON object or array sent as JSON is not
// shown, while the status and success_json are checked as ever.
func TestWebhookHidesTheAnswerToAnOpaqueBody(t *testing.T) {
	form := map[string]string{"content-type": "application/x-www-form-urlencoded"}
	for _, c := range []struct {
		body    string
		headers map[string]string
	}{
		{"chat_id=42&sendkey=ab1&text={{text}}", form},
		{"chat_id=42&sendkey=ab1&text={{text}}", nil},
		{"ab1 {{text}}", nil},
		{`"ab1"`, nil},
		{"42", nil},
		{`{"key":"ab1",}`, nil},
		{`{"key":"ab1","n":{{priority}}}`, map[string]string{"Content-Type": "application/json"}},
		{`{"key":"ab1"}`, form},
		{`{"key":"ab1"}`, map[string]string{"Content-Type": "text/plain; name=json"}},
	} {
		for _, r := range []struct {
			status         int
			response, want string
		}{
			{400, "bad request: chat_id=42&sendkey=ab1", "Webhook HTTP 400"},
			{200, "sendkey=ab1", "Webhook 响应不是 JSON 对象，无法检查 success_json"},
			{200, `{"code":1,"msg":"%61b1"}`, "Webhook 响应不符合 success_json（code）"},
			{200, `{"code":0,"key":"ab1"}`, ""},
		} {
			cfg := config.Webhook{URL: "/", Body: c.body, Headers: c.headers, SuccessJSON: map[string]any{"code": 0}}
			snippet, err := deliver(t, cfg, r.status, r.response)
			got := ""
			if err != nil {
				got = err.Error()
			}
			if snippet != "" || got != r.want {
				t.Errorf("%s, answer %s: response %q, error %q, want %q", c.body, r.response, snippet, got, r.want)
			}
		}
	}
}

// The answer to a JSON body is shown without the settings it repeats, also
// escaped, and without a token that the cut would leave a part of.
func TestWebhookShowsTheAnswerToAJSONBody(t *testing.T) {
	filler := strings.Repeat("x ", 90)
	for _, c := range []struct{ body, response, want string }{
		{"", "chat not found", "chat not found"},
		{`{"chat_id":987654321,"text":"{{text}}"}`, "chat 987654321 not found", "chat [redacted] not found"},
		{`[{"key":"a/b+c=\"d\""}]`, `a%2Fb%2Bc%3D%22d%22 {"k":"a/b+c=\"d\""}`, `[redacted] {"k":"[redacted]"}`},
		{`{"text":"{{text}}"}`, filler + strings.Repeat("Ab1", 20), filler + "…"},
	} {
		snippet, err := deliver(t, config.Webhook{URL: "/", Body: c.body}, 400, c.response)
		if snippet != c.want || err == nil || err.Error() != "Webhook HTTP 400: "+c.want {
			t.Errorf("%s: response %q, error %v, want %q", c.body, snippet, err, c.want)
		}
	}
}
