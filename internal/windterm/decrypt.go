package windterm

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"golang.org/x/crypto/pbkdf2"
	"golang.org/x/crypto/sha3"
)

// ErrWindTermDecrypt 统一表示 WindTerm 凭据解密失败，不暴露具体原因以避免侧信道。
var ErrWindTermDecrypt = errors.New("WindTerm 凭据解密失败")

const (
	windtermPBKDF2Iterations = 100000
	windtermDerivedKeySize   = 48
	windtermAESKeySize       = 32
	windtermIVSize           = 16
)

// DecryptAutoLogin 解密 WindTerm session.autoLogin。
// 算法：PBKDF2-HMAC-SHA3-512（10 万轮）派生 48 字节，前 32 字节为 AES-256 密钥，
// 后 16 字节为 CBC IV；盐为 user.config 中的 application.fingerprint，
// 口令为 WindTerm 主密码（未设置主密码时传空字符串）。
func DecryptAutoLogin(cipherText, fingerprint, masterPassword string) ([]byte, error) {
	trimmed := strings.TrimSpace(cipherText)
	if trimmed == "" || fingerprint == "" {
		return nil, ErrWindTermDecrypt
	}
	derived := pbkdf2.Key(
		[]byte(masterPassword),
		[]byte(fingerprint),
		windtermPBKDF2Iterations,
		windtermDerivedKeySize,
		sha3.New512,
	)
	block, err := aes.NewCipher(derived[:windtermAESKeySize])
	if err != nil {
		return nil, ErrWindTermDecrypt
	}
	iv := derived[windtermAESKeySize : windtermAESKeySize+windtermIVSize]
	for _, candidate := range cipherCandidates(trimmed) {
		if plain, ok := tryDecryptCBC(block, iv, candidate); ok {
			return plain, nil
		}
	}
	return nil, ErrWindTermDecrypt
}

// cipherCandidates 兼容 base64、hex 与原始字节三种存法，返回去重后的候选密文。
func cipherCandidates(text string) [][]byte {
	var out [][]byte
	seen := map[string]bool{}
	add := func(data []byte) {
		if len(data) == 0 {
			return
		}
		key := string(data)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, data)
	}
	if decoded, err := base64.StdEncoding.DecodeString(text); err == nil {
		add(decoded)
	}
	if decoded, err := base64.RawStdEncoding.DecodeString(text); err == nil {
		add(decoded)
	}
	if decoded, err := base64.URLEncoding.DecodeString(text); err == nil {
		add(decoded)
	}
	if decoded, err := base64.RawURLEncoding.DecodeString(text); err == nil {
		add(decoded)
	}
	if decoded, err := hex.DecodeString(text); err == nil {
		add(decoded)
	}
	add([]byte(text))
	return out
}

func tryDecryptCBC(block cipher.Block, iv, data []byte) ([]byte, bool) {
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, false
	}
	plain := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, data)
	unpadded, ok := pkcs7Unpad(plain, aes.BlockSize)
	if !ok {
		zeroBytes(plain)
		return nil, false
	}
	return unpadded, true
}

// pkcs7Unpad 严格校验 PKCS#7 填充，失败即视为密钥或密文不匹配。
func pkcs7Unpad(data []byte, blockSize int) ([]byte, bool) {
	if len(data) == 0 || len(data)%blockSize != 0 {
		return nil, false
	}
	padding := int(data[len(data)-1])
	if padding < 1 || padding > blockSize || padding > len(data) {
		return nil, false
	}
	for i := len(data) - padding; i < len(data); i++ {
		if int(data[i]) != padding {
			return nil, false
		}
	}
	return data[:len(data)-padding], true
}

// ParseAutoLoginPlain 从解密后的明文中宽松提取账号与密码。
// 支持 JSON（键名 password/pass/pwd 与 username/user/account）以及纯文本：
// 单行为密码或 key=value 形式，两行为“用户名 + 密码”。
func ParseAutoLoginPlain(plain []byte) (username, password string) {
	cleaned := bytes.TrimFunc(plain, func(r rune) bool {
		return r == 0 || r == ' ' || r == '\t' || r == '\r' || r == '\n'
	})
	if len(cleaned) == 0 {
		return "", ""
	}
	if user, pass, ok := parseAutoLoginJSON(cleaned); ok {
		return user, pass
	}
	text := strings.ReplaceAll(string(cleaned), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := splitNonEmptyLines(text)
	if len(lines) == 0 {
		return "", ""
	}
	if len(lines) == 1 {
		if kvs := parseKeyValueLines(lines); len(kvs) > 0 {
			return kvs["username"], kvs["password"]
		}
		return "", lines[0]
	}
	if kvs := parseKeyValueLines(lines); len(kvs) > 0 && kvs["password"] != "" {
		return kvs["username"], kvs["password"]
	}
	return lines[0], lines[1]
}

func parseAutoLoginJSON(data []byte) (username, password string, ok bool) {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return "", "", false
	}
	if nested, ok := raw["autoLogin"].(map[string]any); ok {
		raw = nested
	}
	// WindTerm 真实明文使用大写 Password、session.user 与 PasswordEnabled，
	// 这里按键名大小写不敏感匹配，兼容社区样本与不同版本的键名差异。
	fields := autoLoginFields{enabled: true}
	for key, value := range raw {
		applyAutoLoginField(&fields, key, value)
	}
	if !fields.enabled {
		// PasswordEnabled=false 表示用户在 WindTerm 中未启用保存密码，不得回退为自动登录。
		fields.password = ""
	}
	if fields.password == "" && fields.username == "" {
		return "", "", false
	}
	return fields.username, fields.password, true
}

type autoLoginFields struct {
	username string
	password string
	enabled  bool
}

func applyAutoLoginField(fields *autoLoginFields, key string, value any) {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "password", "pass", "pwd", "secret":
		if text, isString := value.(string); isString && text != "" && fields.password == "" {
			fields.password = text
		}
	case "username", "user", "account", "login", "name", "session.user":
		if text, isString := value.(string); isString && text != "" && fields.username == "" {
			fields.username = text
		}
	case "passwordenabled":
		if flag, valid := boolValue(value); valid {
			fields.enabled = flag
		}
	}
}

func boolValue(value any) (flag, valid bool) {
	switch typed := value.(type) {
	case bool:
		return typed, true
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "true", "1", "yes":
			return true, true
		case "false", "0", "no":
			return false, true
		}
	case float64:
		return typed != 0, true
	}
	return false, false
}

func splitNonEmptyLines(text string) []string {
	rawLines := strings.Split(text, "\n")
	lines := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	return lines
}

func parseKeyValueLines(lines []string) map[string]string {
	result := map[string]string{}
	for _, line := range lines {
		separator := strings.IndexAny(line, "=:")
		if separator <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:separator]))
		value := strings.TrimSpace(line[separator+1:])
		switch key {
		case "password", "pass", "pwd":
			result["password"] = value
		case "username", "user", "account", "login":
			result["username"] = value
		}
	}
	return result
}

// zeroBytes 覆写敏感字节切片。
func zeroBytes(data []byte) {
	for i := range data {
		data[i] = 0
	}
}
