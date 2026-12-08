package service

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const SettingKeyInstallersEnabled = "installers_enabled"
const installerConfigKey = "installer_config"
const InstallerGrantTTL = 10 * time.Minute

// Vendored from token_guide/scripts/{codex-cli,claude-cli}. The private download
// supplies the selected user's credentials and the administrator's gateway settings.
//
//go:embed installerassets/codex.ps1
var installerCodexWindows string

//go:embed installerassets/codex.sh
var installerCodexUnix string

//go:embed installerassets/claude.ps1
var installerClaudeWindows string

//go:embed installerassets/claude-linux.sh
var installerClaudeLinux string

//go:embed installerassets/claude-macos.sh
var installerClaudeMacOS string

type InstallerConfig struct {
	PublicTools []string          `json:"public_tools"`
	Enabled     bool              `json:"enabled"`
	BaseURL     string            `json:"base_url"`
	CodexModel  string            `json:"codex_model"`
	ClaudeModel string            `json:"claude_model"`
	Scripts     map[string]string `json:"scripts"`
}

// Each editable body receives four environment variables. Only the private download
// prepends the selected credential, so the stored templates never need a user's key.
func DefaultInstallerScripts() map[string]string {
	return map[string]string{
		"codex-windows":  installerCodexWindows,
		"codex-linux":    installerCodexUnix,
		"codex-macos":    installerCodexUnix,
		"claude-windows": installerClaudeWindows,
		"claude-linux":   installerClaudeLinux,
		"claude-macos":   installerClaudeMacOS,
	}
}

func (s *SettingService) InstallerConfig(ctx context.Context) (InstallerConfig, error) {
	values, err := s.settingRepo.GetMultiple(ctx, []string{SettingKeyInstallersEnabled, installerConfigKey})
	var cfg InstallerConfig
	if err != nil {
		return cfg, err
	}
	if raw := values[installerConfigKey]; raw != "" {
		if err = json.Unmarshal([]byte(raw), &cfg); err != nil {
			return cfg, err
		}
	}
	cfg.Enabled = values[SettingKeyInstallersEnabled] == "true"
	if !cfg.Enabled {
		cfg.PublicTools = []string{}
	} else if cfg.PublicTools == nil {
		// Older installations used one switch for both clients.
		cfg.PublicTools = []string{"codex", "claude"}
	}
	cfg.Enabled = len(cfg.PublicTools) > 0
	if cfg.Scripts == nil {
		cfg.Scripts = map[string]string{}
	}
	return cfg, nil
}

func (cfg *InstallerConfig) Validate() error {
	if cfg.PublicTools == nil {
		if cfg.Enabled {
			cfg.PublicTools = []string{"codex", "claude"}
		} else {
			cfg.PublicTools = []string{}
		}
	}
	for _, tool := range cfg.PublicTools {
		if tool != "codex" && tool != "claude" {
			return errors.New("unknown public installer client")
		}
	}
	cfg.Enabled = len(cfg.PublicTools) > 0
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if cfg.Enabled || cfg.BaseURL != "" {
		u, err := url.Parse(cfg.BaseURL)
		if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
			return errors.New("enter an HTTP(S) API base URL without credentials, query or fragment")
		}
	}
	defaults := DefaultInstallerScripts()
	for id, body := range cfg.Scripts {
		if _, ok := defaults[id]; !ok || len(body) > 65536 || strings.ContainsRune(body, 0) {
			return errors.New("invalid script template (maximum 64 KiB)")
		}
		if strings.TrimSpace(body) == "" || body == defaults[id] {
			delete(cfg.Scripts, id)
		}
	}
	if len(cfg.CodexModel) > 200 || len(cfg.ClaudeModel) > 200 {
		return errors.New("model name is too long")
	}
	return nil
}

func (s *SettingService) SaveInstallerConfig(ctx context.Context, cfg InstallerConfig) error {
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	err = s.settingRepo.SetMultiple(ctx, map[string]string{installerConfigKey: string(data), SettingKeyInstallersEnabled: strconv.FormatBool(cfg.Enabled)})
	if err == nil && s.onUpdate != nil {
		s.onUpdate()
	}
	return err
}

func (cfg InstallerConfig) Render(tool, platform, key string) (string, error) {
	id := tool + "-" + platform
	body, ok := DefaultInstallerScripts()[id]
	if !ok {
		return "", errors.New("invalid tool or platform")
	}
	if cfg.BaseURL == "" {
		return "", errors.New("configure the API base URL first")
	}
	if override := cfg.Scripts[id]; override != "" {
		body = override
	}
	base := strings.TrimSuffix(cfg.BaseURL, "/v1")
	model := cfg.ClaudeModel
	if tool == "codex" {
		base += "/v1"
		model = cfg.CodexModel
	}
	vars := [][2]string{{"INSTALL_TOOL", tool}, {"INSTALL_BASE_URL", base}, {"INSTALL_MODEL", model}, {"INSTALL_API_KEY", key}}
	var b strings.Builder
	if platform == "windows" {
		_, _ = b.WriteString("\ufeff#Requires -Version 5.1\nparam([switch]$NoLaunch, [switch]$Help)\n$installerOptions = $PSBoundParameters\n$ErrorActionPreference = 'Stop'\n& {\n")
		// PowerShell environment changes outlive script scope. Restore them even on failure.
		for _, v := range vars {
			fmt.Fprintf(&b, "$previous%s = $env:%s\n", v[0], v[0])
		}
		_, _ = b.WriteString("try {\n")
		for _, v := range vars {
			fmt.Fprintf(&b, "$env:%s = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('%s'))\n", v[0], base64.StdEncoding.EncodeToString([]byte(v[1])))
		}
		_, _ = b.WriteString("& {\n")
		_, _ = b.WriteString(body)
		_, _ = b.WriteString("\n} @installerOptions\n")
		_, _ = b.WriteString("\n} finally {\n")
		for _, v := range vars {
			fmt.Fprintf(&b, "$env:%s = $previous%s\n", v[0], v[0])
		}
		_, _ = b.WriteString("}\n}\n")
	} else {
		_, _ = b.WriteString("#!/usr/bin/env bash\nset -eu\numask 077\n")
		for _, v := range vars {
			fmt.Fprintf(&b, "export %s='%s'\n", v[0], strings.ReplaceAll(v[1], "'", "'\\''"))
		}
		_, _ = b.WriteString(strings.ReplaceAll(body, "\r\n", "\n"))
		_ = b.WriteByte('\n')
	}
	return b.String(), nil
}
