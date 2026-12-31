// Package security 提供基于信封加密的本地凭据保险库。
// 数据密钥（DEK）保存在操作系统钥匙串中，凭据以 AES-256-GCM 加密后写入 SQLite，
// 明文口令只在内存中短暂存在，不落盘、不进入日志与前端事件。
package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/zalando/go-keyring"
	_ "modernc.org/sqlite" // 注册纯 Go SQLite 驱动，避免 CGO 依赖

	"github.com/juper-ur/Cove/internal/domain"
)

const (
	keyringService       = "cove-vault"
	legacyKeyringService = "ssh-terminal-vault"
	keyringAccount       = "dek-v1"
	cipherPrefix         = "v1:"
	dekSize              = 32
)

// ErrKeyNotFound 表示钥匙串中尚无本应用的保险库密钥。
var ErrKeyNotFound = errors.New("保险库密钥不存在")

// KeyProvider 抽象系统钥匙串，便于在测试中注入内存实现。
type KeyProvider interface {
	Load(service, account string) (string, error)
	Save(service, account, value string) error
}

// KeyringKeyProvider 使用 go-keyring 访问操作系统钥匙串（Windows 上为凭据管理器）。
type KeyringKeyProvider struct{}

// Load 从系统钥匙串读取密钥。
func (KeyringKeyProvider) Load(service, account string) (string, error) {
	value, err := keyring.Get(service, account)
	if err != nil {
		if errors.Is(err, keyring.ErrNotFound) {
			return "", ErrKeyNotFound
		}
		return "", fmt.Errorf("读取系统钥匙串失败: %w", err)
	}
	return value, nil
}

// Save 将密钥写入系统钥匙串。
func (KeyringKeyProvider) Save(service, account, value string) error {
	if err := keyring.Set(service, account, value); err != nil {
		return fmt.Errorf("写入系统钥匙串失败: %w", err)
	}
	return nil
}

// Vault 是凭据保险库，实现 domain.CredentialStore。
type Vault struct {
	mu  sync.Mutex
	db  *sql.DB
	dek []byte
}

// OpenVault 打开或创建位于 dbPath 的保险库，并从钥匙串获取或生成数据密钥。
func OpenVault(dbPath string, keys KeyProvider) (*Vault, error) {
	if dbPath == "" {
		return nil, errors.New("保险库路径不能为空")
	}
	if keys == nil {
		return nil, errors.New("保险库缺少密钥提供者")
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, fmt.Errorf("创建保险库目录失败: %w", err)
	}
	dsn := dbPath + "?_pragma=busy_timeout(5000)"
	//nolint:gosec // 路径来自应用配置目录，不接受外部输入
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开保险库失败: %w", err)
	}
	db.SetMaxOpenConns(1)
	if err := initSchema(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	dek, err := loadOrCreateDEK(keys)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Vault{db: db, dek: dek}, nil
}

func initSchema(db *sql.DB) error {
	const schema = `
CREATE TABLE IF NOT EXISTS credentials (
    scope      TEXT PRIMARY KEY,
    ciphertext TEXT NOT NULL,
    updated_at TEXT NOT NULL
);`
	if _, err := db.Exec(schema); err != nil {
		return fmt.Errorf("初始化保险库表失败: %w", err)
	}
	return nil
}

func loadOrCreateDEK(keys KeyProvider) ([]byte, error) {
	encoded, err := keys.Load(keyringService, keyringAccount)
	if err == nil {
		return decodeDEK(encoded)
	}
	if !errors.Is(err, ErrKeyNotFound) {
		return nil, fmt.Errorf("读取保险库密钥失败: %w", err)
	}
	// 兼容旧版服务名：首次以 Cove 名称启动时把旧密钥复制到新服务名下。
	legacy, legacyErr := keys.Load(legacyKeyringService, keyringAccount)
	if legacyErr == nil {
		dek, decodeErr := decodeDEK(legacy)
		if decodeErr != nil {
			return nil, decodeErr
		}
		if saveErr := keys.Save(keyringService, keyringAccount, legacy); saveErr != nil {
			zero(dek)
			return nil, fmt.Errorf("迁移保险库密钥失败: %w", saveErr)
		}
		return dek, nil
	}
	if !errors.Is(legacyErr, ErrKeyNotFound) {
		return nil, fmt.Errorf("读取旧版保险库密钥失败: %w", legacyErr)
	}
	return createDEK(keys)
}

func decodeDEK(encoded string) ([]byte, error) {
	dek, err := hex.DecodeString(encoded)
	if err != nil || len(dek) != dekSize {
		return nil, errors.New("保险库密钥格式无效")
	}
	return dek, nil
}

