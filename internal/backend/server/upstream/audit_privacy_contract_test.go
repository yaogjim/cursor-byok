package upstream

// 隐私审计合同（docs/prd_cursor_byok_工作决策基线.md §5.2）的端到端补充断言。
//
// 已明确的合同：专用观察器只记录事件类型/状态/错误类别/耗时、目标 host、字节数、字段
// presence/长度/重复数量/oneof、凭据类别是否存在、canary 是否匹配的布尔值；禁止记录
// Prompt、源码、diff、路径、UUID 原值、Token/API Key/Authorization/Cookie、body hash、
// 完整 headers 或任何内容预览；canary 只在内存匹配，不写原值或 hash；解析失败只记
// decode_error；文件 0600；默认关闭，且只记录命中 canary 的会话。
//
// 这里用本机 httptest 接收方，同时检查“外发方”（接收方收到的字节、方法、目标）和
// “审计输出”两侧。全部为合成数据。它不证明所有 17 条 relay RPC 的外发策略；
// 哪些 RPC 走官方/中继、是否保留 Cookie 等头部转发策略仍属待决策项，这里不作断言。

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/gen/aiserverv1"
	"cursor/internal/audit"
	"cursor/internal/backend/server"

	"google.golang.org/protobuf/proto"
)

const (
	auditContractRPCPath = "/aiserver.v1.AiService/WriteGitCommitMessage"
	auditContractCanary  = "synthetic-audit-contract-canary"
)

// §5.2 允许出现在审计事件里的键；新增键必须先回到合同评审。
var auditContractAllowedKeys = map[string]bool{
	"kind": true, "timestamp": true, "session_id": true, "sequence": true,
	"route": true, "provider": true, "endpoint": true, "protocol": true, "target_host": true,
	"status": true, "request_bytes": true, "response_bytes": true, "duration_ms": true,
	"decode_error": true, "field_presence": true, "string_bytes": true, "bytes_bytes": true,
	"repeated_counts": true, "oneof_cases": true, "enum_presence": true,
	"sensitive_categories": true, "canary_matched": true,
	"error_category": true, "error_message": true,
	"attempt": true, "max_attempts": true, "retry_decision": true, "retry_after_present": true,
}

type auditContractReceived struct {
	mu      sync.Mutex
	hits    int
	method  string
	path    string
	headers http.Header
	body    []byte
}

type auditContractResult struct {
	received  *auditContractReceived
	auditPath string
	audit     []byte
	events    []map[string]any
	response  string
}

type auditContractRequest struct {
	body    []byte
	headers map[string]string
	query   string
	// observerOptions 为 nil 时使用关闭的观察器（audit.New 空路径）。
	canary string
	closed bool
}

func runAuditContractRequest(t *testing.T, input auditContractRequest) auditContractResult {
	t.Helper()
	received := &auditContractReceived{}
	const responseBody = "contract-response"
	receiver := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Errorf("read receiver body: %v", err)
		}
		received.mu.Lock()
		received.hits++
		received.method, received.path = request.Method, request.URL.RequestURI()
		received.headers, received.body = request.Header.Clone(), body
		received.mu.Unlock()
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte(responseBody))
	}))
	defer receiver.Close()

	targetURL, err := url.Parse(receiver.URL + auditContractRPCPath)
	if err != nil {
		t.Fatal(err)
	}
	auditPath := filepath.Join(t.TempDir(), "audit.jsonl")
	options := audit.Options{FilePath: auditPath, Canary: input.canary}
	if input.closed {
		options = audit.Options{}
	}
	observer, err := audit.New(options)
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close()

	rawURL := "http://backend" + auditContractRPCPath
	if input.query != "" {
		rawURL += "?" + input.query
		targetURL.RawQuery = input.query
	}
	request := httptest.NewRequest(http.MethodPost, rawURL, bytes.NewReader(input.body))
	request.Header.Set("content-type", "application/proto")
	for key, value := range input.headers {
		request.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	requestContext := &RequestContext{
		ResponseWriter: recorder,
		Request:        request,
		StartedAt:      time.Now(),
		TargetURL:      targetURL,
		Method:         http.MethodPost,
		Headers:        request.Header.Clone(),
		ContentType:    "application/proto",
		RequestBody:    input.body,
		Mode:           server.ModeLocal,
		Deps:           &Dependencies{HTTPClient: receiver.Client(), Audit: observer},
	}
	if err := handleDirect(requestContext, &Route{Name: "git_commit_message", Audit: true}); err != nil {
		t.Fatalf("handleDirect() error = %v", err)
	}
	if recorder.Code != http.StatusOK || recorder.Body.String() != responseBody {
		t.Fatalf("response = %d %q, want 200 %q", recorder.Code, recorder.Body.String(), responseBody)
	}
	if err := observer.Close(); err != nil {
		t.Fatal(err)
	}

	result := auditContractResult{received: received, auditPath: auditPath, response: recorder.Body.String()}
	if data, err := os.ReadFile(auditPath); err == nil {
		result.audit = data
		for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
			if len(line) == 0 {
				continue
			}
			var event map[string]any
			if err := json.Unmarshal(line, &event); err != nil {
				t.Fatalf("audit line is not JSON: %v (%q)", err, line)
			}
			result.events = append(result.events, event)
		}
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return result
}

