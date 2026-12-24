package translate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"snap-translate/internal/config"
)

// BatchResult represents a translation output for one or more text blocks.
type BatchResult struct {
	DetectedLang string   `json:"detectedLang"`
	TargetLang   string   `json:"targetLang"`
	Provider     string   `json:"provider"`
	Items        []string `json:"items"`
	FullText     string   `json:"fullText"`
}

// Service handles free multi-provider translation with optional OpenAI-compatible LLM fallback.
type Service struct {
	client *http.Client
}

func NewService() *Service {
	return &Service{
		client: &http.Client{Timeout: 25 * time.Second},
	}
}

// ResolveTargetLang resolves "smart" target language by inspecting the source text.
func ResolveTargetLang(text, targetLang string) string {
	if targetLang != "" && targetLang != "smart" {
		return targetLang
	}
	var cjk, total int
	for _, r := range text {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsDigit(r) {
			continue
		}
		total++
		if unicode.In(r, unicode.Han) {
			cjk++
		}
	}
	if total > 0 && float64(cjk)/float64(total) >= 0.25 {
		return "en"
	}
	return "zh-CN"
}

// TranslateBlocks translates a list of OCR blocks while preserving strict 1:1 index mapping
// for in-place overlay rendering.
func (s *Service) TranslateBlocks(ctx context.Context, blocks []string, sourceLang, targetLang string, cfg config.Config, engineOverride string) (*BatchResult, error) {
	if len(blocks) == 0 {
		return &BatchResult{TargetLang: targetLang, Provider: "none", Items: []string{}}, nil
	}
	joined := strings.Join(blocks, "\n")
	resolvedTarget := ResolveTargetLang(joined, targetLang)
	if sourceLang == "" {
		sourceLang = "auto"
	}

	engine := strings.ToLower(strings.TrimSpace(cfg.Engine))
	if engine == "" || engine == "free" {
		engine = "bing"
	}
	override := strings.ToLower(strings.TrimSpace(engineOverride))
	if override == "free" {
		override = "bing"
	}
	if override != "" {
		engine = override
	}
	explicit := override != ""

	if engine == "llm" {
		if strings.TrimSpace(cfg.LLMAPIKey) == "" && !isLocalEndpoint(cfg.LLMBaseURL) {
			return nil, errors.New("未配置大模型 API Key，请先在设置中填写或切换回免费翻译")
		}
		res, err := s.translateWithLLM(ctx, blocks, sourceLang, resolvedTarget, cfg)
		if err == nil {
			return res, nil
		}
		if explicit {
			return nil, err
		}
		engine = "bing"
	}

	// Build ordered free-engine chain starting with the user's preferred free provider.
	order := buildFreeOrder(engine)
	var lastErr error
	for i, name := range order {
		res, err := s.runFreeProvider(ctx, name, blocks, sourceLang, resolvedTarget)
		if err == nil {
			return res, nil
		}
		lastErr = err
		// If the user explicitly clicked a specific provider (e.g. Google) in the studio,
		// surface its error rather than silently switching to another provider.
		if explicit && i == 0 {
			return nil, fmt.Errorf("%s暂不可用: %w", providerLabel(name), err)
		}
	}

	if lastErr != nil {
		return nil, fmt.Errorf("免费翻译接口均暂时不可达（%v），请检查网络或切换引擎", lastErr)
	}
	return nil, errors.New("免费翻译接口均暂时不可达，请检查网络或配置大模型 API")
}

func buildFreeOrder(primary string) []string {
	defaults := []string{"bing", "youdao", "mymemory", "google"}
	out := make([]string, 0, len(defaults))
	switch primary {
	case "bing", "youdao", "google", "mymemory":
		out = append(out, primary)
	}
	for _, p := range defaults {
		if len(out) == 0 || out[0] != p {
			out = append(out, p)
		}
	}
	return out
}

func providerLabel(name string) string {
	switch name {
	case "bing":
		return "Bing 免费翻译"
	case "youdao":
		return "有道免费翻译"
	case "google":
		return "Google 免费翻译"
	case "mymemory":
		return "MyMemory 免费翻译"
	default:
		return name
	}
}

