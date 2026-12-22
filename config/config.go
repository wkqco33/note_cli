package config

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Mode         string    `yaml:"mode,omitempty"`
	Host         string    `yaml:"host"`
	Port         int       `yaml:"port"`
	AccessToken  string    `yaml:"access_token,omitempty"`
	RefreshToken string    `yaml:"refresh_token,omitempty"`
	AutoLogin    bool      `yaml:"auto_login,omitempty"`
	Username     string    `yaml:"username,omitempty"`
	Password     string    `yaml:"password,omitempty"`
	LLM          LLMConfig `yaml:"llm,omitempty"`
}

// LLMConfig LLM 제공자 연결 설정.
type LLMConfig struct {
	Provider       string `yaml:"provider,omitempty"`
	Model          string `yaml:"model,omitempty"`
	BaseURL        string `yaml:"base_url,omitempty"`
	APIKey         string `yaml:"api_key,omitempty"`
	EmbeddingModel string `yaml:"embedding_model,omitempty"`
	TimeoutSeconds int    `yaml:"timeout_seconds,omitempty"`
}

func getConfigPath() (string, error) {
	dir, err := configBaseDir()
	if err != nil {
		return "", err
	}
	// 기본은 ~/.config 이고, XDG_CONFIG_HOME이 설정되면 그 하위를 사용한다.
	configDir := filepath.Join(dir, appDirName)
	if err := os.MkdirAll(configDir, 0755); err != nil {
		return "", err
	}

	return filepath.Join(configDir, "config.yaml"), nil
}

// appDirName 사용자 설정/데이터 디렉토리 하위의 애플리케이션 이름
const appDirName = "note_cli"

// configBaseDir XDG_CONFIG_HOME을 우선 사용하고, 없으면 ~/.config로 폴백한다.
func configBaseDir() (string, error) {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return xdg, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(home, ".config"), nil
}

// dataBaseDir XDG_DATA_HOME을 우선 사용하고, 없으면 ~/.local/share로 폴백한다.
func dataBaseDir() (string, error) {
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return xdg, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(home, ".local", "share"), nil
}

// Path 설정 파일 경로 반환 (~/.config/note_cli/config.yaml)
func Path() (string, error) {
	return getConfigPath()
}

// Load 설정 파일을 ~/.config/note_cli/config.yaml에서 읽는다.
func Load() (*Config, error) {
	path, err := getConfigPath()
	if err != nil {
		return nil, err
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// 파일이 없으면 기본 설정값으로 생성
			defaultCfg := &Config{
				Mode: "local",
				Host: "127.0.0.1",
				Port: 8880,
				LLM:  defaultLLMConfig(),
			}
			if saveErr := Save(defaultCfg); saveErr != nil {
				return nil, saveErr
			}
			return defaultCfg, nil
		}
		return nil, err
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}

	decodeSecretFields(&cfg)

	// 기존 설정에 Host/Port가 없는 경우 기본값 채우기 (선택적)
	if cfg.Host == "" {
		cfg.Host = "127.0.0.1"
	}
	if cfg.Mode == "" {
		// mode가 없던 기존 설정은 원격 API 설정으로 간주해 호환성을 유지한다.
		cfg.Mode = "remote"
	}
	if cfg.Mode != "local" && cfg.Mode != "remote" {
		return nil, fmt.Errorf("mode는 local 또는 remote여야 합니다: %s", cfg.Mode)
	}
	if cfg.Port == 0 {
		cfg.Port = 8880
	}
	applyLLMDefaults(&cfg.LLM)

	return &cfg, nil
}

func defaultLLMConfig() LLMConfig {
	return LLMConfig{
		Provider:       "ollama",
		Model:          "deepseek-v4.1-flash:1214-cloud",
		BaseURL:        "http://127.0.0.1:11434/v1",
		EmbeddingModel: "nomic-embed-text",
		TimeoutSeconds: 120,
	}
}

func applyLLMDefaults(cfg *LLMConfig) {
	defaults := defaultLLMConfig()
	if cfg.Provider == "" {
		cfg.Provider = defaults.Provider
	}
	if cfg.Model == "" {
		cfg.Model = defaults.Model
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = defaults.BaseURL
	}
	if cfg.EmbeddingModel == "" {
		cfg.EmbeddingModel = defaults.EmbeddingModel
	}
	if cfg.TimeoutSeconds == 0 {
		cfg.TimeoutSeconds = defaults.TimeoutSeconds
	}
}

// DatabasePath 로컬 모드에서 사용하는 SQLite 데이터베이스 경로를 반환한다.
// XDG_DATA_HOME이 설정되면 그 하위를, 아니면 ~/.local/share/note_cli을 사용한다.
func DatabasePath() (string, error) {
	base, err := dataBaseDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, appDirName)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return filepath.Join(dir, "notes.db"), nil
}

// Save 설정을 ~/.config/note_cli/config.yaml에 저장한다.
// 토큰과 비밀번호는 평문 대신 암호화된 형태로 기록한다.
func Save(cfg *Config) error {
	path, err := getConfigPath()
	if err != nil {
		return err
	}

	toSave := *cfg
	if err := encodeSecretFields(&toSave); err != nil {
		return err
	}

	data, err := yaml.Marshal(&toSave)
	if err != nil {
		return err
	}

	return os.WriteFile(path, data, 0600)
}

// secretFields 암호화 대상 필드 목록 (액세스/리프레시 토큰, 자동 로그인 비밀번호)
func secretFields(cfg *Config) map[string]*string {
	return map[string]*string{
		"access_token":  &cfg.AccessToken,
		"refresh_token": &cfg.RefreshToken,
		"password":      &cfg.Password,
		"llm.api_key":   &cfg.LLM.APIKey,
	}
}

func encodeSecretFields(cfg *Config) error {
	for name, value := range secretFields(cfg) {
		encrypted, err := encodeSecret(*value)
		if err != nil {
			return fmt.Errorf("%s 값을 암호화하지 못했습니다: %w", name, err)
		}
		*value = encrypted
	}

	return nil
}

// decodeSecretFields 저장된 비밀값을 복호화한다. 복호화 불가능한 필드는 초기화한다.
func decodeSecretFields(cfg *Config) {
	cleared := false
	for _, value := range secretFields(cfg) {
		plain, err := decodeSecret(*value)
		if err != nil {
			*value = ""
			cleared = true
			continue
		}
		*value = plain
	}

	if cleared {
		_, _ = fmt.Fprintln(os.Stderr, "경고: 저장된 인증 정보를 복호화하지 못해 초기화했습니다. 'login' 명령으로 다시 로그인하세요.")
	}
}
