package agents

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"fewpeers/internal/agent"
)

var (
	errAPI            = errors.New("外部助手未能使用指定 API，请检查模型、密钥和额度。未改用订阅")
	errPrivateProcess = errors.New("当前环境无法隔离外部助手，本次没有发送问题")
	apiModelID        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,143}$`)
)

// A single run owns this loopback listener. The CLI sees a disposable token,
// not the user's key. Only the selected endpoint may receive a request and
// only once per explicit grant (initial prompt or successful tool result).
type apiRelay struct {
	server                           *http.Server
	transport                        http.RoundTripper
	base, token, key, path, endpoint string
	target                           agent.Target
	ready                            atomic.Bool
	requests                         atomic.Int32
	modelMS                          atomic.Int64
}

func openRelay(ctx context.Context, target agent.Target, key string, transport http.RoundTripper) (*apiRelay, error) {
	if target.ValidateOptions() != nil || target.Executor == "" || !apiModelID.MatchString(target.Model) ||
		target.Executor == "codex" && target.Effort != "" && !codexAPIEffort(target.Effort) ||
		strings.TrimSpace(key) == "" || len(key) > 16384 || strings.ContainsAny(key, "\x00\r\n") {
		return nil, errAPI
	}
	relay := &apiRelay{key: key, token: rand.Text(), target: target, path: "/responses", transport: transport}
	switch target.Route {
	case "deepseek":
		relay.endpoint = "https://api.deepseek.com/responses"
	case "glm":
		relay.endpoint = "https://open.bigmodel.cn/api/v1/responses"
	case "gemini":
		relay.path = "/v1beta/models/" + target.Model + ":streamGenerateContent?alt=sse"
		relay.endpoint = "https://generativelanguage.googleapis.com" + relay.path
	default:
		return nil, errAPI
	}
	if relay.transport == nil {
		// Use a private transport: no environment proxy, cookies or redirects.
		relay.transport = &http.Transport{DisableKeepAlives: true, TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: 120 * time.Second}
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, errPrivateProcess
	}
	relay.base = "http://" + listener.Addr().String()
	relay.server = &http.Server{Handler: relay, BaseContext: func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 4 * time.Minute, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 32 << 10}
	go func() { _ = relay.server.Serve(listener) }()
	return relay, nil
}

func (relay *apiRelay) close() { _ = relay.server.Close() }
func (relay *apiRelay) allow() { relay.ready.Store(true) }

func (relay *apiRelay) payload(request *http.Request) []byte {
	if request.Method != "POST" || request.RequestURI != relay.path || "http://"+request.Host != relay.base ||
		request.Header.Get("Content-Encoding") != "" || request.Header.Get("Upgrade") != "" {
		return nil
	}
	field, required := "Authorization", "Bearer "+relay.token
	if relay.target.Route == "gemini" {
		field, required = "x-goog-api-key", relay.token
	}
	values := request.Header.Values(field)
	if len(values) != 1 || subtle.ConstantTimeCompare([]byte(values[0]), []byte(required)) != 1 {
		return nil
	}
	const maxBytes = 4 << 20
	raw, err := io.ReadAll(io.LimitReader(request.Body, maxBytes+1))
	if err != nil || len(raw) > maxBytes {
		return nil
	}
	var body object
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if !json.Valid(raw) || decoder.Decode(&body) != nil {
		return nil
	}
	if relay.target.Route == "gemini" {
		// The installed CLI also tries a title-generation model. It has no
		// session tools. Never forward that request, even with the same model.
		if len(arr(body["contents"])) == 0 || len(arr(body["tools"])) == 0 || body["model"] != nil {
			return nil
		}
		if level := relay.target.Effort; level != "" && !strings.EqualFold(level, str(obj(obj(body["generationConfig"])["thinkingConfig"])["thinkingLevel"])) {
			return nil
		}
		// This adapter supports one text response. No native tools, file or
		// command permissions are offered to the external model.
		delete(body, "tools")
		delete(body, "toolConfig")
	} else {
		if body["model"] != relay.target.Model || body["stream"] != true || body["input"] == nil {
			return nil
		}
		if level := relay.target.Effort; level != "" && level != str(obj(body["reasoning"])["effort"]) {
			return nil
		}
	}
	// Reserialize what was checked; duplicate JSON keys cannot reach the API.
	canonical, err := json.Marshal(body)
	if err != nil || len(canonical) > maxBytes {
		return nil
	}
	return canonical
}

func (relay *apiRelay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	payload := relay.payload(r)
	if payload == nil || r.Context().Err() != nil || !relay.ready.CompareAndSwap(true, false) {
		http.Error(w, "request not permitted", http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	upstream, err := http.NewRequestWithContext(ctx, http.MethodPost, relay.endpoint, bytes.NewReader(payload))
	if err != nil {
		http.Error(w, "request unavailable", http.StatusBadRequest)
		return
	}
	upstream.Header.Set("Content-Type", "application/json")
	upstream.Header.Set("Accept", "text/event-stream")
	if relay.target.Route == "gemini" {
		upstream.Header.Set("x-goog-api-key", relay.key)
	} else {
		upstream.Header.Set("Authorization", "Bearer "+relay.key)
	}
	start := time.Now()
	relay.requests.Add(1)
	defer func() { relay.modelMS.Add(elapsedMS(start)) }()
	// RoundTrip issues exactly one HTTP exchange and cannot follow a redirect.
	response, err := relay.transport.RoundTrip(upstream)
	if err != nil {
		http.Error(w, "provider unavailable", http.StatusBadGateway)
		return
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		http.Error(w, "provider did not return a stream", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	controller := http.NewResponseController(w)
	stream := io.LimitReader(response.Body, 32<<20)
	buffer := make([]byte, 16<<10)
	for {
		n, readErr := stream.Read(buffer)
		if n > 0 {
			if _, err := w.Write(buffer[:n]); err != nil {
				return
			}
			if controller.Flush() != nil {
				return
			}
		}
		if readErr != nil {
			return
		}
	}
}