func (s *Service) runFreeProvider(ctx context.Context, name string, blocks []string, sourceLang, targetLang string) (*BatchResult, error) {
	pCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	switch name {
	case "bing":
		return s.translateBatchBing(pCtx, blocks, sourceLang, targetLang)
	case "youdao":
		return s.translateBatchYoudao(pCtx, blocks, sourceLang, targetLang)
	case "google":
		return s.translateBatchGoogle(pCtx, blocks, sourceLang, targetLang)
	case "mymemory":
		return s.translateBatchMyMemory(pCtx, blocks, sourceLang, targetLang)
	default:
		return s.translateBatchBing(pCtx, blocks, sourceLang, targetLang)
	}
}

// TestLLM verifies connectivity with the user's configured OpenAI-compatible API.
func (s *Service) TestLLM(ctx context.Context, cfg config.Config) (string, error) {
	if strings.TrimSpace(cfg.LLMBaseURL) == "" {
		return "", errors.New("请填写 Base URL")
	}
	if strings.TrimSpace(cfg.LLMAPIKey) == "" && !isLocalEndpoint(cfg.LLMBaseURL) {
		return "", errors.New("请填写 API Key")
	}
	res, err := s.translateWithLLM(ctx, []string{"Hello, SnapTranslate!"}, "en", "zh-CN", cfg)
	if err != nil {
		return "", err
	}
	return res.FullText, nil
}

func isLocalEndpoint(raw string) bool {
	l := strings.ToLower(raw)
	return strings.Contains(l, "localhost") || strings.Contains(l, "127.0.0.1")
}

// --- Microsoft Bing / Edge Free Translate (Primary, China-accessible) ---

func mapBingLang(code string) string {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "", "auto":
		return ""
	case "zh-cn", "zh", "zh-hans":
		return "zh-Hans"
	case "zh-tw", "zh-hant":
		return "zh-Hant"
	default:
		return code
	}
}

func (s *Service) translateBatchBing(ctx context.Context, blocks []string, sourceLang, targetLang string) (*BatchResult, error) {
	bingFrom := mapBingLang(sourceLang)
	bingTo := mapBingLang(targetLang)
	if bingTo == "" {
		bingTo = "zh-Hans"
	}

	// Chunk requests so each payload stays safely under 3500 characters.
	out := make([]string, len(blocks))
	var detected string

	for start := 0; start < len(blocks); {
		end := start
		charCount := 0
		for end < len(blocks) {
			n := len(blocks[end])
			if end > start && (charCount+n > 3500 || end-start >= 25) {
				break
			}
			charCount += n
			end++
		}

		items, det, err := s.bingChunk(ctx, blocks[start:end], bingFrom, bingTo)
		if err != nil {
			return nil, err
		}
		for i, tr := range items {
			out[start+i] = tr
		}
		if detected == "" && det != "" {
			detected = det
		}
		start = end
	}

	return &BatchResult{
		DetectedLang: detected,
		TargetLang:   targetLang,
		Provider:     "Bing 免费翻译",
		Items:        out,
		FullText:     strings.Join(out, "\n"),
	}, nil
}

