package service

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInstallerConfigValidation(t *testing.T) {
	for _, url := range []string{"", "javascript:alert(1)", "https://user:secret@example.com", "https://example.com?key=value"} {
		cfg := InstallerConfig{Enabled: true, BaseURL: url}
		require.Error(t, cfg.Validate())
	}
	cfg := InstallerConfig{BaseURL: "https://relay.example/v1/", Scripts: map[string]string{"codex-windows": DefaultInstallerScripts()["codex-windows"], "claude-linux": "echo custom"}}
	require.NoError(t, cfg.Validate())
	require.NotContains(t, cfg.Scripts, "codex-windows")
	for _, tool := range []string{"claude", "codex"} {
		for _, platform := range []string{"windows", "linux", "macos"} {
			script, err := cfg.Render(tool, platform, "test's-key")
			require.NoError(t, err)
			require.NotContains(t, script, "{{")
			require.Contains(t, script, "INSTALL_API_KEY")
			if platform == "windows" {
				require.True(t, strings.HasPrefix(script, "\ufeff"))
				require.NotContains(t, script, "test's-key")
			} else {
				require.Contains(t, script, `'test'\''s-key'`)
			}
			if tool == "claude" && platform == "linux" {
				require.Contains(t, script, "echo custom")
				require.NotContains(t, script, "/v1")
			}
			if tool == "codex" && platform == "linux" {
				require.Contains(t, script, "https://relay.example/v1'")
			}
		}
	}
}

// Exercise the actual download wrapper. In particular, PowerShell's param block
// must be the first statement in the invoked Guide script for switches to work.
func TestGuideInstallerEntryPoints(t *testing.T) {
	cfg := InstallerConfig{BaseURL: "https://relay.example", CodexModel: "model-x"}
	for _, platform := range []string{"windows", "linux", "macos"} {
		for _, tool := range []string{"codex", "claude"} {
			t.Run(tool+"-"+platform, func(t *testing.T) {
				body, err := cfg.Render(tool, platform, "private-smoke-key")
				require.NoError(t, err)
				var shell, filename string
				var args []string
				if platform == "windows" {
					shell = "powershell.exe"
					if runtime.GOOS != "windows" {
						shell = "pwsh"
					}
					filename = filepath.Join(t.TempDir(), "install.ps1")
					args = []string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", filename, "-Help"}
				} else {
					shell = "bash"
					if runtime.GOOS == "windows" {
						shell = filepath.Join(os.Getenv("ProgramFiles"), "Git", "bin", "bash.exe")
					}
					filename = filepath.Join(t.TempDir(), "install.sh")
					args = []string{filename, "--help"}
				}
				if _, err := exec.LookPath(shell); err != nil {
					t.Skipf("shell unavailable: %s", shell)
				}
				require.NoError(t, os.WriteFile(filename, []byte(body), 0600))
				//nolint:gosec // G702: executes only generated fixture scripts with fixed help flags in the test's private directory.
				out, err := exec.Command(shell, args...).CombinedOutput()
				require.NoError(t, err, "%s", out)
				require.Contains(t, strings.ToLower(string(out)), "launch")
				require.NotContains(t, string(out), "private-smoke-key")
			})
		}
	}
}
