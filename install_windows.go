package main

import (
	"context"
	"crypto/sha256"
	"debug/pe"
	_ "embed"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"
)

//go:embed install_update.ps1
var installerScript string

func downloadUpdate(ctx context.Context, client *http.Client, info updateInfo, dir string, progress func(int)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.link, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub вернул HTTP %d", res.StatusCode)
	}
	if res.ContentLength >= 0 && res.ContentLength != info.size {
		return fmt.Errorf("размер файла отличается от указанного в релизе")
	}
	path := filepath.Join(dir, "candidate.exe")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	hash := sha256.New()
	written := int64(0)
	last := -1
	notify := func(p []byte) (int, error) {
		n, e := f.Write(p)
		hash.Write(p[:n])
		written += int64(n)
		pct := int(written * 100 / info.size)
		if pct > last && pct <= 100 {
			last = pct
			progress(pct)
		}
		return n, e
	}
	_, copyErr := io.Copy(writerFunc(notify), io.LimitReader(res.Body, info.size+1))
	closeErr := f.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if written != info.size || fmt.Sprintf("%x", hash.Sum(nil)) != info.digest {
		return fmt.Errorf("размер или SHA-256 не совпадает с релизом")
	}
	image, err := pe.Open(path)
	if err != nil {
		return fmt.Errorf("неверный формат исполняемого файла: %w", err)
	}
	defer image.Close()
	machines := map[string]uint16{"amd64": pe.IMAGE_FILE_MACHINE_AMD64, "386": pe.IMAGE_FILE_MACHINE_I386, "arm64": pe.IMAGE_FILE_MACHINE_ARM64}
	if image.Machine != machines[runtime.GOARCH] || image.Characteristics&pe.IMAGE_FILE_DLL != 0 {
		return fmt.Errorf("этот файл не подходит для архитектуры %s", runtime.GOARCH)
	}
	return nil
}

type writerFunc func([]byte) (int, error)

func (fn writerFunc) Write(p []byte) (int, error) { return fn(p) }

// The helper holds an actual process handle before acknowledging readiness.
// Paths are passed as data, outside PowerShell source code.
func startInstaller(ctx context.Context, exe, dir, digest string, pid int) error {
	ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.Command(ps, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", installerScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), "ZETS_INSTALL_TARGET="+exe, "ZETS_INSTALL_STAGE="+dir, "ZETS_INSTALL_SHA="+digest, "ZETS_INSTALL_PID="+strconv.Itoa(pid))
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	ticker := time.NewTicker(60 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ticker.C:
			if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
				return nil
			}
		case err := <-done:
			detail, _ := os.ReadFile(filepath.Join(dir, "failure.txt"))
			return fmt.Errorf("подготовка замены: %v %s", err, detail)
		case <-ctx.Done():
			cmd.Process.Kill()
			<-done
			return ctx.Err()
		case <-timer.C:
			cmd.Process.Kill()
			<-done
			return fmt.Errorf("служба замены файла не ответила")
		}
	}
}

func (w *inboxWindow) installUpdate() {
	if w.installing || w.update.Phase != "available" || w.state.Phase == "processing" || w.state.Phase == "loading" {
		return
	}
	info := w.update
	w.installing = true
	ctx, cancel := context.WithCancel(context.Background())
	w.cancelUpdate = cancel
	w.update.Phase, w.update.Message = "downloading", "Скачиваю "+info.Latest+"…"
	w.emit("showUpdate", w.update)
	go func() {
		exe, err := os.Executable()
		var stage string
		if err == nil {
			stage, err = os.MkdirTemp(filepath.Dir(exe), ".zets-update-")
		}
		if err == nil {
			err = downloadUpdate(ctx, &http.Client{Timeout: 5 * time.Minute}, info, stage, func(pct int) {
				w.post(func() { w.update.Percent = pct; w.emit("showUpdate", w.update) })
			})
		}
		if err == nil {
			w.post(func() {
				w.update.Phase, w.update.Message = "installing", "Файл проверен. Подготавливаю перезапуск…"
				w.emit("showUpdate", w.update)
			})
			err = startInstaller(ctx, exe, stage, info.digest, os.Getpid())
		}
		if err != nil && stage != "" {
			for _, name := range []string{"candidate.exe", "ready", "failure.txt"} {
				os.Remove(filepath.Join(stage, name))
			}
			os.Remove(stage)
		}
		w.post(func() {
			cancel()
			w.cancelUpdate = nil
			if err == nil || w.closeAfterDownload {
				w.window.Close()
				return
			}
			w.installing = false
			w.update = info
			w.update.Message = "Не удалось обновить приложение: " + err.Error()
			w.emit("showUpdate", w.update)
		})
	}()
}