func (s *Service) bingChunk(ctx context.Context, texts []string, bingFrom, bingTo string) ([]string, string, error) {
	q := url.Values{}
	if bingFrom != "" {
		q.Set("from", bingFrom)
	}
	q.Set("to", bingTo)
	q.Set("isEnterpriseClient", "false")
	endpoint := "https://edge.microsoft.com/translate/translatetext?" + q.Encode()

	rawBody, err := json.Marshal(texts)
	if err != nil {
		return nil, "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0")

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("bing translate HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed []struct {
		DetectedLanguage struct {
			Language string `json:"language"`
		} `json:"detectedLanguage"`
		Translations []struct {
			Text string `json:"text"`
		} `json:"translations"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, "", fmt.Errorf("decode bing response: %w", err)
	}
	if len(parsed) != len(texts) {
		return nil, "", fmt.Errorf("bing response length mismatch: got %d, want %d", len(parsed), len(texts))
	}

	out := make([]string, len(texts))
	var detected string
	for i, item := range parsed {
		if detected == "" && item.DetectedLanguage.Language != "" {
			detected = item.DetectedLanguage.Language
		}
		if len(item.Translations) > 0 {
			out[i] = strings.TrimSpace(item.Translations[0].Text)
		} else {
			out[i] = texts[i]
		}
	}
	return out, detected, nil
}

// --- NetEase Youdao Free Translate (Fast, China-accessible, zero-key) ---

var (
	reYoudaoUL = regexp.MustCompile(`(?s)<ul id="translateResult">(.*?)</ul>`)
	reYoudaoLI = regexp.MustCompile(`(?s)<li>(.*?)</li>`)
)

func mapYoudaoType(sourceLang, targetLang string) string {
	tl := strings.ToLower(strings.TrimSpace(targetLang))
	sl := strings.ToLower(strings.TrimSpace(sourceLang))
	switch tl {
	case "en":
		return "ZH_CN2EN"
	case "ja":
		return "ZH_CN2JA"
	case "ko":
		return "ZH_CN2KR"
	case "fr":
		return "ZH_CN2FR"
	case "ru":
		return "ZH_CN2RU"
	case "es":
		return "ZH_CN2SP"
	case "zh-cn", "zh", "zh-hans":
		switch sl {
		case "en":
			return "EN2ZH_CN"
		case "ja":
			return "JA2ZH_CN"
		case "ko":
			return "KR2ZH_CN"
		case "fr":
			return "FR2ZH_CN"
		case "ru":
			return "RU2ZH_CN"
		case "es":
			return "SP2ZH_CN"
		default:
			return "AUTO"
		}
	default:
		return "AUTO"
	}
}

func (s *Service) translateBatchYoudao(ctx context.Context, blocks []string, sourceLang, targetLang string) (*BatchResult, error) {
	ydType := mapYoudaoType(sourceLang, targetLang)

	// Flatten newlines inside single blocks for safe 1:1 batch mapping when possible.
	canBatch := len(blocks) > 1
	sanitized := make([]string, len(blocks))
	totalChars := 0
	for i, b := range blocks {
		if strings.Contains(b, "\n") {
			canBatch = false
		}
		sanitized[i] = strings.TrimSpace(b)
		totalChars += len(sanitized[i])
	}

	if canBatch && totalChars < 2400 {
		if tr, err := s.youdaoSingle(ctx, strings.Join(sanitized, "\n"), ydType); err == nil {
			parts := strings.Split(tr, "\n")
			if len(parts) == len(blocks) {
				for i := range parts {
					parts[i] = strings.TrimSpace(parts[i])
				}
				return &BatchResult{
					DetectedLang: sourceLang,
					TargetLang:   targetLang,
					Provider:     "有道免费翻译",
					Items:        parts,
					FullText:     strings.Join(parts, "\n"),
				}, nil
			}
		}
	}

	out := make([]string, len(blocks))
	var firstErr error
	var mu sync.Mutex
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup

	for i, text := range blocks {
		wg.Add(1)
		go func(idx int, t string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			tr, err := s.youdaoSingle(ctx, t, ydType)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				out[idx] = t
				return
			}
			out[idx] = tr
		}(i, text)
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	return &BatchResult{
		DetectedLang: sourceLang,
		TargetLang:   targetLang,
		Provider:     "有道免费翻译",
		Items:        out,
		FullText:     strings.Join(out, "\n"),
	}, nil
}

func (s *Service) youdaoSingle(ctx context.Context, text, ydType string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return "", nil
	}
	form := url.Values{}
	form.Set("inputtext", text)
	form.Set("type", ydType)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://m.youdao.com/translate", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=UTF-8")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Referer", "https://m.youdao.com/translate")

	resp, err := s.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("youdao HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	ulMatch := reYoudaoUL.FindSubmatch(body)
	if len(ulMatch) < 2 {
		return "", errors.New("未解析到有道翻译结果")
	}
	liMatches := reYoudaoLI.FindAllSubmatch(ulMatch[1], -1)
	if len(liMatches) == 0 {
		return "", errors.New("有道返回空译文")
	}
	var lines []string
	for _, m := range liMatches {
		t := strings.TrimSpace(html.UnescapeString(string(m[1])))
		if t != "" {
			lines = append(lines, t)
		}
	}
	if len(lines) == 0 {
		return "", errors.New("有道返回空译文")
	}
	return strings.Join(lines, "\n"), nil
}

// --- Google Free Translate ---

const batchDelimiter = "\n<<<SNAP_SEG_9481>>>\n"

func (s *Service) translateBatchGoogle(ctx context.Context, blocks []string, sourceLang, targetLang string) (*BatchResult, error) {
	if len(blocks) == 1 {
		tr, det, err := s.googleSingle(ctx, blocks[0], sourceLang, targetLang)
		if err != nil {
			return nil, err
		}
		return &BatchResult{
			DetectedLang: det,
			TargetLang:   targetLang,
			Provider:     "Google 免费翻译",
			Items:        []string{tr},
			FullText:     tr,
		}, nil
	}

	// Try a single batched call first if payload is reasonably sized.
	combined := strings.Join(blocks, batchDelimiter)
	if len(combined) < 3500 {
		if tr, det, err := s.googleSingle(ctx, combined, sourceLang, targetLang); err == nil {
			parts := splitFlexDelimiter(tr)
			if len(parts) == len(blocks) {
				for i := range parts {
					parts[i] = strings.TrimSpace(parts[i])
				}
				return &BatchResult{
					DetectedLang: det,
					TargetLang:   targetLang,
					Provider:     "Google 免费翻译",
					Items:        parts,
					FullText:     strings.Join(parts, "\n"),
				}, nil
			}
		}
	}

	// Fallback: bounded parallel per-block requests to guarantee strict 1:1 alignment.
	out := make([]string, len(blocks))
	var detLang string
	var firstErr error
	var mu sync.Mutex
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup

	for i, text := range blocks {
		wg.Add(1)
		go func(idx int, t string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			tr, det, err := s.googleSingle(ctx, t, sourceLang, targetLang)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				out[idx] = t
				return
			}
			out[idx] = tr
			if detLang == "" && det != "" {
				detLang = det
			}
		}(i, text)
	}
	wg.Wait()
	if firstErr != nil && detLang == "" {
		return nil, firstErr
	}
	return &BatchResult{
		DetectedLang: detLang,
		TargetLang:   targetLang,
		Provider:     "Google 免费翻译",
		Items:        out,
		FullText:     strings.Join(out, "\n"),
	}, nil
}

func splitFlexDelimiter(text string) []string {
	// Google sometimes inserts spaces around <<< >>> markers.
	normalized := text
	for _, variant := range []string{
		"<<<SNAP_SEG_9481>>>",
		"<<< SNAP_SEG_9481 >>>",
		"<<<SNAP _ SEG _ 9481>>>",
		"<<< SNAP _ SEG _ 9481 >>>",
	} {
		normalized = strings.ReplaceAll(normalized, variant, "<<<SNAP_SEG_9481>>>")
	}
	return strings.Split(normalized, "<<<SNAP_SEG_9481>>>")
}

func (s *Service) googleSingle(ctx context.Context, text, sourceLang, targetLang string) (string, string, error) {
	if strings.TrimSpace(text) == "" {
		return "", sourceLang, nil
	}
	sl := sourceLang
	if sl == "" {
		sl = "auto"
	}
	endpoint := "https://translate.googleapis.com/translate_a/single"
	form := url.Values{}
	form.Set("client", "gtx")
	form.Set("sl", sl)
	form.Set("tl", targetLang)
	form.Set("dt", "t")
	form.Set("q", text)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=UTF-8")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")

	resp, err := s.client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("google translate HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", "", err
	}

	var parsed []any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", "", err
	}
	if len(parsed) == 0 {
		return "", "", errors.New("empty google response")
	}

	var sb strings.Builder
	if segs, ok := parsed[0].([]any); ok {
		for _, seg := range segs {
			if pair, ok := seg.([]any); ok && len(pair) > 0 {
				if piece, ok := pair[0].(string); ok {
					sb.WriteString(piece)
				}
			}
		}
	}
	detected := sl
	if len(parsed) > 2 {
		if d, ok := parsed[2].(string); ok && d != "" {
			detected = d
		}
	}
	return strings.TrimSpace(sb.String()), detected, nil
}

// --- MyMemory Free Translate (Fallback) ---

func (s *Service) translateBatchMyMemory(ctx context.Context, blocks []string, sourceLang, targetLang string) (*BatchResult, error) {
	sl := sourceLang
	if sl == "" || sl == "auto" {
		if targetLang == "en" {
			sl = "zh-CN"
		} else {
			sl = "en"
		}
	}
	out := make([]string, len(blocks))
	for i, text := range blocks {
		tr, err := s.myMemorySingle(ctx, text, sl, targetLang)
		if err != nil {
			return nil, err
		}
		out[i] = tr
	}
	return &BatchResult{
		DetectedLang: sl,
		TargetLang:   targetLang,
		Provider:     "MyMemory 免费翻译",
		Items:        out,
		FullText:     strings.Join(out, "\n"),
	}, nil
}

func (s *Service) myMemorySingle(ctx context.Context, text, sl, tl string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return "", nil
	}
	u := fmt.Sprintf("https://api.mymemory.translated.net/get?q=%s&langpair=%s|%s",
		url.QueryEscape(text), url.QueryEscape(sl), url.QueryEscape(tl))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("mymemory HTTP %d", resp.StatusCode)
	}
	var payload struct {
		ResponseData struct {
			TranslatedText string `json:"translatedText"`
		} `json:"responseData"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", err
	}
	return strings.TrimSpace(payload.ResponseData.TranslatedText), nil
}

