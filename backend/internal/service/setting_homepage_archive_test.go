package service

import (
	"archive/zip"
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func homepageTestZIP(t *testing.T, files ...[2]string) []byte {
	t.Helper()
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	for _, file := range files {
		entry, err := writer.Create(file[0])
		require.NoError(t, err)
		_, err = entry.Write([]byte(file[1]))
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	return data.Bytes()
}

func TestHomepageArchiveReplaceAndRestore(t *testing.T) {
	ctx := context.Background()
	svc := &SettingService{settingRepo: &homepageRepoStub{}}
	page := HomepageConfig{Enabled: true, PublicOrigin: "https://public.example", HTML: "<!doctype html><title>Old</title>"}
	old := []HomepageAssetInput{{Name: "old.css", Data: []byte("body {}")}}
	state, err := svc.SaveHomepageWithAssets(ctx, 0, page, &old)
	require.NoError(t, err)
	html := "<!doctype html><title>New</title><script src=\"./Fluid.js\"></script>"
	parsed, err := ParseHomepageArchive(homepageTestZIP(t,
		[2]string{"upload/", ""},
		[2]string{"upload/INDEX.HTML", html},
		[2]string{"upload/home.html", page.HTML},
		[2]string{"upload/Fluid.js", "window.ready = true"},
		[2]string{"__MACOSX/upload/._INDEX.HTML", "metadata"},
	))
	require.NoError(t, err)
	require.Equal(t, "index.html", parsed.EntryFile)
	require.Equal(t, html, parsed.HTML)
	require.Equal(t, []HomepageAssetInput{{Name: "Fluid.js", Data: []byte("window.ready = true")}}, parsed.Assets)
	beforeSave, err := svc.GetHomepage(ctx)
	require.NoError(t, err)
	require.Equal(t, state, beforeSave)

	page.HTML, page.EntryFile = parsed.HTML, parsed.EntryFile
	state, err = svc.SaveHomepageWithAssets(ctx, state.Revision, page, &parsed.Assets)
	require.NoError(t, err)
	_, _, err = svc.PublicHomepageAsset(ctx, "old.css")
	require.ErrorIs(t, err, ErrHomepageAssetNotFound)
	restored, err := svc.RestoreHomepage(ctx, state.Revision)
	require.NoError(t, err)
	require.Contains(t, restored.HTML, "Old")
	_, _, err = svc.PublicHomepageAsset(ctx, "old.css")
	require.NoError(t, err)
	_, _, err = svc.PublicHomepageAsset(ctx, "Fluid.js")
	require.ErrorIs(t, err, ErrHomepageAssetNotFound)
}

func TestHomepageArchiveValidation(t *testing.T) {
	entry := [2]string{"index.html", "<!doctype html><title>Home</title>"}
	for _, tc := range []struct {
		name  string
		files [][2]string
		err   error
	}{
		{"valid HTML only", [][2]string{{"home.html", entry[1]}}, nil},
		{"missing entry", [][2]string{{"fluid.js", "void 0"}}, nil},
		{"traversal", [][2]string{entry, {"../bad.js", "void 0"}}, errHomepageArchiveInvalid},
		{"duplicate names", [][2]string{entry, {"INDEX.HTML", entry[1]}}, errHomepageArchiveInvalid},
		{"nested assets", [][2]string{entry, {"assets/bad.js", "void 0"}}, errHomepageArchiveLayout},
		{"invalid asset", [][2]string{entry, {"bad.png", "void 0"}}, ErrHomepageAssetInvalid},
		{"oversized asset", [][2]string{entry, {"bad.js", strings.Repeat("a", MaxHomepageAssetBytes+1)}}, ErrHomepageAssetsTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := ParseHomepageArchive(homepageTestZIP(t, tc.files...))
			switch {
			case tc.name == "missing entry":
				require.ErrorContains(t, err, "missing index.html or home.html")
			case tc.err != nil:
				require.ErrorIs(t, err, tc.err)
			default:
				require.NoError(t, err)
				require.Equal(t, "home.html", parsed.EntryFile)
				require.NotNil(t, parsed.Assets)
				require.Empty(t, parsed.Assets)
			}
		})
	}
	_, err := ParseHomepageArchive([]byte("not a ZIP"))
	require.ErrorIs(t, err, errHomepageArchiveInvalid)
}
