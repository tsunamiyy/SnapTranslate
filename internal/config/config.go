package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// Config holds user preferences persisted to disk.
type Config struct {
	ShortcutCapture    string `json:"shortcutCapture"`
	ShortcutTranslate  string `json:"shortcutTranslate"`
	ShortcutCapturePin string `json:"shortcutCapturePin"`
	ShortcutPin        string `json:"shortcutPin"`

	SourceLang string `json:"sourceLang"` // "auto", "en", "zh-CN", "ja", "ko", ...
	TargetLang string `json:"targetLang"` // "smart", "zh-CN", "en", "ja", "ko", ...

	// OCREngine 可选："ppocrv6"（纯 Go 直调 ONNX + PP-OCRv6）、"windows"（系统离线 OCR）、"rapidocr"、"vision"（AI 视觉大模型）
	OCREngine     string `json:"ocrEngine"`
	PPOCRv6Dir    string `json:"ppocrv6Dir"`    // PP-OCRv6 ONNX 引擎目录（留空则自动探测）
	RapidOCRDir   string `json:"rapidOcrDir"`   // RapidOCR-json.exe 所在目录（留空则自动探测）
	RapidOCRModel string `json:"rapidOcrModel"` // RapidOCR 模型语种预设："ch-v4" / "en" / "cht" / "ja" / "ko" / "ru" / "ch-v3"

	// Independent Vision LLM configuration (used when OCREngine == "vision").
	VisionBaseURL         string `json:"visionBaseUrl"`
	VisionAPIKey          string `json:"visionApiKey"`
	VisionModel           string `json:"visionModel"`
	VisionDirectTranslate bool   `json:"visionDirectTranslate"`

	// Engine is "bing" (default), "youdao", "google", "mymemory", or "llm".
	Engine string `json:"engine"`

	// Optional OpenAI-compatible LLM configuration.
	LLMBaseURL      string `json:"llmBaseUrl"`
	LLMAPIKey       string `json:"llmApiKey"`
	LLMModel        string `json:"llmModel"`
	LLMSystemPrompt string `json:"llmSystemPrompt"`

	// In-place overlay display preferences.
	MergeParagraphs     bool   `json:"mergeParagraphs"`
	SaveDir             string `json:"saveDir"`
	AutoCopyResult      bool   `json:"autoCopyResult"`
	AutoStart           bool   `json:"autoStart"`
	OnboardingCompleted bool   `json:"onboardingCompleted"`
}

// DefaultConfig returns sensible zero-configuration defaults.
func DefaultConfig() Config {
	home, _ := os.UserHomeDir()
	saveDir := filepath.Join(home, "Pictures", "SnapTranslate")
	return Config{
		ShortcutCapture:    "Alt+A",
		ShortcutTranslate:  "Alt+T",
		ShortcutCapturePin: "Alt+S",
		ShortcutPin:        "Alt+P",
		SourceLang:            "auto",
		TargetLang:            "smart",
		OCREngine:             "ppocrv6",
		PPOCRv6Dir:            "",
		RapidOCRDir:           "",
		RapidOCRModel:         "ch-v4",
		VisionBaseURL:         "https://open.bigmodel.cn/api/paas/v4",
		VisionAPIKey:          "",
		VisionModel:           "glm-4v-flash",
		VisionDirectTranslate: false,
		Engine:                "bing",
		LLMBaseURL:        "https://api.openai.com/v1",
		LLMAPIKey:         "",
		LLMModel:          "gpt-4o-mini",
		LLMSystemPrompt:   "You are a professional translator. Translate accurately and naturally while preserving technical terms, formatting, and tone. Output ONLY the translation.",
		MergeParagraphs:   true,
		SaveDir:           saveDir,
		AutoCopyResult:    false,
	}
}

// Store manages thread-safe loading and saving of Config.
type Store struct {
	mu   sync.RWMutex
	path string
	cfg  Config
}

// NewStore loads existing config or creates defaults in the user config directory.
func NewStore() *Store {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		base = "."
	}
	dir := filepath.Join(base, "SnapTranslate")
	_ = os.MkdirAll(dir, 0o755)
	path := filepath.Join(dir, "config.json")

	s := &Store{
		path: path,
		cfg:  DefaultConfig(),
	}
	if data, err := os.ReadFile(path); err == nil {
		var loaded Config
		if json.Unmarshal(data, &loaded) == nil {
			s.cfg = mergeDefaults(loaded)
		}
	}
	return s
}

func mergeDefaults(c Config) Config {
	d := DefaultConfig()
	if c.ShortcutCapture == "" {
		c.ShortcutCapture = d.ShortcutCapture
	}
	if c.ShortcutTranslate == "" {
		c.ShortcutTranslate = d.ShortcutTranslate
	}
	if c.ShortcutCapturePin == "" {
		c.ShortcutCapturePin = d.ShortcutCapturePin
	}
	if c.ShortcutPin == "" {
		c.ShortcutPin = d.ShortcutPin
	}
	if c.SourceLang == "" {
		c.SourceLang = d.SourceLang
	}
	if c.TargetLang == "" {
		c.TargetLang = d.TargetLang
	}
	if c.OCREngine != "ppocrv6" && c.OCREngine != "windows" && c.OCREngine != "rapidocr" && c.OCREngine != "vision" {
		c.OCREngine = d.OCREngine
	}
	if c.RapidOCRModel == "" {
		c.RapidOCRModel = d.RapidOCRModel
	}
	if c.VisionBaseURL == "" {
		c.VisionBaseURL = d.VisionBaseURL
	}
	if c.VisionModel == "" {
		c.VisionModel = d.VisionModel
	}
	if c.Engine == "free" {
		c.Engine = "bing"
	}
	switch c.Engine {
	case "bing", "youdao", "google", "mymemory", "llm":
	default:
		c.Engine = d.Engine
	}
	if c.LLMBaseURL == "" {
		c.LLMBaseURL = d.LLMBaseURL
	}
	if c.LLMModel == "" {
		c.LLMModel = d.LLMModel
	}
	if c.LLMSystemPrompt == "" {
		c.LLMSystemPrompt = d.LLMSystemPrompt
	}
	if c.SaveDir == "" {
		c.SaveDir = d.SaveDir
	}
	return c
}

// Get returns a copy of the current configuration.
func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

// Path returns the config file path on disk.
func (s *Store) Path() string {
	return s.path
}

// Save updates and persists the configuration to disk.
func (s *Store) Save(cfg Config) (Config, error) {
	cfg = mergeDefaults(cfg)
	s.mu.Lock()
	s.cfg = cfg
	s.mu.Unlock()

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return cfg, err
	}
	if err := os.WriteFile(s.path, data, 0o600); err != nil {
		return cfg, err
	}
	return cfg, nil
}