// --- OpenAI-compatible LLM Translate ---

func (s *Service) translateWithLLM(ctx context.Context, blocks []string, sourceLang, targetLang string, cfg config.Config) (*BatchResult, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.LLMBaseURL), "/")
	endpoint := base + "/chat/completions"
	if strings.HasSuffix(base, "/chat/completions") {
		endpoint = base
	}
	model := strings.TrimSpace(cfg.LLMModel)
	if model == "" {
		model = "gpt-4o-mini"
	}

	targetName := langDisplayName(targetLang)
	sysPrompt := strings.TrimSpace(cfg.LLMSystemPrompt)
	if sysPrompt == "" {
		sysPrompt = "You are a professional translator. Translate accurately and naturally."
	}

	var userPrompt string
	single := len(blocks) == 1
	if single {
		userPrompt = fmt.Sprintf("Translate the following text into %s. Return ONLY the translated text without explanations:\n\n%s", targetName, blocks[0])
	} else {
		itemsJSON, _ := json.Marshal(blocks)
		userPrompt = fmt.Sprintf(
			"Translate every string in the JSON array below into %s. Return ONLY a valid JSON string array with the exact same number of elements (%d), keeping the same order, with no markdown code fences or extra commentary:\n%s",
			targetName, len(blocks), string(itemsJSON),
		)
	}

	reqBody := map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "system", "content": sysPrompt},
			{"role": "user", "content": userPrompt},
		},
		"temperature": 0.2,
	}
	rawReq, _ := json.Marshal(reqBody)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawReq))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(cfg.LLMAPIKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(cfg.LLMAPIKey))
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求大模型失败: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("大模型 API 返回 %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	var chatResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBytes, &chatResp); err != nil {
		return nil, fmt.Errorf("解析大模型响应失败: %w", err)
	}
	if len(chatResp.Choices) == 0 {
		return nil, errors.New("大模型返回空结果")
	}

	content := strings.TrimSpace(chatResp.Choices[0].Message.Content)
	if single {
		return &BatchResult{
			DetectedLang: sourceLang,
			TargetLang:   targetLang,
			Provider:     "大模型 (" + model + ")",
			Items:        []string{content},
			FullText:     content,
		}, nil
	}

	cleaned := stripCodeFence(content)
	var translated []string
	if err := json.Unmarshal([]byte(cleaned), &translated); err == nil && len(translated) == len(blocks) {
		return &BatchResult{
			DetectedLang: sourceLang,
			TargetLang:   targetLang,
			Provider:     "大模型 (" + model + ")",
			Items:        translated,
			FullText:     strings.Join(translated, "\n"),
		}, nil
	}

	// Fallback split by lines if the model did not return strict JSON array.
	lines := strings.Split(cleaned, "\n")
	out := make([]string, len(blocks))
	for i := range blocks {
		if i < len(lines) {
			out[i] = strings.TrimSpace(lines[i])
		} else {
			out[i] = content
		}
	}
	return &BatchResult{
		DetectedLang: sourceLang,
		TargetLang:   targetLang,
		Provider:     "大模型 (" + model + ")",
		Items:        out,
		FullText:     strings.Join(out, "\n"),
	}, nil
}

