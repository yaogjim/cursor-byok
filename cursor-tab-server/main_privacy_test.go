package main

// Tab 中继的外发合同（发送方与接收方两侧）。
//
// 已明确的合同：只把请求转发给路由表里选定的目标；路由表之外的路径不外发；
// 上游收到的是中继配置的凭据而不是客户端自带的 Authorization/校验和；逐跳头
// （含 Proxy-Authorization）和内部关联头不外发；中继日志只含元数据，
// 不含正文、查询值或任何凭据，目录与文件权限受限。
//
// 使用两个本机接收方（选定目标与未选目标）和合成数据，不访问网络。
// 本文件不对 Cookie 等其它客户端头是否应转发作断言：这是尚未作出决定的外发策略，
// 记录在 docs/testing-coverage-ledger.md 的“待决策”中。

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

type tabReceiver struct {
	server  *httptest.Server
	mu      sync.Mutex
	hits    int
	method  string
	uri     string
	headers http.Header
	body    []byte
}

func newTabReceiver(t *testing.T) *tabReceiver {
	t.Helper()
	receiver := &tabReceiver{}
	receiver.server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Errorf("read receiver body: %v", err)
		}
		receiver.mu.Lock()
		receiver.hits++
		receiver.method, receiver.uri = request.Method, request.URL.RequestURI()
		receiver.headers, receiver.body = request.Header.Clone(), body
		receiver.mu.Unlock()
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte("receiver-ok"))
	}))
	t.Cleanup(receiver.server.Close)
	return receiver
}

func (receiver *tabReceiver) snapshot() (hits int, method, uri string, headers http.Header, body []byte) {
	receiver.mu.Lock()
	defer receiver.mu.Unlock()
	return receiver.hits, receiver.method, receiver.uri, receiver.headers.Clone(), append([]byte(nil), receiver.body...)
}

