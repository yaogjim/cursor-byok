package modeladapter

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/net/http2"
)

const (
	StreamCloseCauseEOF               = "eof"
	StreamCloseCauseUnexpectedEOF     = "unexpected_eof"
	StreamCloseCauseReset             = "reset"
	StreamCloseCauseTLS               = "tls"
	StreamCloseCauseIdleTimeout       = "idle_timeout"
	StreamCloseCauseConnectTimeout    = "connect_timeout"
	StreamCloseCauseFirstEventTimeout = "first_event_timeout"
	StreamCloseCauseCallTimeout       = "call_timeout"
	StreamCloseCauseContextCanceled   = "context_canceled"
	StreamCloseCauseDeadline          = "deadline"
	StreamCloseCauseStreamDecode      = "stream_decode"
	StreamCloseCauseProviderTerminal  = "provider_terminal"
	StreamCloseCauseHTTPStatus        = "http_status"
	StreamCloseCauseUnknown           = "unknown"
	StreamCloseCauseNotRecorded       = "not_recorded"

	RecoveryTriggerRawBytesEOF = "raw_bytes_eof"
	RecoveryTriggerZeroByteEOF = "zero_byte_eof"
	RecoveryTriggerPreEventEOF = "pre_event_eof"

	TransportOutcomeStarted   = "started"
	TransportOutcomeSucceeded = "succeeded"
	TransportOutcomeFailed    = "failed"
	TransportOutcomeCanceled  = "canceled"
	TransportOutcomeTimeout   = "timeout"

	PartialBoundaryNone          = "none"
	PartialBoundaryText          = "text"
	PartialBoundaryReasoning     = "reasoning"
	PartialBoundaryPartialTool   = "partial_tool"
	PartialBoundaryCompletedTool = "completed_tool"
	PartialBoundaryCheckpoint    = "checkpoint"

	// WroteRequestErr* 是请求体写入失败的稳定分类；原始错误文本可能含地址，不落盘。
	WroteRequestErrBrokenPipe = "broken_pipe"
	WroteRequestErrReset      = "reset"
	WroteRequestErrDeadline   = "deadline"
	WroteRequestErrCanceled   = "canceled"
	WroteRequestErrTimeout    = "timeout"
	WroteRequestErrUnknown    = "unknown"
)

// StreamDiagnostics 收集单次 provider HTTP 流的可选时间线与关闭原因。
// 所有方法对 nil 接收者都是 no-op；旧日志缺失时调用方应投影为 unknown/not_recorded。
type StreamDiagnostics struct {
	mu                     sync.Mutex
	attemptStartedAt       time.Time
	wroteRequestAt         time.Time
	wroteRequestErr        string
	firstResponseByteAt    time.Time
	headerAt               time.Time
	firstByteAt            time.Time
	lastByteAt             time.Time
	bodyEndAt              time.Time
	lastEffectiveContentAt time.Time
	closeCause             string
	httpStatus             int
	httpAttempt            int
	httpProtocol           string
	contentEncoding        string
	autoDecompressed       bool
	contentLength          int64
	connectionReused       bool
	connectionWasIdle      bool
	connectionObserved     bool
	rawBytes               bool
	rawByteCount           int64
	lastErrorType          string
	lastSSEEventType       string
	lastSSEEventIDHash     string
	lastSSESequence        int64
	lastResponseStatus     string
	streamRecoveryAttempts int
	recoveryTrigger        string
	preRecoveryRawBytes    int64
	preRecoverySSEType     string
	preRecoveryHTTPStatus  int
	preRecoveryHTTPAttempt int
	preRecoveryCloseCause  string
	preRecoveryCaptured    bool
	hostedToolPresent      bool
	hostedItemObserved     bool
	retrySuppressionReason string
	transportOutcome       string
}