// VisionResult holds both OCR text and translation returned directly by a multimodal LLM.
type VisionResult struct {
	SourceText     string
	TranslatedText string
	TargetLang     string
	Provider       string
	Model          string
}

func resolveVisionCredentials(cfg config.Config) (endpoint, apiKey, model string, err error) {
	base := strings.TrimSpace(cfg.VisionBaseURL)
	key := strings.TrimSpace(cfg.VisionAPIKey)
	mdl := strings.TrimSpace(cfg.VisionModel)

	// Graceful fallback to general LLM credentials if user left Vision fields blank.
	if key == "" && !isLocalEndpoint(base) && strings.TrimSpace(cfg.LLMAPIKey) != "" {
		if base == "" {
			base = strings.TrimSpace(cfg.LLMBaseURL)
		}
		key = strings.TrimSpace(cfg.LLMAPIKey)
		if mdl == "" {
			mdl = strings.TrimSpace(cfg.LLMModel)
		}
	}

	if base == "" {
		return "", "", "", errors.New("未配置视觉大模型 Base URL")
	}
	if key == "" && !isLocalEndpoint(base) {
		return "", "", "", errors.New("使用 AI 视觉模型需先填写视觉模型 API Key")
	}
	if mdl == "" {
		mdl = "glm-4v-flash"
	}
	base = strings.TrimRight(base, "/")
	endpoint = base + "/chat/completions"
	if strings.HasSuffix(base, "/chat/completions") {
		endpoint = base
	}
	return endpoint, key, mdl, nil
}

