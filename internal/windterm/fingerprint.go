package windterm

import (
	"encoding/json"
	"os"
	"strings"
)

// ReadFingerprint 从 WindTerm 的 user.config 读取 application.fingerprint。
// WindTerm 不同版本可能使用 JSON 或键值文本格式，这里做宽松兼容；
// 读取失败或字段缺失时返回 ("", false)，由调用方降级为“需重录密码”。
func ReadFingerprint(configPath string) (string, bool) {
	if configPath == "" {
		return "", false
	}
	//nolint:gosec // 路径来自用户选择的 WindTerm 数据目录
	data, err := os.ReadFile(configPath)
	if err != nil || len(data) == 0 {
		return "", false
	}
	if value, ok := fingerprintFromJSON(data); ok {
		return value, true
	}
	if value, ok := fingerprintFromText(string(data)); ok {
		return value, true
	}
	return "", false
}

func fingerprintFromJSON(data []byte) (string, bool) {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return "", false
	}
	if value, ok := lookupFingerprint(raw); ok {
		return value, true
	}
	return "", false
}

// lookupFingerprint 递归查找 application.fingerprint，兼容嵌套对象与点号扁平键。
func lookupFingerprint(object map[string]any) (string, bool) {
	if value, ok := object["fingerprint"].(string); ok && value != "" {
		return value, true
	}
	if value, ok := object["application.fingerprint"].(string); ok && value != "" {
		return value, true
	}
	if child, ok := object["application"].(map[string]any); ok {
		if value, ok := child["fingerprint"].(string); ok && value != "" {
			return value, true
		}
	}
	for _, raw := range object {
		if child, ok := raw.(map[string]any); ok {
			if value, found := lookupFingerprint(child); found {
				return value, true
			}
		}
	}
	return "", false
}

func fingerprintFromText(text string) (string, bool) {
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.Contains(trimmed, "fingerprint") {
			continue
		}
		separator := strings.IndexAny(trimmed, "=:")
		if separator < 0 {
			continue
		}
		value := strings.TrimSpace(trimmed[separator+1:])
		value = strings.Trim(value, `"'`)
		if value != "" {
			return value, true
		}
	}
	return "", false
}
