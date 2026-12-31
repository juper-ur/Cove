package windterm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/juper-ur/Cove/internal/domain"
)

// ParsedSession 是解析后的会话项；AutoLogin 为密文，只在后端内部流转。
type ParsedSession struct {
	Session   domain.WindTermSession
	AutoLogin string
}

// ParseFailure 记录单条无法解析的会话，便于导入报告列出失败原因。
type ParseFailure struct {
	ID      string
	Name    string
	Message string
}

// ParseResult 是一次解析的完整结果。
type ParseResult struct {
	Sessions []ParsedSession
	Failures []ParseFailure
}

// ParseSessionsFile 读取并宽松解析 WindTerm 的 user.sessions 文件。
func ParseSessionsFile(path string) (ParseResult, error) {
	//nolint:gosec // 路径来自用户在目录选择对话框中选择的 WindTerm 数据目录
	data, err := os.ReadFile(path)
	if err != nil {
		return ParseResult{}, fmt.Errorf("读取 user.sessions 失败: %w", err)
	}
	return ParseSessions(data)
}

// ParseSessions 宽松解析 user.sessions 内容：未知字段一律忽略，单条失败不阻断整批。
func ParseSessions(data []byte) (ParseResult, error) {
	entries, err := decodeEntries(data)
	if err != nil {
		return ParseResult{}, err
	}
	result := ParseResult{}
	for _, entry := range entries {
		parsed, skip, parseErr := parseEntry(entry.key, entry.raw)
		if skip {
			continue
		}
		if parseErr != nil {
			result.Failures = append(result.Failures, ParseFailure{
				ID:      entry.key,
				Name:    entry.key,
				Message: parseErr.Error(),
			})
			continue
		}
		result.Sessions = append(result.Sessions, parsed)
	}
	sort.Slice(result.Sessions, func(i, j int) bool {
		return result.Sessions[i].Session.ID < result.Sessions[j].Session.ID
	})
	sort.Slice(result.Failures, func(i, j int) bool {
		return result.Failures[i].ID < result.Failures[j].ID
	})
	return result, nil
}

type rawEntry struct {
	key string
	raw json.RawMessage
}

func decodeEntries(data []byte) ([]rawEntry, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, errors.New("user.sessions 内容为空")
	}
	if trimmed[0] == '[' {
		var list []json.RawMessage
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return nil, fmt.Errorf("解析 user.sessions 失败: %w", err)
		}
		return arrayEntries(list), nil
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &top); err != nil {
		return nil, fmt.Errorf("解析 user.sessions 失败: %w", err)
	}
	// 兼容顶层包裹 {"sessions": {...}} 的导出格式。
	if inner, ok := top["sessions"]; ok {
		nested := bytes.TrimSpace(inner)
		if len(nested) > 0 && (nested[0] == '{' || nested[0] == '[') {
			if nested[0] == '[' {
				var list []json.RawMessage
				if err := json.Unmarshal(nested, &list); err == nil {
					return arrayEntries(list), nil
				}
			} else {
				var mapped map[string]json.RawMessage
				if err := json.Unmarshal(nested, &mapped); err == nil {
					return mapEntries(mapped), nil
				}
			}
		}
	}
	return mapEntries(top), nil
}

func mapEntries(mapped map[string]json.RawMessage) []rawEntry {
	keys := make([]string, 0, len(mapped))
	for key := range mapped {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	entries := make([]rawEntry, 0, len(keys))
	for _, key := range keys {
		entries = append(entries, rawEntry{key: key, raw: mapped[key]})
	}
	return entries
}

func arrayEntries(list []json.RawMessage) []rawEntry {
	entries := make([]rawEntry, 0, len(list))
	for index, raw := range list {
		entries = append(entries, rawEntry{key: strconv.Itoa(index), raw: raw})
	}
	return entries
}

// parseEntry 返回 (结果, 是否跳过, 解析错误)。
func parseEntry(key string, raw json.RawMessage) (ParsedSession, bool, error) {
	decoded, err := decodeObject(raw)
	if err != nil {
		return ParsedSession{}, false, errors.New("不是有效的 JSON 对象")
	}
	if isSkippedType(decoded) || !isSSHSession(decoded) {
		return ParsedSession{}, true, nil
	}
	id := firstNonEmpty(stringValue(decoded, "session.uuid", "session.id", "id", "uuid", "sessionId", "sessionID"), key)
	sessionScope := decoded
	if child, ok := decoded["session"].(map[string]any); ok {
		sessionScope = child
	}
	host, targetUser := resolveHost(decoded, sessionScope)
	if host == "" {
		return ParsedSession{}, false, errors.New("缺少主机地址")
	}
	port, err := resolvePort(sessionScope, decoded)
	if err != nil {
		return ParsedSession{}, false, err
	}
	username := resolveUsername(decoded, sessionScope, targetUser)
	name := resolveName(decoded, sessionScope, host)
	identityFile := resolveIdentityFile(decoded, sessionScope)
	autoLogin := extractAutoLogin(sessionScope, decoded)
	group := resolveGroup(decoded, sessionScope)

	return ParsedSession{
		Session: domain.WindTermSession{
			ID:           id,
			Name:         name,
			Host:         host,
			Port:         port,
			Username:     username,
			Group:        group,
			IdentityFile: identityFile,
			HasAutoLogin: autoLogin != "",
		},
		AutoLogin: autoLogin,
	}, false, nil
}

// isSSHSession 过滤非 SSH 会话（WindTerm 中 Shell、Telnet、Serial 等协议）。
// 无 protocol 字段的旧格式样本保持兼容，交由字段解析判断。
func isSSHSession(object map[string]any) bool {
	protocol := strings.ToLower(stringValue(object, "session.protocol", "protocol"))
	switch protocol {
	case "", "ssh":
		return true
	default:
		return false
	}
}

// resolveHost 从嵌套 host 字段或 WindTerm 的 session.target（形如 user@host）解析主机与用户名。
func resolveHost(root, sessionScope map[string]any) (host, targetUser string) {
	host, targetUser = splitTarget(stringValue(root, "session.target", "target"))
	explicit := firstNonEmpty(
		stringValue(sessionScope, "host", "hostName", "hostname", "ip", "address", "addr"),
		stringValue(root, "host", "hostName", "hostname", "ip", "address", "addr",
			"session.host", "session.hostName", "session.hostname", "session.address"),
	)
	if explicit != "" {
		return explicit, targetUser
	}
	return host, targetUser
}

// splitTarget 拆分 WindTerm session.target 的 user@host 形式，保留 IPv6 方括号内容原样。
func splitTarget(target string) (host, username string) {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return "", ""
	}
	if at := strings.LastIndex(trimmed, "@"); at >= 0 {
		return trimmed[at+1:], trimmed[:at]
	}
	return trimmed, ""
}

