package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// The activity model runs inside the app: on first use it downloads a pinned
// llama.cpp server build and a pinned Qwen3 model, checks both against fixed
// SHA-256 hashes, and keeps them in the app's data folder. Neither is part of
// the executable, so app updates stay small and the model downloads only once.

type pinnedDownload struct {
	name   string
	url    string
	sha256 string
	size   int64
}

// llama.cpp release b12931 (2 December 2026). Vulkan builds use the GPU when a
// driver provides Vulkan and fall back to the CPU otherwise; macOS builds use Metal.
const runtimeVersion = "b12931"

var runtimeDownloads = map[string]pinnedDownload{
	"windows/amd64": {
		name:   "llama-b12931-bin-win-vulkan-x64.zip",
		url:    "https://github.com/ggml-org/llama.cpp/releases/download/b12931/llama-b12931-bin-win-vulkan-x64.zip",
		sha256: "49e61d5cad2794d40fcb405314adc423fe8e26d16ea29ca0de604fb397d0f727",
		size:   38100116,
	},
	"darwin/arm64": {
		name:   "llama-b12931-bin-macos-arm64.tar.gz",
		url:    "https://github.com/ggml-org/llama.cpp/releases/download/b12931/llama-b12931-bin-macos-arm64.tar.gz",
		sha256: "7895967b0e1389f6e7b00c6e1cd4104adee1824a4b7f752e89a8e90656684696",
		size:   17056774,
	},
	"darwin/amd64": {
		name:   "llama-b12931-bin-macos-x64.tar.gz",
		url:    "https://github.com/ggml-org/llama.cpp/releases/download/b12931/llama-b12931-bin-macos-x64.tar.gz",
		sha256: "76d70f028c364da649f21c49a67ac9bffae10818635f68f59404e3f4fb27602b",
		size:   12769237,
	},
	"linux/amd64": {
		name:   "llama-b12931-bin-ubuntu-vulkan-x64.tar.gz",
		url:    "https://github.com/ggml-org/llama.cpp/releases/download/b12931/llama-b12931-bin-ubuntu-vulkan-x64.tar.gz",
		sha256: "d537f88bfa1118837ca27cd73d5e6e2db3497133425b080376e24352a25e2b08",
		size:   36000078,
	},
	"linux/arm64": {
		name:   "llama-b12931-bin-ubuntu-vulkan-arm64.tar.gz",
		url:    "https://github.com/ggml-org/llama.cpp/releases/download/b12931/llama-b12931-bin-ubuntu-vulkan-arm64.tar.gz",
		sha256: "ef1069a26b9a8d32a4bfcba467e41f64fa4ddb8576658296498b6f7290c48963",
		size:   29204299,
	},
}

// Qwen3 4B, 4-bit quantised, from Qwen's own repository at a fixed revision.
var modelDownload = pinnedDownload{
	name:   "Qwen3-4B-Q4_K_M.gguf",
	url:    "https://huggingface.co/Qwen/Qwen3-4B-GGUF/resolve/bc640142c66e1fdd12af0bd68f40445458f3869b/Qwen3-4B-Q4_K_M.gguf",
	sha256: "7485fe6f11af29433bc51cab58009521f205840f5b4ae3a32fa7f92e8534fdf5",
	size:   2497280256,
}

var errUnsupportedPlatform = errors.New("activity details are not available on this platform")

// localModelPaths are the installed server binary and model file.
type localModelPaths struct {
	server string
	model  string
}

func aiDirectory() (string, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(configDir, "AutomaticUsageTracker", "ai"), nil
}

func serverBinaryName() string {
	if runtime.GOOS == "windows" {
		return "llama-server.exe"
	}
	return "llama-server"
}

// ensureLocalModel downloads and unpacks whatever is missing. progress gets the
// bytes done and total across both downloads.
func ensureLocalModel(ctx context.Context, progress func(done, total int64)) (localModelPaths, error) {
	runtimeDownload, ok := runtimeDownloads[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		return localModelPaths{}, errUnsupportedPlatform
	}
	dir, err := aiDirectory()
	if err != nil {
		return localModelPaths{}, err
	}
	runtimeDir := filepath.Join(dir, "runtime", runtimeVersion)
	modelPath := filepath.Join(dir, "models", modelDownload.name)

	server, serverErr := findServerBinary(runtimeDir)
	_, modelErr := os.Stat(modelPath)

	total := int64(0)
	if serverErr != nil {
		total += runtimeDownload.size
	}
	if modelErr != nil {
		total += modelDownload.size
	}
	done := int64(0)
	report := func(n int64) {
		if progress != nil {
			progress(done+n, total)
		}
	}

	if serverErr != nil {
		archive := filepath.Join(dir, "downloads", runtimeDownload.name)
		if err := downloadVerified(ctx, runtimeDownload, archive, report); err != nil {
			return localModelPaths{}, fmt.Errorf("download model runtime: %w", err)
		}
		done += runtimeDownload.size
		if err := extractArchive(archive, runtimeDir); err != nil {
			return localModelPaths{}, fmt.Errorf("unpack model runtime: %w", err)
		}
		_ = os.Remove(archive)
		if server, err = findServerBinary(runtimeDir); err != nil {
			return localModelPaths{}, err
		}
	}
	if modelErr != nil {
		if err := downloadVerified(ctx, modelDownload, modelPath, report); err != nil {
			return localModelPaths{}, fmt.Errorf("download model: %w", err)
		}
	}
	return localModelPaths{server: server, model: modelPath}, nil
}

