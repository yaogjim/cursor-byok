package forwarder

import (
	"encoding/json"
	"sort"
	"strings"
)

// importedAttachmentError 是附件引用校验失败的结构化错误；Error() 文本保持稳定可读，
// 诊断只使用 Kind/Field/Category/Size 等枚举与数字字段。
type importedAttachmentError struct {
	Kind     string // image / document / video
	Field    string // blob_id / blob_id_with_data
	Category string // invalid_id / integrity / missing
	Source   string // inline（消息内嵌数据）/ unresolved（预取与本地均未找到）/ none
	Size     int
	// TurnIndex 是失败附件所在的历史轮次（导入数组位置，从 1 开始）；0 表示未知。
	TurnIndex int
	message   string
}

func (err *importedAttachmentError) Error() string { return err.message }

// importedBlobFieldError 表示未被支持的 blob 引用字段（沿用既有严格拒绝）。
type importedBlobFieldError struct {
	Field     string
	TurnIndex int
	message   string
}

func (err *importedBlobFieldError) Error() string { return err.message }

// importedNativePartError 表示 native root 内容块被严格解析器拒绝（未知块类型或未知字段）。
// 只携带从固定词表归一化后的块类型/字段名，用于收集真实协议样本；不含任何内容。
// Error() 文本保持不变，解析器本身不因此放宽。
type importedNativePartError struct {
	PartType   string
	PartFields string
	message    string
}

func (err *importedNativePartError) Error() string { return err.message }

var nativePartKnownKeys = map[string]struct{}{
	"type": {}, "text": {}, "toolCallId": {}, "toolName": {}, "args": {}, "result": {}, "isError": {}, "experimental_content": {},
}

// nativePartTypeVocabulary 是允许写入诊断的块类型；其它一律归为 other，避免任意文本进入日志。
var nativePartTypeVocabulary = map[string]struct{}{
	"text": {}, "tool-call": {}, "tool-result": {}, "image": {}, "image_url": {}, "input_image": {},
	"file": {}, "audio": {}, "video": {}, "document": {}, "reasoning": {}, "redacted-reasoning": {},
	"thinking": {}, "source": {},
}

// nativePartFieldVocabulary 是允许写入诊断的“未知字段名”词表（与图片/附件表达相关）。
var nativePartFieldVocabulary = map[string]struct{}{
	"image": {}, "images": {}, "image_url": {}, "imageUrl": {}, "url": {}, "data": {}, "mimeType": {},
	"mediaType": {}, "mime_type": {}, "media_type": {}, "source": {}, "file": {}, "filename": {},
	"detail": {}, "providerOptions": {}, "providerMetadata": {}, "experimental_providerMetadata": {},
	"signature": {}, "reasoning": {}, "redacted": {}, "blob_id": {}, "blobId": {},
}

func safeNativePartType(partType string) string {
	trimmed := strings.TrimSpace(partType)
	if trimmed == "" {
		return "missing"
	}
	if _, ok := nativePartTypeVocabulary[trimmed]; ok {
		return trimmed
	}
	return "other"
}

// describeNativePartFailure 在严格解码失败后，宽松地找出第一个“不被支持”的内容块，
// 返回归一化的块类型与未知字段名（逗号分隔、去重、排序）。仅用于诊断。
func describeNativePartFailure(rawContent json.RawMessage) (partType string, partFields string) {
	var parts []map[string]json.RawMessage
	if err := json.Unmarshal(rawContent, &parts); err != nil {
		return "non_array", ""
	}
	if len(parts) == 0 {
		return "none", ""
	}
	for _, part := range parts {
		var declared string
		if raw, ok := part["type"]; ok {
			_ = json.Unmarshal(raw, &declared)
		}
		unknown := map[string]struct{}{}
		for key := range part {
			if _, known := nativePartKnownKeys[key]; known {
				continue
			}
			if _, listed := nativePartFieldVocabulary[key]; listed {
				unknown[key] = struct{}{}
			} else {
				unknown["other"] = struct{}{}
			}
		}
		_, supportedType := map[string]struct{}{"text": {}, "tool-call": {}, "tool-result": {}}[declared]
		if supportedType && len(unknown) == 0 {
			continue
		}
		names := make([]string, 0, len(unknown))
		for name := range unknown {
			names = append(names, name)
		}
		sort.Strings(names)
		return safeNativePartType(declared), strings.Join(names, ",")
	}
	return "none", ""
}