func TestRelayForwardsOnlyToSelectedTargetWithConfiguredCredentialAndKeepsLogMetadataOnly(t *testing.T) {
	const (
		relayToken     = "relay-configured-secret-4471"
		clientToken    = "client-supplied-secret-9921"
		clientChecksum = "client-supplied-checksum-5530"
		bodyCanary     = "synthetic-tab-body-canary-8842"
		queryToken     = "query-contract-token-1207"
	)
	selected := newTabReceiver(t)
	decoy := newTabReceiver(t)
	recorder, err := openRelayRecorder(t.TempDir())
	if err != nil {
		t.Fatalf("open relay recorder: %v", err)
	}
	handler := newServerAppWithRecorder(
		appConfig{Token: relayToken},
		selected.server.Client(),
		map[string]string{
			"/selected": selected.server.URL + "/selected",
			"/decoy":    decoy.server.URL + "/decoy",
		},
		recorder,
	)

	send := func(path string, withBody bool) *httptest.ResponseRecorder {
		body := io.Reader(nil)
		if withBody {
			body = strings.NewReader(bodyCanary)
		}
		request := httptest.NewRequest(http.MethodPost, "http://relay.local"+path+"?access_token="+queryToken+"&mode=probe", body)
		request.Header.Set("Authorization", "Bearer "+clientToken)
		request.Header.Set("x-cursor-checksum", clientChecksum)
		request.Header.Set("Proxy-Authorization", "Basic proxy-credential-6618")
		request.Header.Set("Connection", "keep-alive")
		request.Header.Set(headerTraceID, "trace-contract")
		request.Header.Set(headerParentSpan, "span-contract")
		request.Header.Set("Content-Type", "application/proto")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	if response := send("/selected", true); response.Code != http.StatusOK || response.Body.String() != "receiver-ok" {
		t.Fatalf("selected route response = %d %q", response.Code, response.Body.String())
	}

	// 选定目标：收到一次，方法/路径/查询/正文原样；凭据是中继配置的，客户端自带值不外发。
	hits, method, uri, headers, body := selected.snapshot()
	if hits != 1 || method != http.MethodPost || uri != "/selected?access_token="+queryToken+"&mode=probe" || string(body) != bodyCanary {
		t.Fatalf("selected receiver hits=%d method=%s uri=%s body=%q", hits, method, uri, body)
	}
	if got := headers.Get("Authorization"); got != "Bearer "+relayToken {
		t.Fatalf("upstream Authorization = %q, want the relay-configured credential", got)
	}
	if got := headers.Get("x-cursor-checksum"); got == "" || got == clientChecksum {
		t.Fatalf("upstream x-cursor-checksum = %q, want a freshly derived value", got)
	}
	for name, values := range headers {
		for _, value := range values {
			if strings.Contains(value, clientToken) || strings.Contains(value, "proxy-credential-6618") {
				t.Errorf("upstream header %s leaked a client-side credential: %q", name, value)
			}
		}
	}
	for _, name := range []string{"Proxy-Authorization", headerTraceID, headerParentSpan} {
		if got := headers.Get(name); got != "" {
			t.Errorf("upstream received %s = %q, want it stripped", name, got)
		}
	}
	if decoyHits, _, _, _, _ := decoy.snapshot(); decoyHits != 0 {
		t.Fatalf("unselected receiver got %d requests, want 0", decoyHits)
	}

	// 路由表之外的路径：404，且任何接收方都不再收到请求。
	if response := send("/not-in-route-table", true); response.Code != http.StatusNotFound {
		t.Fatalf("unlisted route status = %d, want 404", response.Code)
	}
	selectedHits, _, _, _, _ := selected.snapshot()
	decoyHits, _, _, _, _ := decoy.snapshot()
	if selectedHits != 1 || decoyHits != 0 {
		t.Fatalf("after unlisted route: selected hits=%d decoy hits=%d, want 1/0", selectedHits, decoyHits)
	}

	if err := recorder.Close(); err != nil {
		t.Fatalf("close relay recorder: %v", err)
	}
	eventsPath := filepath.Join(recorder.dir, "events.jsonl")
	data, err := os.ReadFile(eventsPath)
	if err != nil {
		t.Fatalf("read relay events: %v", err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		t.Fatal("relay events are empty; the privacy assertions below would be vacuous")
	}
	for name, value := range map[string]string{
		"relay credential":  relayToken,
		"client credential": clientToken,
		"client checksum":   clientChecksum,
		"proxy credential":  "proxy-credential-6618",
		"request body":      bodyCanary,
		"query token":       queryToken,
		"authorization key": "authorization",
	} {
		if strings.Contains(strings.ToLower(string(data)), strings.ToLower(value)) {
			t.Errorf("relay events contain %s", name)
		}
	}
	manifest, err := os.ReadFile(filepath.Join(recorder.dir, "manifest.json"))
	if err != nil {
		t.Fatalf("read relay manifest: %v", err)
	}
	if strings.Contains(string(manifest), relayToken) || strings.Contains(string(manifest), clientToken) {
		t.Error("relay manifest contains a credential")
	}

	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{
			eventsPath: 0o600,
			filepath.Join(recorder.dir, "manifest.json"): 0o600,
			recorder.dir: 0o700,
		} {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != want {
				t.Errorf("%s mode = %o, want %o", filepath.Base(path), got, want)
			}
		}
	}
}

func TestFormatBearerAuthorizationDoesNotDoublePrefixConfiguredToken(t *testing.T) {
	for _, test := range []struct{ input, want string }{
		{"plain-token", "Bearer plain-token"},
		{"  spaced-token  ", "Bearer spaced-token"},
		{"Bearer already-prefixed", "Bearer already-prefixed"},
		{"bearer lowercase-prefixed", "bearer lowercase-prefixed"},
		{"   ", ""},
	} {
		if got := formatBearerAuthorization(test.input); got != test.want {
			t.Errorf("formatBearerAuthorization(%q) = %q, want %q", test.input, got, test.want)
		}
	}
}