func findServerBinary(runtimeDir string) (string, error) {
	found := ""
	err := filepath.WalkDir(runtimeDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && entry.Name() == serverBinaryName() {
			found = path
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", fmt.Errorf("%s not found in %s", serverBinaryName(), runtimeDir)
	}
	return found, nil
}

// downloadVerified downloads d to dest, resuming a partial download, and only
// moves it into place once its size and SHA-256 hash match.
func downloadVerified(ctx context.Context, d pinnedDownload, dest string, progress func(int64)) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return err
	}
	partial := dest + ".part"
	file, err := os.OpenFile(partial, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	offset, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if offset > d.size {
		if err := file.Truncate(0); err != nil {
			return err
		}
		offset = 0
	}

	if offset < d.size {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, d.url, nil)
		if err != nil {
			return err
		}
		if offset > 0 {
			request.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		switch {
		case response.StatusCode == http.StatusPartialContent && offset > 0:
		case response.StatusCode == http.StatusOK:
			// The server ignored the range: start again from the beginning.
			if err := file.Truncate(0); err != nil {
				return err
			}
			if _, err := file.Seek(0, io.SeekStart); err != nil {
				return err
			}
			offset = 0
		default:
			return fmt.Errorf("download %s: %s", d.name, response.Status)
		}
		written := offset
		buffer := make([]byte, 256*1024)
		for {
			n, readErr := response.Body.Read(buffer)
			if n > 0 {
				if written+int64(n) > d.size {
					return fmt.Errorf("download %s: larger than expected", d.name)
				}
				if _, err := file.Write(buffer[:n]); err != nil {
					return err
				}
				written += int64(n)
				progress(written)
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				return readErr
			}
		}
		if written != d.size {
			return fmt.Errorf("download %s: got %d of %d bytes", d.name, written, d.size)
		}
	}

	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return err
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != d.sha256 {
		file.Close()
		_ = os.Remove(partial)
		return fmt.Errorf("download %s: checksum mismatch", d.name)
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(partial, dest)
}

// extractArchive unpacks a .zip or .tar.gz into dest, refusing paths that
// would land outside it. It unpacks into a temporary folder first so a failed
// extraction never leaves a half-installed runtime behind.
func extractArchive(archive, dest string) error {
	staging := dest + ".unpacking"
	_ = os.RemoveAll(staging)
	if err := os.MkdirAll(staging, 0700); err != nil {
		return err
	}
	var err error
	if strings.HasSuffix(archive, ".zip") {
		err = extractZip(archive, staging)
	} else {
		err = extractTarGz(archive, staging)
	}
	if err != nil {
		_ = os.RemoveAll(staging)
		return err
	}
	_ = os.RemoveAll(dest)
	return os.Rename(staging, dest)
}

func safeJoin(root, name string) (string, error) {
	target := filepath.Join(root, filepath.FromSlash(name))
	relative, err := filepath.Rel(root, target)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return "", fmt.Errorf("archive entry %q escapes the install folder", name)
	}
	return target, nil
}

func writeFileFrom(target string, source io.Reader, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	file, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(file, source); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

func extractZip(archive, dest string) error {
	reader, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer reader.Close()
	for _, entry := range reader.File {
		target, err := safeJoin(dest, entry.Name)
		if err != nil {
			return err
		}
		if entry.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0700); err != nil {
				return err
			}
			continue
		}
		source, err := entry.Open()
		if err != nil {
			return err
		}
		err = writeFileFrom(target, source, 0700)
		source.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func extractTarGz(archive, dest string) error {
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer file.Close()
	decompressed, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer decompressed.Close()
	reader := tar.NewReader(decompressed)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		target, err := safeJoin(dest, header.Name)
		if err != nil {
			return err
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0700); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := writeFileFrom(target, reader, 0700); err != nil {
				return err
			}
		case tar.TypeSymlink:
			// Shared libraries are often symlinked to their versioned names.
			if filepath.IsAbs(header.Linkname) {
				return fmt.Errorf("archive link %q is absolute", header.Name)
			}
			if _, err := safeJoin(dest, filepath.Join(filepath.Dir(header.Name), header.Linkname)); err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
				return err
			}
			if err := os.Symlink(header.Linkname, target); err != nil {
				return err
			}
		}
	}
}
