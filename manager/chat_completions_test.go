package manager

import (
	"bufio"
	"chat/channel"
	"chat/connection"
	"chat/globals"
	"context"
	"database/sql"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/pkoukk/tiktoken-go"
)

type relayTestTokenizer struct{}

func (relayTestTokenizer) LoadTiktokenBpe(string) (map[string]int, error) {
	ranks := make(map[string]int, 256)
	for i := 0; i < 256; i++ {
		ranks[string([]byte{byte(i)})] = i
	}
	return ranks, nil
}

func newTestRelay(t *testing.T, providerURL string, handlerDone chan struct{}) *httptest.Server {
	t.Helper()
	tiktoken.SetBpeLoader(relayTestTokenizer{})
	t.Cleanup(func() { tiktoken.SetBpeLoader(tiktoken.NewDefaultBpeLoader()) })

	cache := redis.NewClient(&redis.Options{
		MaxRetries: -1,
		Dialer: func(context.Context, string, string) (net.Conn, error) {
			return nil, io.EOF
		},
	})
	t.Cleanup(func() { _ = cache.Close() })

	oldConduit, oldCharge, oldPlan, oldCache := channel.ConduitInstance, channel.ChargeInstance, channel.PlanInstance, connection.Cache
	t.Cleanup(func() {
		channel.ConduitInstance, channel.ChargeInstance, channel.PlanInstance, connection.Cache = oldConduit, oldCharge, oldPlan, oldCache
	})

	model := globals.GPT3Turbo
	channel.ConduitInstance = &channel.Manager{
		Models: []string{model},
		PreflightSequence: map[string]channel.Sequence{
			model: {
				{Type: globals.OpenAIChannelType, Endpoint: providerURL, Secret: "test-key", Reflect: &map[string]string{}, Retry: 2},
				{Type: globals.OpenAIChannelType, Endpoint: providerURL, Secret: "test-key", Reflect: &map[string]string{}, Priority: 1},
			},
		},
	}
	channel.ChargeInstance = &channel.ChargeManager{}
	channel.PlanInstance = &channel.PlanManager{}
	connection.Cache = cache

	router := gin.New()
	router.POST("/v1/chat/completions", func(c *gin.Context) {
		defer close(handlerDone)
		c.Set("db", (*sql.DB)(nil))
		c.Set("cache", cache)
		sendStreamTranshipmentResponse(c, RelayForm{Model: model, Stream: true}, nil, "test", 0, nil, false)
	})
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	return server
}

func TestRelayStreamCompletion(t *testing.T) {
	for _, tt := range []struct {
		name       string
		upstream   string
		wantBody   string
		wantStatus int
	}{
		{"success", `data: {"choices":[{"delta":{"content":"hello"}}]}` + "\n\ndata: [DONE]\n\n", "data: [DONE]", http.StatusOK},
		{"empty", "data: [DONE]\n\n", "no response", http.StatusServiceUnavailable},
		{"provider error", "data: invalid JSON\n\n", "parser error", http.StatusServiceUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, tt.upstream)
			}))
			t.Cleanup(provider.Close)
			relay := newTestRelay(t, provider.URL, make(chan struct{}))
			client := relay.Client()
			client.Timeout = 2 * time.Second
			resp, err := client.Post(relay.URL+"/v1/chat/completions", "application/json", nil)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil || resp.StatusCode != tt.wantStatus || !strings.Contains(string(body), tt.wantBody) {
				t.Fatalf("status = %d, body = %s, err = %v", resp.StatusCode, body, err)
			}
			if tt.wantStatus == http.StatusOK && !strings.Contains(string(body), `"finish_reason":"stop"`) {
				t.Errorf("missing final chunk in %s", body)
			}
		})
	}
}

func TestRelayStreamCancellation(t *testing.T) {
	const chunk = `data: {"choices":[{"delta":{"content":"first chunk"}}]}` + "\n\n"
	upstreamDone := make(chan struct{})
	releaseUpstream := make(chan struct{})
	var attempts int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&attempts, 1) != 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		defer close(upstreamDone)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, chunk)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-releaseUpstream:
		}
	}))
	t.Cleanup(provider.Close)

	handlerDone := make(chan struct{})
	relay := newTestRelay(t, provider.URL, handlerDone)
	t.Cleanup(func() { close(releaseUpstream) })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, relay.URL+"/v1/chat/completions", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := relay.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || !strings.Contains(line, "first chunk") {
		t.Fatalf("first SSE line = %q, err = %v", line, err)
	}
	cancel()

	select {
	case <-upstreamDone:
	case <-time.After(2 * time.Second):
		t.Error("upstream stream did not exit after downstream cancellation")
	}
	select {
	case <-handlerDone:
	case <-time.After(2 * time.Second):
		t.Error("relay handler did not exit after downstream cancellation")
	}
	if got := atomic.LoadInt32(&attempts); got != 1 {
		t.Errorf("provider received %d requests, want 1", got)
	}
}