func resolveUsername(root, sessionScope map[string]any, targetUser string) string {
	return firstNonEmpty(
		stringValue(sessionScope, "username", "userName", "user", "login", "loginUser"),
		stringValue(root, "username", "userName", "user", "login", "loginUser",
			"session.username", "session.userName", "session.user"),
		targetUser,
	)
}

func resolveName(root, sessionScope map[string]any, host string) string {
	return firstNonEmpty(
		stringValue(root, "session.label", "session.name", "name", "label", "title", "sessionName"),
		stringValue(sessionScope, "name", "label", "title", "sessionName"),
		host,
	)
}

func resolveIdentityFile(root, sessionScope map[string]any) string {
	// WindTerm 实际使用 ssh.identityFilePath.windows 等平台限定键；优先当前 Windows 平台。
	return firstNonEmpty(
		stringValue(root, "ssh.identityFilePath.windows", "ssh.identityFilePath",
			"ssh.identityFilePath.linux", "ssh.identityFilePath.macos",
			"session.identityfilePath", "identityfilePath", "identityFilePath", "identityFile",
			"identity_file", "privateKeyPath", "privateKey", "keyPath", "keyFile"),
		stringValue(sessionScope, "identityfilePath", "identityFilePath", "identityFile",
			"identity_file", "privateKeyPath", "privateKey", "keyPath", "keyFile"),
	)
}

func decodeObject(raw json.RawMessage) (map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var object map[string]any
	if err := decoder.Decode(&object); err != nil {
		return nil, fmt.Errorf("解析 JSON 对象失败: %w", err)
	}
	if object == nil {
		return nil, errors.New("empty object")
	}
	return object, nil
}

func isSkippedType(object map[string]any) bool {
	kind := strings.ToLower(stringValue(object, "type", "sessionType", "kind"))
	switch kind {
	case "folder", "group", "category", "container":
		return true
	default:
		return false
	}
}

func resolvePort(primary, fallback map[string]any) (int, error) {
	port := intValue(primary, "port", "session.port", "portNumber", "portNo", "sshPort")
	if port == 0 {
		port = intValue(fallback, "port", "session.port", "portNumber", "portNo", "sshPort")
	}
	if port == 0 {
		return 22, nil
	}
	if port < 1 || port > 65535 {
		return 0, fmt.Errorf("端口号无效：%d", port)
	}
	return port, nil
}

// extractAutoLogin 提取加密凭据字段，兼容字符串与常见对象包装。
func extractAutoLogin(sessionScope, root map[string]any) string {
	value := firstNonEmpty(
		stringValue(sessionScope, "autoLogin", "session.autoLogin", "autologin", "auto_login"),
		stringValue(root, "autoLogin", "session.autoLogin", "autologin", "auto_login"),
	)
	if value != "" {
		return value
	}
	for _, scope := range []map[string]any{sessionScope, root} {
		for _, key := range []string{"autoLogin", "session.autoLogin"} {
			raw, ok := scope[key]
			if !ok {
				continue
			}
			if nested, ok := raw.(map[string]any); ok {
				if candidate := stringValue(nested, "data", "value", "cipher", "text", "password"); candidate != "" {
					return candidate
				}
			}
		}
	}
	return ""
}

func resolveGroup(root, sessionScope map[string]any) string {
	for _, scope := range []map[string]any{root, sessionScope} {
		group := stringValue(scope, "session.group", "group", "groupName", "groupPath", "folder", "folderPath", "category")
		if group == "" {
			continue
		}
		return filepathToSlash(group)
	}
	// 缺失 session.group 的会话统一归入默认分组，与已导入主机保持同一套分组语义。
	return DefaultGroup
}

func filepathToSlash(value string) string {
	return strings.Trim(strings.ReplaceAll(strings.TrimSpace(value), `\`, "/"), "/")
}

func stringValue(object map[string]any, keys ...string) string {
	for _, key := range keys {
		raw, ok := object[key]
		if !ok {
			continue
		}
		switch value := raw.(type) {
		case string:
			trimmed := strings.TrimSpace(value)
			if trimmed != "" {
				return trimmed
			}
		case json.Number:
			if text := value.String(); text != "" {
				return text
			}
		}
	}
	return ""
}

func intValue(object map[string]any, keys ...string) int {
	for _, key := range keys {
		raw, ok := object[key]
		if !ok {
			continue
		}
		switch value := raw.(type) {
		case json.Number:
			if parsed, err := value.Int64(); err == nil {
				return int(parsed)
			}
		case float64:
			return int(value)
		case string:
			if parsed, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
				return parsed
			}
		}
	}
	return 0
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
