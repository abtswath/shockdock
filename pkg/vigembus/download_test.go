//go:build windows

package vigembus

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

type releaseTransport func(*http.Request) (*http.Response, error)

func (transport releaseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return transport(req)
}

func TestDownloadLatest(t *testing.T) {
	const name = "ViGEmBus_1.22.0_x64_x86_arm64.exe"
	const address = "https://github.com/nefarius/ViGEmBus/releases/download/v1.22.0/" + name
	const body = "test installer"

	for _, valid := range []bool{true, false} {
		digest := sha256.Sum256([]byte(body))
		if !valid {
			digest[0] ^= 0xff
		}
		client := &http.Client{Transport: releaseTransport(func(req *http.Request) (*http.Response, error) {
			var content string
			switch req.URL.String() {
			case latestReleaseURL:
				content = fmt.Sprintf(`{"tag_name":"v1.22.0","assets":[{"name":%q,"browser_download_url":%q,"size":%d,"digest":"sha256:%x"}]}`, name, address, len(body), digest)
			case address:
				content = body
			default:
				return nil, fmt.Errorf("unexpected URL %s", req.URL)
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(content)), ContentLength: int64(len(content))}, nil
		})}

		dir := t.TempDir()
		var progress []DownloadProgress
		path, err := downloadLatest(t.Context(), client, dir, func(update DownloadProgress) {
			progress = append(progress, update)
		})
		if !valid {
			files, readErr := os.ReadDir(dir)
			if err == nil || readErr != nil || len(files) != 0 {
				t.Fatalf("incorrect digest was not cleaned up: %v, %v, %v", err, files, readErr)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != body {
			t.Fatalf("downloaded data = %q, %v", data, err)
		}
		if len(progress) != 2 || progress[0] != (DownloadProgress{Total: int64(len(body))}) || progress[1] != (DownloadProgress{Received: int64(len(body)), Total: int64(len(body))}) {
			t.Fatalf("download progress = %+v", progress)
		}
	}
}

func TestDownloadLatestWhenAPIRateLimited(t *testing.T) {
	const body = "test installer"
	client := &http.Client{Transport: releaseTransport(func(req *http.Request) (*http.Response, error) {
		response := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: http.NoBody, Request: req}
		switch req.URL.String() {
		case latestReleaseURL:
			response.StatusCode = http.StatusForbidden
		case releasePageURL + "latest":
			response.StatusCode = http.StatusFound
			response.Header.Set("Location", releasePageURL+"tag/v1.22.0")
		case releasePageURL + "tag/v1.22.0":
		case releasePageURL + "download/v1.22.0/ViGEmBus_1.22.0_x64_x86_arm64.exe":
			response.Body = io.NopCloser(strings.NewReader(body))
			response.ContentLength = int64(len(body))
		default:
			return nil, fmt.Errorf("unexpected URL %s", req.URL)
		}
		return response, nil
	})}
	path, err := downloadLatest(t.Context(), client, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != body {
		t.Fatalf("downloaded data = %q, %v", data, err)
	}
}

func downloadOfficialInstaller(t *testing.T) string {
	t.Helper()
	if os.Getenv("SHOCKDOCK_TEST_VIGEMBUS_DOWNLOAD") != "1" {
		t.Skip("set SHOCKDOCK_TEST_VIGEMBUS_DOWNLOAD=1 to download without installing")
	}
	path, err := downloadLatest(context.Background(), githubClient, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return path
}