// StreamDiagnosticsSnapshot 是 StreamDiagnostics 的只读拷贝。
type StreamDiagnosticsSnapshot struct {
	AttemptStartedAt       time.Time
	WroteRequestAt         time.Time
	WroteRequestMS         int64
	WroteRequestErr        string
	FirstResponseByteAt    time.Time
	FirstResponseByteMS    int64
	HeaderAt               time.Time
	FirstByteAt            time.Time
	LastByteAt             time.Time
	BodyEndAt              time.Time
	LastEffectiveContentAt time.Time
	CloseCause             string
	HTTPStatus             int
	HTTPAttempt            int
	HTTPProtocol           string
	ContentEncoding        string
	AutoDecompressed       bool
	ContentLength          int64
	ConnectionReused       bool
	ConnectionWasIdle      bool
	ConnectionObserved     bool
	RawBytesObserved       bool
	RawByteCount           int64
	LastErrorType          string
	LastSSEEventType       string
	LastSSEEventIDHash     string
	LastSSESequence        int64
	LastResponseStatus     string
	StreamRecoveryAttempts int
	RecoveryTrigger        string
	PreRecoveryByteCount   int64
	PreRecoverySSEType     string
	PreRecoveryHTTPStatus  int
	PreRecoveryHTTPAttempt int
	PreRecoveryCloseCause  string
	HostedToolPresent      bool
	HostedItemObserved     bool
	RetrySuppressionReason string
	TransportOutcome       string
}

func (d *StreamDiagnostics) RecordHeader(status, attempt int, at time.Time) {
	if d == nil {
		return
	}
	if at.IsZero() {
		at = time.Now()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.headerAt = at.UTC()
	if status > 0 {
		d.httpStatus = status
	}
	if attempt > 0 {
		d.httpAttempt = attempt
	}
	// 2xx headers prove HTTP transport succeeded, not protocol completion.
	// A later non-2xx attempt must not keep the previous succeeded outcome.
	if status >= 200 && status < 300 {
		d.transportOutcome = TransportOutcomeSucceeded
	} else if status > 0 {
		d.transportOutcome = TransportOutcomeStarted
	}
}

// RecordHTTPResponse 记录不含 header 值正文的安全传输元数据。
func attemptElapsedMS(start, at time.Time) int64 {
	if start.IsZero() || at.IsZero() {
		return 0
	}
	value := at.Sub(start).Milliseconds()
	if value < 0 {
		return 0
	}
	return value
}

func (d *StreamDiagnostics) RecordHTTPResponse(resp *http.Response, attempt int, at time.Time) {
	if d == nil || resp == nil {
		return
	}
	d.RecordHeader(resp.StatusCode, attempt, at)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.httpProtocol = strings.TrimSpace(resp.Proto)
	d.contentEncoding = strings.TrimSpace(resp.Header.Get("Content-Encoding"))
	if d.contentEncoding == "" {
		if resp.Uncompressed {
			d.contentEncoding = "gzip"
		} else {
			d.contentEncoding = "identity"
		}
	}
	d.autoDecompressed = resp.Uncompressed
	d.contentLength = resp.ContentLength
}

// RecordConnection 记录当前 HTTP attempt 实际取得连接时的复用状态。
func (d *StreamDiagnostics) RecordConnection(reused, wasIdle bool) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.connectionReused = reused
	d.connectionWasIdle = wasIdle
	d.connectionObserved = true
}

// RecordWroteRequest 记录当前 HTTP attempt 的请求体写入结果。
// 写入失败时只保存稳定分类：失败时刻不是上传耗时，不能当成完成时间。
func (d *StreamDiagnostics) RecordWroteRequest(at time.Time, err error) {
	if d == nil {
		return
	}
	if at.IsZero() {
		at = time.Now()
	}
	category := classifyWroteRequestError(err)
	d.mu.Lock()
	defer d.mu.Unlock()
	if category != "" {
		if d.wroteRequestErr == "" {
			d.wroteRequestErr = category
		}
		return
	}
	if d.wroteRequestAt.IsZero() {
		d.wroteRequestAt = at.UTC()
	}
}