// ExtractTextWithVision uses the configured multimodal LLM strictly for high-accuracy OCR
// transcription so the extracted text can then be translated by the user's chosen translator.
func (s *Service) ExtractTextWithVision(ctx context.Context, imageDataURL string, cfg config.Config) (text string, model string, err error) {
	endpoint, apiKey, mdl, err := resolveVisionCredentials(cfg)
	if err != nil {
		return "", "", err
	}

	prompt := "Accurately transcribe ALL visible text in this screenshot verbatim. Preserve exact line breaks, code identifiers, CLI commands, punctuation, and layout order. Output ONLY the raw transcribed text with no explanations or markdown fences."
	content, err := s.callVisionChat(ctx, endpoint, apiKey, mdl, prompt, imageDataURL)
	if err != nil {
		return "", "", err
	}
	return strings.TrimSpace(stripCodeFence(content)), mdl, nil
}

// TestVisionConnection verifies connectivity with the user's configured Vision LLM endpoint.
func (s *Service) TestVisionConnection(ctx context.Context, cfg config.Config) (string, error) {
	endpoint, apiKey, mdl, err := resolveVisionCredentials(cfg)
	if err != nil {
		return "", err
	}
	// Lightweight text probe on the vision endpoint to verify auth & model availability fast.
	reqBody := map[string]any{
		"model": mdl,
		"messages": []map[string]string{
			{"role": "user", "content": "Reply with OK only."},
		},
		"max_tokens":  12,
		"temperature": 0,
	}
	rawReq, _ := json.Marshal(reqBody)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawReq))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("连接视觉模型失败: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("视觉模型 API 返回 %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return mdl + " 连接正常", nil
}