func createDEK(keys KeyProvider) ([]byte, error) {
	dek := make([]byte, dekSize)
	if _, err := io.ReadFull(rand.Reader, dek); err != nil {
		zero(dek)
		return nil, fmt.Errorf("生成保险库密钥失败: %w", err)
	}
	if err := keys.Save(keyringService, keyringAccount, hex.EncodeToString(dek)); err != nil {
		zero(dek)
		return nil, fmt.Errorf("保存保险库密钥失败: %w", err)
	}
	return dek, nil
}

// Save 加密保存指定主机的凭据；两个口令均为空时删除既有条目。
func (v *Vault) Save(profileID string, cred domain.Credential) error {
	if profileID == "" {
		return errors.New("主机 ID 不能为空")
	}
	if cred.Password == "" && cred.PrivateKeyPassphrase == "" {
		return v.Delete(profileID)
	}
	plain, err := json.Marshal(cred)
	if err != nil {
		return fmt.Errorf("序列化凭据失败: %w", err)
	}
	defer zero(plain)
	sealed, err := v.seal(profileID, plain)
	if err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	_, err = v.db.Exec(
		`INSERT INTO credentials (scope, ciphertext, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(scope) DO UPDATE SET ciphertext = excluded.ciphertext, updated_at = excluded.updated_at`,
		profileID, sealed, time.Now().UTC().Format(time.RFC3339),
	)
	if err != nil {
		return fmt.Errorf("写入凭据失败: %w", err)
	}
	return nil
}

// Load 解密读取指定主机的凭据；不存在时返回 domain.ErrCredentialNotFound。
func (v *Vault) Load(profileID string) (domain.Credential, error) {
	sealed, err := v.getSealed(profileID)
	if err != nil {
		return domain.Credential{}, err
	}
	plain, err := v.open(profileID, sealed)
	if err != nil {
		return domain.Credential{}, err
	}
	defer zero(plain)
	var cred domain.Credential
	if err := json.Unmarshal(plain, &cred); err != nil {
		return domain.Credential{}, fmt.Errorf("解析凭据失败: %w", err)
	}
	return cred, nil
}

// Has 判断指定主机是否存有可解密的凭据。
func (v *Vault) Has(profileID string) bool {
	_, err := v.Load(profileID)
	return err == nil
}

// Delete 移除指定主机的加密凭据；条目不存在时静默返回。
func (v *Vault) Delete(profileID string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, err := v.db.Exec(`DELETE FROM credentials WHERE scope = ?`, profileID); err != nil {
		return fmt.Errorf("删除凭据失败: %w", err)
	}
	return nil
}

// Close 关闭底层数据库连接并清零内存中的数据密钥。
func (v *Vault) Close() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	zero(v.dek)
	v.dek = nil
	if err := v.db.Close(); err != nil {
		return fmt.Errorf("关闭保险库失败: %w", err)
	}
	return nil
}

func (v *Vault) getSealed(profileID string) (string, error) {
	if profileID == "" {
		return "", errors.New("主机 ID 不能为空")
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	var sealed string
	err := v.db.QueryRow(`SELECT ciphertext FROM credentials WHERE scope = ?`, profileID).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", domain.ErrCredentialNotFound
	}
	if err != nil {
		return "", fmt.Errorf("读取凭据失败: %w", err)
	}
	return sealed, nil
}

// seal 使用 AES-256-GCM 加密明文，AAD 绑定 scope 防止密文被挪用到其他条目。
func (v *Vault) seal(scope string, plain []byte) (string, error) {
	gcm, err := v.aead()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("生成加密随机数失败: %w", err)
	}
	sealed := gcm.Seal(nonce, nonce, plain, []byte(scope))
	return cipherPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

func (v *Vault) open(scope, sealed string) ([]byte, error) {
	if len(sealed) <= len(cipherPrefix) || sealed[:len(cipherPrefix)] != cipherPrefix {
		return nil, errors.New("凭据密文格式无效")
	}
	raw, err := base64.StdEncoding.DecodeString(sealed[len(cipherPrefix):])
	if err != nil {
		return nil, fmt.Errorf("解码凭据密文失败: %w", err)
	}
	gcm, err := v.aead()
	if err != nil {
		return nil, err
	}
	if len(raw) < gcm.NonceSize() {
		return nil, errors.New("凭据密文长度无效")
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], []byte(scope))
	if err != nil {
		return nil, errors.New("凭据解密失败（密钥可能已变化）")
	}
	return plain, nil
}

func (v *Vault) aead() (cipher.AEAD, error) {
	if len(v.dek) != dekSize {
		return nil, errors.New("保险库未解锁")
	}
	block, err := aes.NewCipher(v.dek)
	if err != nil {
		return nil, fmt.Errorf("初始化加密器失败: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("初始化 GCM 失败: %w", err)
	}
	return gcm, nil
}

// zero 覆写字节切片，减少敏感材料在内存中的驻留时间。
func zero(data []byte) {
	for i := range data {
		data[i] = 0
	}
}