// classifyWroteRequestError 复用已有 typed 判定，避免依赖错误字符串。
func classifyWroteRequestError(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, syscall.EPIPE):
		return WroteRequestErrBrokenPipe
	case isTypedResetError(err):
		return WroteRequestErrReset
	case errors.Is(err, context.DeadlineExceeded):
		return WroteRequestErrDeadline
	case errors.Is(err, context.Canceled):
		return WroteRequestErrCanceled
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return WroteRequestErrTimeout
	}
	return WroteRequestErrUnknown
}

// RecordFirstResponseByte 记录当前 HTTP attempt 收到首个响应字节的时间。
func (d *StreamDiagnostics) RecordFirstResponseByte(at time.Time) {
	if d == nil {
		return
	}
	if at.IsZero() {
		at = time.Now()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.firstResponseByteAt.IsZero() {
		d.firstResponseByteAt = at.UTC()
	}
}

// RecordSSEEvent 只保存协议元数据；response ID 仅保留不可逆短哈希。
func (d *StreamDiagnostics) RecordSSEEvent(eventType, responseID string, sequence int64, responseStatus string) {
	if d == nil {
		return
	}
	eventType = strings.TrimSpace(eventType)
	responseID = strings.TrimSpace(responseID)
	responseStatus = strings.TrimSpace(responseStatus)
	d.mu.Lock()
	defer d.mu.Unlock()
	if eventType != "" {
		d.lastSSEEventType = eventType
	}
	if responseID != "" {
		sum := sha256.Sum256([]byte(responseID))
		d.lastSSEEventIDHash = fmt.Sprintf("%x", sum[:6])
	}
	if sequence > 0 {
		d.lastSSESequence = sequence
	}
	if responseStatus != "" {
		d.lastResponseStatus = responseStatus
	}
}

// RecordProviderHostedToolPresence 记录本次实际请求体的工具组成。
// true 表示最终序列化请求含 provider 托管工具或无法解析的 tools；
// 该事实跨 L0/L1/L2 保持不变，由适配器在 body 定型后覆盖写入。
func (d *StreamDiagnostics) RecordProviderHostedToolPresence(present bool) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.hostedToolPresent = present
}

// MarkHostedOutputItemObserved 记录响应流出现未识别/托管 output item。
// 只记录布尔，不保存 item 正文或工具参数。
func (d *StreamDiagnostics) MarkHostedOutputItemObserved() {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.hostedItemObserved = true
}

// RecordRetrySuppression 记录本次 attempt 的稳定抑制原因，供终态日志投影。
func (d *StreamDiagnostics) RecordRetrySuppression(reason string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.retrySuppressionReason = strings.TrimSpace(reason)
}

func (d *StreamDiagnostics) resetAttemptLocked() {
	d.attemptStartedAt = time.Now().UTC()
	d.wroteRequestAt = time.Time{}
	d.wroteRequestErr = ""
	d.firstResponseByteAt = time.Time{}
	d.headerAt = time.Time{}
	d.firstByteAt = time.Time{}
	d.lastByteAt = time.Time{}
	d.bodyEndAt = time.Time{}
	d.lastEffectiveContentAt = time.Time{}
	d.closeCause = ""
	d.httpStatus = 0
	d.httpAttempt = 0
	d.httpProtocol = ""
	d.contentEncoding = ""
	d.autoDecompressed = false
	d.contentLength = 0
	d.connectionReused = false
	d.connectionWasIdle = false
	d.connectionObserved = false
	d.rawBytes = false
	d.rawByteCount = 0
	d.lastErrorType = ""
	d.lastSSEEventType = ""
	d.lastSSEEventIDHash = ""
	d.lastSSESequence = 0
	d.lastResponseStatus = ""
	d.hostedItemObserved = false
	d.retrySuppressionReason = ""
	d.transportOutcome = TransportOutcomeStarted
}

// BeginHTTPAttempt 清空上一个物理 HTTP attempt 的诊断，累计流恢复次数保持不变。
func (d *StreamDiagnostics) BeginHTTPAttempt() {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.resetAttemptLocked()
}

