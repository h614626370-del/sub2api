package service

import (
	"archive/zip"
	"bytes"
	"io"
	"io/fs"
	"path"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const MaxHomepageArchiveBytes = MaxHomepageBytes + MaxHomepageTotalAssetBytes + 1<<20

var (
	ErrHomepageArchiveTooLarge = infraerrors.BadRequest("HOMEPAGE_ARCHIVE_TOO_LARGE", "homepage ZIP must not exceed 10 MiB")
	errHomepageArchiveInvalid  = infraerrors.BadRequest("HOMEPAGE_ARCHIVE_INVALID", "invalid homepage ZIP")
	errHomepageArchiveLayout   = infraerrors.BadRequest("HOMEPAGE_ARCHIVE_LAYOUT", "homepage files must be at the ZIP root or in one common folder")
)

type HomepageArchive struct {
	EntryFile string               `json:"entry_file"`
	HTML      string               `json:"html"`
	Assets    []HomepageAssetInput `json:"assets"`
}

// ParseHomepageArchive validates the upload without changing the published homepage.
func ParseHomepageArchive(data []byte) (HomepageArchive, error) {
	var result HomepageArchive
	if len(data) > MaxHomepageArchiveBytes {
		return result, ErrHomepageArchiveTooLarge
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(archive.File) > 4*(MaxHomepageAssets+2) {
		return result, errHomepageArchiveInvalid
	}

	files := make(map[string]*zip.File)
	var folder string
	for _, entry := range archive.File {
		name := strings.TrimSuffix(entry.Name, "/")
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:\x00") {
			return result, errHomepageArchiveInvalid
		}
		if entry.FileInfo().IsDir() {
			continue
		}
		if !entry.Mode().IsRegular() {
			return result, errHomepageArchiveInvalid
		}
		if path.Base(name) == ".DS_Store" || strings.HasPrefix(name, "__MACOSX/") {
			continue
		}
		dir, base := path.Dir(name), path.Base(name)
		if strings.Contains(dir, "/") || (folder != "" && folder != dir) {
			return result, errHomepageArchiveLayout
		}
		folder = dir
		key := strings.ToLower(base)
		if files[key] != nil {
			return result, errHomepageArchiveInvalid
		}
		files[key] = entry
	}

	result.EntryFile = "index.html"
	if files[result.EntryFile] == nil {
		result.EntryFile = "home.html"
	}
	if files[result.EntryFile] == nil {
		return HomepageArchive{}, infraerrors.BadRequest("HOMEPAGE_ENTRY_REQUIRED", "homepage ZIP is missing index.html or home.html")
	}
	html, err := readHomepageArchiveEntry(files[result.EntryFile], MaxHomepageBytes, infraerrors.BadRequest("HOMEPAGE_TOO_LARGE", "homepage HTML must not exceed 1 MiB"))
	if err != nil {
		return HomepageArchive{}, err
	}
	cfg := HomepageConfig{HTML: string(html), EntryFile: result.EntryFile}
	if err := validateHomepage(&cfg); err != nil {
		return HomepageArchive{}, err
	}
	if cfg.HTML == "" {
		return HomepageArchive{}, infraerrors.BadRequest("HOMEPAGE_INVALID_DOCUMENT", "include an HTML doctype")
	}
	result.HTML = cfg.HTML
	delete(files, "index.html")
	delete(files, "home.html")
	if len(files) > MaxHomepageAssets {
		return HomepageArchive{}, ErrHomepageAssetsTooLarge
	}

	result.Assets = make([]HomepageAssetInput, 0, len(files))
	total := 0
	for _, entry := range archive.File {
		name := path.Base(entry.Name)
		if files[strings.ToLower(name)] != entry {
			continue
		}
		if !ValidHomepageAssetName(name) {
			return HomepageArchive{}, ErrHomepageAssetInvalid
		}
		limit := min(MaxHomepageAssetBytes, MaxHomepageTotalAssetBytes-total)
		data, err := readHomepageArchiveEntry(entry, limit, ErrHomepageAssetsTooLarge)
		if err != nil {
			return HomepageArchive{}, err
		}
		total += len(data)
		result.Assets = append(result.Assets, HomepageAssetInput{Name: name, Data: data})
	}
	if _, _, err := prepareHomepageAssets(nil, result.Assets); err != nil {
		return HomepageArchive{}, err
	}
	return result, nil
}

func readHomepageArchiveEntry(entry *zip.File, limit int, tooLarge error) ([]byte, error) {
	if entry.UncompressedSize64 > uint64(limit) {
		return nil, tooLarge
	}
	reader, err := entry.Open()
	if err != nil {
		return nil, errHomepageArchiveInvalid
	}
	defer func() { _ = reader.Close() }()
	data, err := io.ReadAll(io.LimitReader(reader, int64(limit)+1))
	if err != nil {
		return nil, errHomepageArchiveInvalid
	}
	if len(data) > limit {
		return nil, tooLarge
	}
	return data, nil
}