// TranslateImageWithVision sends a PNG image directly to an OpenAI-compatible vision model
// (e.g. GLM-4V-Flash, Qwen2.5-VL, GPT-4o-mini) for one-step semantic OCR + translation.
func (s *Service) TranslateImageWithVision(ctx context.Context, imageDataURL, targetLang string, cfg config.Config) (*VisionResult, error) {
	endpoint, apiKey, mdl, err := resolveVisionCredentials(cfg)
	if err != nil {
		return nil, err
	}

	targetDesc := "Simplified Chinese (if the image text is mainly Chinese, translate to natural English instead)"
	resolvedTarget := targetLang
	if targetLang != "" && targetLang != "smart" {
		targetDesc = langDisplayName(targetLang)
	} else {
		resolvedTarget = "smart"
	}

	prompt := fmt.Sprintf(
		"Accurately transcribe all visible text in this screenshot (preserving code, commands, paths, and punctuation verbatim) and translate it naturally into %s. "+
			"Respond ONLY with a valid JSON object containing two string keys: \"source\" (the exact transcribed text) and \"translation\" (the translated text). Do not include markdown fences.",
		targetDesc,
	)

	content, err := s.callVisionChat(ctx, endpoint, apiKey, mdl, prompt, imageDataURL)
	if err != nil {
		return nil, err
	}

	cleaned := stripCodeFence(content)
	var parsed struct {
		Source      string `json:"source"`
		Translation string `json:"translation"`
	}
	if err := json.Unmarshal([]byte(cleaned), &parsed); err == nil && (parsed.Source != "" || parsed.Translation != "") {
		return &VisionResult{
			SourceText:     strings.TrimSpace(parsed.Source),
			TranslatedText: strings.TrimSpace(parsed.Translation),
			TargetLang:     resolvedTarget,
			Provider:       "AI 视觉直译 (" + mdl + ")",
			Model:          mdl,
		}, nil
	}

	return &VisionResult{
		SourceText:     "",
		TranslatedText: strings.TrimSpace(cleaned),
		TargetLang:     resolvedTarget,
		Provider:       "AI 视觉直译 (" + mdl + ")",
		Model:          mdl,
	}, nil
}

func (s *Service) callVisionChat(ctx context.Context, endpoint, apiKey, model, prompt, imageDataURL string) (string, error) {
	reqBody := map[string]any{
		"model": model,
		"messages": []map[string]any{
			{
				"role": "user",
				"content": []map[string]any{
					{"type": "text", "text": prompt},
					{"type": "image_url", "image_url": map[string]string{"url": imageDataURL}},
				},
			},
		},
		"temperature": 0.1,
	}
	rawReq, _ := json.Marshal(reqBody)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawReq))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("视觉模型请求失败: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("视觉模型 API 返回 %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	var chatResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBytes, &chatResp); err != nil {
		return "", fmt.Errorf("解析视觉模型响应失败: %w", err)
	}
	if len(chatResp.Choices) == 0 {
		return "", errors.New("视觉模型返回空结果")
	}
	return strings.TrimSpace(chatResp.Choices[0].Message.Content), nil
}

func stripCodeFence(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if idx := strings.IndexByte(s, '\n'); idx >= 0 {
			s = s[idx+1:]
		}
		s = strings.TrimSuffix(s, "```")
	}
	return strings.TrimSpace(s)
}

func langDisplayName(code string) string {
	switch code {
	case "zh-CN":
		return "Simplified Chinese (简体中文)"
	case "zh-TW":
		return "Traditional Chinese (繁體中文)"
	case "en":
		return "English"
	case "ja":
		return "Japanese"
	case "ko":
		return "Korean"
	case "fr":
		return "French"
	case "de":
		return "German"
	case "es":
		return "Spanish"
	case "ru":
		return "Russian"
	default:
		return code
	}
}
