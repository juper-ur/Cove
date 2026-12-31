package service

import (
	"errors"
	"strings"
	"testing"

	"github.com/juper-ur/Cove/internal/domain"
)

type fakeSFTPClient struct {
	mkdirPath   string
	renameFrom  string
	renameTo    string
	deletedPath string
	downloadOut string
	uploadNames []string
	closed      bool
}

func (f *fakeSFTPClient) Getwd() (string, error) { return "/home/demo", nil }
func (f *fakeSFTPClient) List(string) ([]domain.SFTPEntry, error) {
	return []domain.SFTPEntry{{Name: "a.txt", Path: "/home/demo/a.txt"}}, nil
}
func (f *fakeSFTPClient) Mkdir(remotePath string) error {
	f.mkdirPath = remotePath
	return nil
}
func (f *fakeSFTPClient) Rename(oldPath, newPath string) error {
	f.renameFrom, f.renameTo = oldPath, newPath
	return nil
}
func (f *fakeSFTPClient) Delete(remotePath string) error {
	f.deletedPath = remotePath
	return nil
}
func (f *fakeSFTPClient) Upload(localPath, remoteDir string) error {
	f.uploadNames = append(f.uploadNames, localPath+"->"+remoteDir)
	return nil
}
func (f *fakeSFTPClient) Download(remotePath, localPath string) error {
	f.downloadOut = remotePath + "->" + localPath
	return nil
}
func (f *fakeSFTPClient) Close() error { f.closed = true; return nil }

type fakeOpener struct {
	client *fakeSFTPClient
	calls  int
	err    error
}

func (f *fakeOpener) OpenSFTP(string) (domain.SFTPClient, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return f.client, nil
}

type fakeDialogs struct {
	openPaths  []string
	savePath   string
	saveErr    error
	lastSaveAs string
}

func (f *fakeDialogs) ChooseSavePath(defaultName string) (string, error) {
	f.lastSaveAs = defaultName
	return f.savePath, f.saveErr
}
func (f *fakeDialogs) ChooseOpenPaths() ([]string, error) { return f.openPaths, nil }

func TestSFTPFileService_OpenListUploadDownload(t *testing.T) {
	client := &fakeSFTPClient{}
	opener := &fakeOpener{client: client}
	dialogs := &fakeDialogs{openPaths: []string{`C:\tmp\a.txt`}, savePath: `C:\tmp\out.txt`}
	svc := NewSFTPFileService(opener, dialogs)

	home, err := svc.Open("s1")
	if err != nil || home != "/home/demo" {
		t.Fatalf("Open = %q, %v", home, err)
	}
	if _, err := svc.List("s1", "/home/demo"); err != nil {
		t.Fatalf("List: %v", err)
	}
	if opener.calls != 1 {
		t.Fatalf("OpenSFTP calls = %d, want 1 (reuse per session)", opener.calls)
	}
	if _, err := svc.Upload("s1", "/home/demo"); err != nil || len(client.uploadNames) != 1 {
		t.Fatalf("Upload = %v, %v", err, client.uploadNames)
	}
	local, err := svc.Download("s1", "/home/demo/a.txt")
	if err != nil || local != `C:\tmp\out.txt` || dialogs.lastSaveAs != "a.txt" {
		t.Fatalf("Download = %q, %v, default = %q", local, err, dialogs.lastSaveAs)
	}
	if client.downloadOut != `/home/demo/a.txt->C:\tmp\out.txt` {
		t.Fatalf("download mapping = %q", client.downloadOut)
	}
}

func TestSFTPFileService_MutationsAndClose(t *testing.T) {
	client := &fakeSFTPClient{}
	svc := NewSFTPFileService(&fakeOpener{client: client}, &fakeDialogs{})

	if err := svc.Mkdir("s1", "/home/demo", "logs"); err != nil || client.mkdirPath != "/home/demo/logs" {
		t.Fatalf("Mkdir = %v, path = %q", err, client.mkdirPath)
	}
	if err := svc.Rename("s1", "/home/demo/a.txt", "b.txt"); err != nil ||
		client.renameFrom != "/home/demo/a.txt" || client.renameTo != "/home/demo/b.txt" {
		t.Fatalf("Rename = %v, %q -> %q", err, client.renameFrom, client.renameTo)
	}
	if err := svc.Delete("s1", "/home/demo/a.txt"); err != nil || client.deletedPath != "/home/demo/a.txt" {
		t.Fatalf("Delete = %v, path = %q", err, client.deletedPath)
	}
	if err := svc.Close("s1"); err != nil || !client.closed {
		t.Fatalf("Close = %v, closed = %v", err, client.closed)
	}
}

func TestSFTPFileService_RejectsUnsafeNamesAndPaths(t *testing.T) {
	client := &fakeSFTPClient{}
	opener := &fakeOpener{client: client}
	svc := NewSFTPFileService(opener, &fakeDialogs{})

	for _, name := range []string{"", "  ", ".", "..", "a/b", `a\b`, "a\x00b"} {
		if err := svc.Mkdir("s1", "/tmp", name); err == nil {
			t.Fatalf("Mkdir accepted unsafe name %q", name)
		}
		if err := svc.Rename("s1", "/tmp/x", name); err == nil {
			t.Fatalf("Rename accepted unsafe name %q", name)
		}
	}
	for _, p := range []string{"", "/", ".", ".."} {
		if err := svc.Delete("s1", p); err == nil {
			t.Fatalf("Delete accepted unsafe path %q", p)
		}
	}
	// 非法名称不应触发通道打开。
	if opener.calls != 0 {
		t.Fatalf("OpenSFTP calls = %d, want 0", opener.calls)
	}
}

func TestSFTPFileService_CancelledDialogs(t *testing.T) {
	client := &fakeSFTPClient{}
	svc := NewSFTPFileService(&fakeOpener{client: client}, &fakeDialogs{})
	local, err := svc.Download("s1", "/home/demo/a.txt")
	if err != nil || local != "" || client.downloadOut != "" {
		t.Fatalf("cancelled Download = %q, %v, %q", local, err, client.downloadOut)
	}
	uploaded, err := svc.Upload("s1", "/home/demo")
	if err != nil || len(uploaded) != 0 {
		t.Fatalf("cancelled Upload = %v, %v", uploaded, err)
	}
}

func TestSFTPFileService_PropagatesOpenError(t *testing.T) {
	svc := NewSFTPFileService(&fakeOpener{err: errors.New("sftp unavailable")}, &fakeDialogs{})
	if _, err := svc.Open("s1"); err == nil || !strings.Contains(err.Error(), "sftp unavailable") {
		t.Fatalf("Open error = %v", err)
	}
}