// BeginStreamRecoveryAttempt 清空 attempt 级观测，同时保留累计恢复次数。
func (d *StreamDiagnostics) BeginStreamRecoveryAttempt() {
	d.BeginStreamRecoveryAttemptWithTrigger("")
}

// BeginStreamRecoveryAttemptWithTrigger 在重置前保存首次恢复的关键观测，
// 供恢复成功后仍能在终态诊断中还原首次恢复的触发原因与旧 attempt 状态。
// pre 字段采用 first-writer-wins：后续渠道/恢复不得覆盖首次恢复的事实。
func (d *StreamDiagnostics) BeginStreamRecoveryAttemptWithTrigger(trigger string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.streamRecoveryAttempts++
	if !d.preRecoveryCaptured {
		d.recoveryTrigger = strings.TrimSpace(trigger)
		d.preRecoveryRawBytes = d.rawByteCount
		d.preRecoverySSEType = d.lastSSEEventType
		d.preRecoveryHTTPStatus = d.httpStatus
		d.preRecoveryHTTPAttempt = d.httpAttempt
		d.preRecoveryCloseCause = d.closeCause
		if d.preRecoveryCloseCause == "" {
			d.preRecoveryCloseCause = StreamCloseCauseNotRecorded
		}
		d.preRecoveryCaptured = true
	}
	d.resetAttemptLocked()
}

func (d *StreamDiagnostics) RecordBytes(n int, at time.Time) {
	if d == nil || n <= 0 {
		return
	}
	if at.IsZero() {
		at = time.Now()
	}
	at = at.UTC()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.firstByteAt.IsZero() {
		d.firstByteAt = at
	}
	d.lastByteAt = at
	d.rawBytes = true
	d.rawByteCount += int64(n)
}