func auditContractBody(t *testing.T, diff string) []byte {
	t.Helper()
	body, err := proto.Marshal(&aiserverv1.WriteGitCommitMessageRequest{
		Diffs:                  []string{diff},
		PreviousCommitMessages: []string{"previous commit message text 7f3a"},
		Credentials: &aiserverv1.WriteGitCommitMessageRequest_ApiKeyCredentials{
			ApiKeyCredentials: &aiserverv1.ApiKeyCredentials{ApiKey: "sk-synthetic-contract-key-0001"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestHandleDirectAuditOutputIsMetadataOnlyAndReceiverGetsExactBytes(t *testing.T) {
	const (
		diffText  = "diff --git a/private/workspace/secret_file.go b/private/workspace/secret_file.go\n+prompt: summarize the confidential roadmap"
		diffUUID  = "0b5c3a7e-9f1d-4c2a-8e66-1d2f3a4b5c6d"
		bearer    = "bearer-contract-token-9981"
		cookie    = "session=cookie-contract-value-5532"
		headerKey = "header-api-key-contract-7714"
		queryTok  = "query-contract-token-3306"
	)
	body := auditContractBody(t, diffText+"\n"+diffUUID+"\n"+auditContractCanary)
	result := runAuditContractRequest(t, auditContractRequest{
		body: body,
		headers: map[string]string{
			"Authorization": "Bearer " + bearer,
			"Cookie":        cookie,
			"X-Api-Key":     headerKey,
		},
		query:  "access_token=" + queryTok + "&model=safe",
		canary: auditContractCanary,
	})

	// 外发侧：恰好一个本机接收方，只收到一次，方法、路径和请求体字节与客户端原样一致。
	result.received.mu.Lock()
	hits, method, path, forwarded := result.received.hits, result.received.method, result.received.path, append([]byte(nil), result.received.body...)
	result.received.mu.Unlock()
	if hits != 1 || method != http.MethodPost || !strings.HasPrefix(path, auditContractRPCPath) {
		t.Fatalf("receiver saw hits=%d method=%s path=%s, want one POST to %s", hits, method, path, auditContractRPCPath)
	}
	if !bytes.Equal(forwarded, body) {
		t.Fatal("receiver body differs from the client body; audit must not alter forwarded bytes")
	}

	// 审计侧：禁止出现的内容（原值、hash、编码形式）。
	bodyHash := sha256.Sum256(body)
	canaryHash := sha256.Sum256([]byte(auditContractCanary))
	forbidden := map[string]string{
		"canary":                auditContractCanary,
		"diff text":             diffText,
		"private path":          "private/workspace/secret_file.go",
		"prompt text":           "confidential roadmap",
		"uuid":                  diffUUID,
		"previous commit text":  "previous commit message text 7f3a",
		"api key credential":    "sk-synthetic-contract-key-0001",
		"bearer token":          bearer,
		"cookie value":          "cookie-contract-value-5532",
		"header api key":        headerKey,
		"query token":           queryTok,
		"body sha256 hex":       hex.EncodeToString(bodyHash[:]),
		"canary sha256 hex":     hex.EncodeToString(canaryHash[:]),
		"body base64":           base64.StdEncoding.EncodeToString(body),
		"body hex":              hex.EncodeToString(body),
		"canary base64":         base64.StdEncoding.EncodeToString([]byte(auditContractCanary)),
		"authorization header":  "authorization",
		"cookie header":         "cookie",
		"x-api-key header name": "x-api-key",
	}
	lowerAudit := strings.ToLower(string(result.audit))
	for name, value := range forbidden {
		if strings.Contains(lowerAudit, strings.ToLower(value)) {
			t.Errorf("audit output contains forbidden %s", name)
		}
	}

	// 审计侧：只有元数据键；两条事件（请求/响应）；字节数与字段长度而非内容。
	if len(result.events) != 2 {
		t.Fatalf("audit events = %d, want 2 (request, response): %s", len(result.events), result.audit)
	}
	for index, event := range result.events {
		for key := range event {
			if !auditContractAllowedKeys[key] {
				t.Errorf("event %d has key %q outside the approved metadata set", index, key)
			}
		}
	}
	requestEvent, responseEvent := result.events[0], result.events[1]
	if requestEvent["kind"] != "rpc_request" || responseEvent["kind"] != "rpc_response" {
		t.Fatalf("event kinds = %v, %v", requestEvent["kind"], responseEvent["kind"])
	}
	if got := int(requestEvent["request_bytes"].(float64)); got != len(body) {
		t.Fatalf("request_bytes = %d, want %d", got, len(body))
	}
	if requestEvent["canary_matched"] != true || requestEvent["target_host"] != "127.0.0.1" {
		t.Fatalf("request event canary/target = %v/%v, want true/127.0.0.1", requestEvent["canary_matched"], requestEvent["target_host"])
	}
	if got := int(responseEvent["status"].(float64)); got != http.StatusOK {
		t.Fatalf("response status = %d", got)
	}
	if got := int(responseEvent["response_bytes"].(float64)); got != len(result.response) {
		t.Fatalf("response_bytes = %d, want %d", got, len(result.response))
	}
	stringBytes, _ := requestEvent["string_bytes"].(map[string]any)
	if got, ok := stringBytes["api_key_credentials.api_key"].(float64); !ok || int(got) != len("sk-synthetic-contract-key-0001") {
		t.Fatalf("string_bytes for the credential field = %v, want its length only", stringBytes)
	}
	categories := fmt.Sprint(requestEvent["sensitive_categories"])
	for _, want := range []string{"credential_like", "edit_or_diff"} {
		if !strings.Contains(categories, want) {
			t.Errorf("sensitive_categories = %s, want %s presence", categories, want)
		}
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(result.auditPath)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("audit file mode = %o, want 600", info.Mode().Perm())
		}
	}
}

// 未命中 canary 的请求不在本次审计会话范围内：照常外发，审计文件没有任何事件。
func TestHandleDirectAuditSkipsRequestsOutsideCanaryScope(t *testing.T) {
	body := auditContractBody(t, "diff without the synthetic marker")
	result := runAuditContractRequest(t, auditContractRequest{body: body, canary: auditContractCanary})
	result.received.mu.Lock()
	hits, forwarded := result.received.hits, append([]byte(nil), result.received.body...)
	result.received.mu.Unlock()
	if hits != 1 || !bytes.Equal(forwarded, body) {
		t.Fatalf("receiver hits=%d identical=%v, want one identical forward", hits, bytes.Equal(forwarded, body))
	}
	if len(result.events) != 0 {
		t.Fatalf("out-of-scope request produced %d audit events: %s", len(result.events), result.audit)
	}
}

// 无法解析的请求体只记 decode_error 与字节数，不回退为原始 body dump（原文、hex、base64 均不出现），
// 同时 canary 仍只在内存中对原始字节匹配。
func TestHandleDirectAuditRecordsDecodeErrorWithoutBodyDump(t *testing.T) {
	body := []byte("not-protobuf-\x00\x01-opaque-" + auditContractCanary + "-tail-secret-text")
	result := runAuditContractRequest(t, auditContractRequest{body: body, canary: auditContractCanary})
	result.received.mu.Lock()
	forwarded := append([]byte(nil), result.received.body...)
	result.received.mu.Unlock()
	if !bytes.Equal(forwarded, body) {
		t.Fatal("undecodable body was altered before forwarding")
	}
	if len(result.events) != 2 {
		t.Fatalf("audit events = %d, want 2: %s", len(result.events), result.audit)
	}
	requestEvent := result.events[0]
	if requestEvent["decode_error"] != true || requestEvent["canary_matched"] != true {
		t.Fatalf("decode_error/canary_matched = %v/%v, want true/true", requestEvent["decode_error"], requestEvent["canary_matched"])
	}
	for _, key := range []string{"field_presence", "string_bytes", "bytes_bytes", "repeated_counts", "oneof_cases"} {
		if value, present := requestEvent[key]; present {
			t.Errorf("decode_error event still carries %s = %v", key, value)
		}
	}
	for name, value := range map[string]string{
		"canary":      auditContractCanary,
		"opaque text": "tail-secret-text",
		"body hex":    hex.EncodeToString(body),
		"body base64": base64.StdEncoding.EncodeToString(body),
	} {
		if strings.Contains(string(result.audit), value) {
			t.Errorf("audit output contains %s", name)
		}
	}
}

// 默认关闭：没有显式开启的观察器不写任何文件，也不改变外发结果。
func TestHandleDirectClosedAuditForwardsWithoutWritingAnything(t *testing.T) {
	body := auditContractBody(t, "diff "+auditContractCanary)
	result := runAuditContractRequest(t, auditContractRequest{body: body, canary: auditContractCanary, closed: true})
	result.received.mu.Lock()
	hits, forwarded := result.received.hits, append([]byte(nil), result.received.body...)
	result.received.mu.Unlock()
	if hits != 1 || !bytes.Equal(forwarded, body) {
		t.Fatalf("receiver hits=%d identical=%v, want one identical forward", hits, bytes.Equal(forwarded, body))
	}
	if _, err := os.Stat(result.auditPath); !os.IsNotExist(err) {
		t.Fatalf("closed observer created %s (stat err = %v)", result.auditPath, err)
	}
}
