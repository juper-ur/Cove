package service

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeFileDialogs struct {
	savePath  string
	openPaths []string
}

func (f *fakeFileDialogs) ChooseSavePath(string) (string, error) {
	return f.savePath, nil
}

func (f *fakeFileDialogs) ChooseOpenPaths() ([]string, error) {
	return f.openPaths, nil
}

func TestFileService_WriteRequiresApprovedSavePath(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "out.bin")
	svc := NewFileService(&fakeFileDialogs{savePath: target})
	data := base64.StdEncoding.EncodeToString([]byte("hello"))

	if err := svc.WriteFileBase64(filepath.Join(dir, "evil.bin"), data); err == nil {
		t.Fatal("未经保存对话框确认的路径必须被拒绝")
	}
	if _, err := svc.ChooseSavePath("out.bin"); err != nil {
		t.Fatalf("ChooseSavePath: %v", err)
	}
	if err := svc.WriteFileBase64(target, data); err != nil {
		t.Fatalf("WriteFileBase64: %v", err)
	}
	got, err := os.ReadFile(target) //nolint:gosec // 测试读取自身临时目录下的输出文件
	if err != nil || string(got) != "hello" {
		t.Fatalf("写入内容不正确: %q err=%v", got, err)
	}
	if err := svc.WriteFileBase64(target, data); err == nil || !strings.Contains(err.Error(), "已拒绝") {
		t.Fatalf("路径授权应只能消费一次，实际错误: %v", err)
	}
}