func (d *StreamDiagnostics) RecordBodyEnd(at time.Time) {
	if d == nil {
		return
	}
	if at.IsZero() {
		at = time.Now()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.bodyEndAt.IsZero() {
		d.bodyEndAt = at.UTC()
	}
}

func (d *StreamDiagnostics) MarkEffectiveContent() {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lastEffectiveContentAt = time.Now().UTC()
}

func (d *StreamDiagnostics) RecordClose(err error) {
	if d == nil {
		return
	}
	now := time.Now().UTC()
	cause := ClassifyStreamCloseCause(err)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.bodyEndAt.IsZero() {
		d.bodyEndAt = now
	}
	if cause == StreamCloseCauseIdleTimeout && closeCauseRank(d.closeCause) > 0 {
		return
	}
	d.closeCause = PreferCloseCause(d.closeCause, cause)
	d.lastErrorType = deepestErrorType(err)
	d.transportOutcome = applyTransportOnClose(d.transportOutcome, cause)
}

func (d *StreamDiagnostics) Snapshot() StreamDiagnosticsSnapshot {
	if d == nil {
		return StreamDiagnosticsSnapshot{CloseCause: StreamCloseCauseNotRecorded}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	closeCause := d.closeCause
	if closeCause == "" {
		closeCause = StreamCloseCauseNotRecorded
	}
	transport := d.transportOutcome
	if transport == "" {
		transport = TransportOutcomeStarted
	}
	return StreamDiagnosticsSnapshot{
		AttemptStartedAt:       d.attemptStartedAt,
		WroteRequestAt:         d.wroteRequestAt,
		WroteRequestMS:         attemptElapsedMS(d.attemptStartedAt, d.wroteRequestAt),
		WroteRequestErr:        d.wroteRequestErr,
		FirstResponseByteAt:    d.firstResponseByteAt,
		FirstResponseByteMS:    attemptElapsedMS(d.attemptStartedAt, d.firstResponseByteAt),
		HeaderAt:               d.headerAt,
		FirstByteAt:            d.firstByteAt,
		LastByteAt:             d.lastByteAt,
		BodyEndAt:              d.bodyEndAt,
		LastEffectiveContentAt: d.lastEffectiveContentAt,
		CloseCause:             closeCause,
		HTTPStatus:             d.httpStatus,
		HTTPAttempt:            d.httpAttempt,
		HTTPProtocol:           d.httpProtocol,
		ContentEncoding:        d.contentEncoding,
		AutoDecompressed:       d.autoDecompressed,
		ContentLength:          d.contentLength,
		ConnectionReused:       d.connectionReused,
		ConnectionWasIdle:      d.connectionWasIdle,
		ConnectionObserved:     d.connectionObserved,
		RawBytesObserved:       d.rawBytes,
		RawByteCount:           d.rawByteCount,
		LastErrorType:          d.lastErrorType,
		LastSSEEventType:       d.lastSSEEventType,
		LastSSEEventIDHash:     d.lastSSEEventIDHash,
		LastSSESequence:        d.lastSSESequence,
		LastResponseStatus:     d.lastResponseStatus,
		StreamRecoveryAttempts: d.streamRecoveryAttempts,
		RecoveryTrigger:        d.recoveryTrigger,
		PreRecoveryByteCount:   d.preRecoveryRawBytes,
		PreRecoverySSEType:     d.preRecoverySSEType,
		PreRecoveryHTTPStatus:  d.preRecoveryHTTPStatus,
		PreRecoveryHTTPAttempt: d.preRecoveryHTTPAttempt,
		PreRecoveryCloseCause:  d.preRecoveryCloseCause,
		HostedToolPresent:      d.hostedToolPresent,
		HostedItemObserved:     d.hostedItemObserved,
		RetrySuppressionReason: d.retrySuppressionReason,
		TransportOutcome:       transport,
	}
}

func PreferCloseCause(existing, incoming string) string {
	// Idle must not rewrite an already recorded stream close (EOF/Stop/HTTP/reset).
	// It still outranks a later context.Canceled from the watchdog's own cancel.
	if incoming == StreamCloseCauseIdleTimeout && closeCauseRank(existing) > 0 {
		return existing
	}
	if (incoming == StreamCloseCauseConnectTimeout || incoming == StreamCloseCauseFirstEventTimeout || incoming == StreamCloseCauseCallTimeout) && closeCauseRank(existing) > 0 {
		return existing
	}
	if closeCauseRank(incoming) > closeCauseRank(existing) {
		return incoming
	}
	if existing == "" {
		return StreamCloseCauseNotRecorded
	}
	return existing
}

func closeCauseRank(cause string) int {
	switch cause {
	case StreamCloseCauseIdleTimeout, StreamCloseCauseConnectTimeout, StreamCloseCauseFirstEventTimeout, StreamCloseCauseCallTimeout:
		return 90
	case StreamCloseCauseDeadline:
		return 85
	case StreamCloseCauseTLS, StreamCloseCauseReset:
		return 80
	case StreamCloseCauseUnexpectedEOF:
		return 70
	case StreamCloseCauseHTTPStatus, StreamCloseCauseProviderTerminal:
		return 65
	case StreamCloseCauseStreamDecode:
		return 50
	case StreamCloseCauseEOF:
		return 40
	case StreamCloseCauseContextCanceled:
		return 30
	case StreamCloseCauseUnknown:
		return 10
	default:
		return 0
	}
}

func transportOutcomeForCloseCause(cause string) string {
	switch cause {
	case StreamCloseCauseContextCanceled:
		return TransportOutcomeCanceled
	case StreamCloseCauseDeadline, StreamCloseCauseIdleTimeout, StreamCloseCauseConnectTimeout, StreamCloseCauseFirstEventTimeout, StreamCloseCauseCallTimeout:
		return TransportOutcomeTimeout
	case StreamCloseCauseNotRecorded, "":
		return TransportOutcomeStarted
	default:
		return TransportOutcomeFailed
	}
}

func applyTransportOnClose(current, cause string) string {
	next := transportOutcomeForCloseCause(cause)
	switch next {
	case TransportOutcomeFailed, TransportOutcomeTimeout, TransportOutcomeCanceled:
		if cause == StreamCloseCauseEOF && current == TransportOutcomeSucceeded {
			return current
		}
		return next
	default:
		if current == "" || current == TransportOutcomeStarted {
			return next
		}
		return current
	}
}

// ClassifyStreamCloseCause 只用 typed unwrap 分类关闭原因。
// 禁止凭错误字符串把 transport 混同为 reset/tls；无法精确识别时返回 unknown/not_recorded。
func ClassifyStreamCloseCause(err error) string {
	if err == nil {
		return StreamCloseCauseNotRecorded
	}
	var idle *StreamIdleTimeoutError
	if errors.As(err, &idle) {
		return StreamCloseCauseIdleTimeout
	}
	var live *LivenessTimeoutError
	if errors.As(err, &live) && live != nil {
		switch live.Phase {
		case LivenessPhaseConnect:
			return StreamCloseCauseConnectTimeout
		case LivenessPhaseFirstEvent:
			return StreamCloseCauseFirstEventTimeout
		case LivenessPhaseIdle:
			return StreamCloseCauseIdleTimeout
		case LivenessPhaseCall:
			return StreamCloseCauseCallTimeout
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return StreamCloseCauseDeadline
	}
	if errors.Is(err, context.Canceled) {
		return StreamCloseCauseContextCanceled
	}
	var httpErr *HTTPStatusError
	if errors.As(err, &httpErr) && httpErr != nil {
		return StreamCloseCauseHTTPStatus
	}
	var terminal *ProviderTerminalStatusError
	if errors.As(err, &terminal) && terminal != nil {
		return StreamCloseCauseProviderTerminal
	}
	if isTypedTLSError(err) {
		return StreamCloseCauseTLS
	}
	if isTypedResetError(err) || isTypedHTTP2ResetError(err) {
		return StreamCloseCauseReset
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return StreamCloseCauseUnexpectedEOF
	}
	if errors.Is(err, io.EOF) {
		return StreamCloseCauseEOF
	}
	var syntax *json.SyntaxError
	var unmarshal *json.UnmarshalTypeError
	if errors.As(err, &syntax) || errors.As(err, &unmarshal) {
		return StreamCloseCauseStreamDecode
	}
	var truncated *StreamTruncatedError
	if errors.As(err, &truncated) {
		if truncated != nil && truncated.Err != nil {
			return ClassifyStreamCloseCause(truncated.Err)
		}
		// Missing completion marker is a protocol fact, not a transport close cause.
		return StreamCloseCauseNotRecorded
	}
	return StreamCloseCauseUnknown
}

func deepestErrorType(err error) string {
	if err == nil {
		return ""
	}
	current := err
	for {
		next := errors.Unwrap(current)
		if next == nil || next == current {
			break
		}
		current = next
	}
	return fmt.Sprintf("%T", current)
}

func isTypedTLSError(err error) bool {
	if err == nil {
		return false
	}
	var rec tls.RecordHeaderError
	if errors.As(err, &rec) {
		return true
	}
	var alert tls.AlertError
	if errors.As(err, &alert) {
		return true
	}
	var verify *tls.CertificateVerificationError
	if errors.As(err, &verify) {
		return true
	}
	var unknownAuth x509.UnknownAuthorityError
	if errors.As(err, &unknownAuth) {
		return true
	}
	var hostname x509.HostnameError
	if errors.As(err, &hostname) {
		return true
	}
	var certInvalid x509.CertificateInvalidError
	if errors.As(err, &certInvalid) {
		return true
	}
	var sysRoots x509.SystemRootsError
	if errors.As(err, &sysRoots) {
		return true
	}
	return false
}

func isTypedHTTP2ResetError(err error) bool {
	if err == nil {
		return false
	}
	var streamErr http2.StreamError
	if errors.As(err, &streamErr) {
		return true
	}
	var goAway http2.GoAwayError
	if errors.As(err, &goAway) {
		return true
	}
	var connectionErr http2.ConnectionError
	return errors.As(err, &connectionErr)
}

func isTypedResetError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.ECONNRESET) {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr != nil {
		return isTypedResetError(opErr.Err)
	}
	return false
}
