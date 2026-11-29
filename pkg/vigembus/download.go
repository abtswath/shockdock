//go:build windows

package vigembus

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	latestReleaseURL = "https://api.github.com/repos/nefarius/ViGEmBus/releases/latest"
	releasePageURL   = "https://github.com/nefarius/ViGEmBus/releases/"
	maxInstallerSize = 128 << 20
)

// DownloadProgress reports the number of bytes transferred out of the asset size.
type DownloadProgress struct {
	Received int64
	Total    int64
}

var githubClient = &http.Client{
	Timeout: 5 * time.Minute,
	CheckRedirect: func(req *http.Request, previous []*http.Request) error {
		if len(previous) >= 5 {
			return errors.New("ViGEmBus 下载重定向次数过多")
		}
		if req.URL.Scheme != "https" {
			return errors.New("ViGEmBus 下载需要 HTTPS")
		}
		switch req.URL.Host {
		case "api.github.com", "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
			return nil
		default:
			return fmt.Errorf("非 GitHub 的下载重定向：%s", req.URL.Host)
		}
	},
}

type releaseAsset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
}

func downloadLatest(ctx context.Context, client *http.Client, dir string, progress func(DownloadProgress)) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestReleaseURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	response, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("查询 ViGEmBus 最新版本：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusForbidden || response.StatusCode == http.StatusTooManyRequests {
		return downloadFromReleasePage(ctx, client, dir, progress)
	}
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("查询 ViGEmBus 最新版本：HTTP %d", response.StatusCode)
	}

	var release struct {
		Tag    string         `json:"tag_name"`
		Assets []releaseAsset `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&release); err != nil {
		return "", fmt.Errorf("读取 ViGEmBus 发布信息：%w", err)
	}
	installer, err := installerAsset(release.Tag)
	if err != nil {
		return "", err
	}
	for _, asset := range release.Assets {
		if asset.Name == installer.Name && asset.URL == installer.URL && asset.Size > 0 && asset.Size <= maxInstallerSize {
			return downloadAsset(ctx, client, dir, asset, progress)
		}
	}
	return "", errors.New("ViGEmBus 最新发布中没有找到 Windows 安装包")
}

func downloadFromReleasePage(ctx context.Context, client *http.Client, dir string, progress func(DownloadProgress)) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, releasePageURL+"latest", nil)
	if err != nil {
		return "", err
	}
	response, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("打开 ViGEmBus 最新发布页面：%w", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("打开 ViGEmBus 最新发布页面：HTTP %d", response.StatusCode)
	}
	tag, valid := strings.CutPrefix(response.Request.URL.String(), releasePageURL+"tag/")
	if !valid {
		return "", errors.New("GitHub 未返回 ViGEmBus 最新发布标签")
	}
	asset, err := installerAsset(tag)
	if err != nil {
		return "", err
	}
	return downloadAsset(ctx, client, dir, asset, progress)
}

func installerAsset(tag string) (releaseAsset, error) {
	version, valid := strings.CutPrefix(tag, "v")
	if !valid || version == "" || strings.Trim(version, "0123456789.") != "" {
		return releaseAsset{}, errors.New("GitHub 返回了无效的 ViGEmBus 版本")
	}
	name := "ViGEmBus_" + version + "_x64_x86_arm64.exe"
	return releaseAsset{Name: name, URL: releasePageURL + "download/" + tag + "/" + name}, nil
}

func downloadAsset(ctx context.Context, client *http.Client, dir string, asset releaseAsset, progress func(DownloadProgress)) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.URL, nil)
	if err != nil {
		return "", err
	}
	response, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载 ViGEmBus：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载 ViGEmBus：HTTP %d", response.StatusCode)
	}
	if asset.Size == 0 {
		asset.Size = response.ContentLength
		if asset.Size <= 0 || asset.Size > maxInstallerSize {
			return "", errors.New("ViGEmBus 安装包大小无效")
		}
	}
	if response.ContentLength >= 0 && response.ContentLength != asset.Size {
		return "", errors.New("ViGEmBus 安装包大小与发布信息不符")
	}

	path := filepath.Join(dir, asset.Name)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	complete := false
	defer func() {
		if !complete {
			os.Remove(path)
		}
	}()

	if progress != nil {
		progress(DownloadProgress{Total: asset.Size})
	}
	hash := sha256.New()
	writer := &progressWriter{Writer: io.MultiWriter(file, hash), total: asset.Size, progress: progress}
	n, copyErr := io.Copy(writer, io.LimitReader(response.Body, asset.Size+1))
	if err := errors.Join(copyErr, file.Close()); err != nil {
		return "", fmt.Errorf("保存 ViGEmBus 安装包：%w", err)
	}
	if n != asset.Size {
		return "", errors.New("ViGEmBus 安装包下载不完整")
	}
	if asset.Digest != "" && !strings.EqualFold(asset.Digest, "sha256:"+hex.EncodeToString(hash.Sum(nil))) {
		return "", errors.New("ViGEmBus 安装包 SHA-256 校验失败")
	}
	complete = true
	return path, nil
}

type progressWriter struct {
	io.Writer
	total, received int64
	progress        func(DownloadProgress)
}

func (w *progressWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	previous := w.received * 100 / w.total
	w.received = min(w.received+int64(n), w.total)
	if w.progress != nil && w.received*100/w.total > previous {
		w.progress(DownloadProgress{Received: w.received, Total: w.total})
	}
	return n, err
}
