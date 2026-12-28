// Package openrouter is a small, dependency-free client for the OpenRouter
// endpoints used by voice-tutor: audio transcriptions, chat completions, and
// audio speech.
package openrouter

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vncsna/open-voice-tutor/internal/version"
)

const (
	// DefaultBaseURL is the OpenRouter API root.
	DefaultBaseURL = "https://openrouter.ai/api/v1"
	// AppTitle is sent as X-Title so OpenRouter can attribute usage.
	AppTitle = "Voice Tutor"

	maxErrorBodyBytes = 64 << 10
	maxSuccessBytes   = 128 << 20
)

// UserAgent identifies the CLI.
var UserAgent = "voice-tutor/" + version.Version

// Error is a structured OpenRouter failure. It never includes the API key.
type Error struct {
	StatusCode int    // HTTP status, or 0 for transport/timeout/response errors
	Kind       string // auth, credits, rate_limit, model, bad_request, server, timeout, network, response
	Detail     string // sanitized error detail from OpenRouter, if any
	Message    string // user-facing message
}

func (e *Error) Error() string { return e.Message }

// Image is an image attached to a user chat message.
type Image struct {
	Data []byte
	MIME string
}

// ChatMessage is one message in a /chat/completions request.
//
// Content is a string for plain text messages or []ContentPart for multimodal
// user messages.
type ChatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

// ContentPart is one part of a multimodal message.
type ContentPart struct {
	Type     string    `json:"type"`
	Text     string    `json:"text,omitempty"`
	ImageURL *ImageURL `json:"image_url,omitempty"`
}

// ImageURL holds the data or remote URL for an image part.
type ImageURL struct {
	URL string `json:"url"`
}

// NewUserMessage builds a user message. With an image it becomes an
// OpenAI-compatible multimodal content array containing the text followed by a
// base64 data URI image; without one it stays a plain string.
func NewUserMessage(text string, image *Image) ChatMessage {
	if image == nil || len(image.Data) == 0 {
		return ChatMessage{Role: "user", Content: text}
	}
	mime := image.MIME
	if mime == "" {
		mime = "image/png"
	}
	dataURL := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(image.Data)
	return ChatMessage{
		Role: "user",
		Content: []ContentPart{
			{Type: "text", Text: text},
			{Type: "image_url", ImageURL: &ImageURL{URL: dataURL}},
		},
	}
}

// TranscriptionRequest is the input to /audio/transcriptions.
type TranscriptionRequest struct {
	Model     string
	AudioPath string
	Language  string
	Prompt    string
}

// ChatRequest is the input to /chat/completions.
type ChatRequest struct {
	Model           string
	Messages        []ChatMessage
	ReasoningEffort string
	MaxTokens       int
	Temperature     *float64
}

// ChatResult is a chat completion reply together with its stop reason.
// FinishReason is "length" when the model hit MaxTokens and the text was cut
// off; callers can continue the reply in that case.
type ChatResult struct {
	Text         string
	FinishReason string
}

// SpeechRequest is the input to /audio/speech.
type SpeechRequest struct {
	Model        string
	Text         string
	Voice        string
	Instructions string
	PromptDriven bool
}

// Client calls the OpenRouter HTTP API.
type Client struct {
	apiKey     string
	baseURL    string
	timeout    time.Duration
	httpClient *http.Client
}

// NewClient constructs a client. baseURL may be empty to use DefaultBaseURL;
// a zero timeout disables the per-request client timeout (the caller's context
// still applies).
func NewClient(apiKey, baseURL string, timeout time.Duration) *Client {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	return &Client{
		apiKey:     strings.TrimSpace(apiKey),
		baseURL:    baseURL,
		timeout:    timeout,
		httpClient: &http.Client{},
	}
}

func (c *Client) endpoint(path string) string {
	return c.baseURL + path
}

func (c *Client) requestContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if c.timeout <= 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, c.timeout)
}

func (c *Client) setHeaders(req *http.Request) {
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("X-Title", AppTitle)
}

// Transcribe sends a 16 kHz mono WAV recording as multipart/form-data to
// /audio/transcriptions and returns the trimmed transcript.
func (c *Client) Transcribe(ctx context.Context, in TranscriptionRequest) (string, error) {
	if strings.TrimSpace(in.Model) == "" {
		return "", &Error{Kind: "request", Message: "transcription model is empty"}
	}
	audio, err := os.ReadFile(in.AudioPath)
	if err != nil {
		return "", fmt.Errorf("read recording: %w", err)
	}
	if len(audio) == 0 {
		return "", &Error{Kind: "request", Message: "recording is empty"}
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, filepath.Base(in.AudioPath)))
	header.Set("Content-Type", "audio/wav")
	part, err := writer.CreatePart(header)
	if err != nil {
		return "", fmt.Errorf("build transcription request: %w", err)
	}
	if _, err := part.Write(audio); err != nil {
		return "", fmt.Errorf("build transcription request: %w", err)
	}
	if err := writer.WriteField("model", in.Model); err != nil {
		return "", fmt.Errorf("build transcription request: %w", err)
	}
	if err := writer.WriteField("response_format", "json"); err != nil {
		return "", fmt.Errorf("build transcription request: %w", err)
	}
	if lang := strings.TrimSpace(in.Language); lang != "" {
		if err := writer.WriteField("language", lang); err != nil {
			return "", fmt.Errorf("build transcription request: %w", err)
		}
	}
	if prompt := strings.TrimSpace(in.Prompt); prompt != "" {
		if err := writer.WriteField("prompt", prompt); err != nil {
			return "", fmt.Errorf("build transcription request: %w", err)
		}
	}
	if err := writer.Close(); err != nil {
		return "", fmt.Errorf("build transcription request: %w", err)
	}

	reqCtx, cancel := c.requestContext(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.endpoint("/audio/transcriptions"), &body)
	if err != nil {
		return "", fmt.Errorf("build transcription request: %w", err)
	}
	c.setHeaders(req)
	req.Header.Set("Content-Type", writer.FormDataContentType())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", transportError(reqCtx, c.timeout, err)
	}
	defer resp.Body.Close()
	if err := c.checkStatus(resp); err != nil {
		return "", err
	}

	raw, err := readLimited(resp.Body)
	if err != nil {
		return "", &Error{Kind: "network", Message: fmt.Sprintf("read transcription response: %v", err)}
	}
	var parsed struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", &Error{Kind: "response", Message: fmt.Sprintf("invalid transcription response: %v", err)}
	}
	return strings.TrimSpace(parsed.Text), nil
}

// Chat sends a non-streaming chat completion request and returns the trimmed
// reply text. Vision content is supplied by the caller through ChatMessage
// content parts.
func (c *Client) Chat(ctx context.Context, in ChatRequest) (string, error) {
	result, err := c.ChatCompletion(ctx, in)
	if err != nil {
		return "", err
	}
	return result.Text, nil
}

// ChatCompletion is Chat with the provider's finish_reason preserved, so the
// engine can detect and continue replies cut off by the output token limit.
func (c *Client) ChatCompletion(ctx context.Context, in ChatRequest) (ChatResult, error) {
	result, err := c.chatOnce(ctx, in)
	if err == nil {
		return result, nil
	}
	// Be forgiving when a model/provider rejects the reasoning control:
	// retry once without it so a voice turn is not lost.
	var apiErr *Error
	if in.ReasoningEffort != "" && errors.As(err, &apiErr) &&
		(apiErr.StatusCode == http.StatusBadRequest || apiErr.StatusCode == http.StatusUnprocessableEntity) &&
		strings.Contains(strings.ToLower(apiErr.Detail), "reasoning") {
		retry := in
		retry.ReasoningEffort = ""
		retryResult, retryErr := c.chatOnce(ctx, retry)
		if retryErr == nil {
			return retryResult, nil
		}
		return ChatResult{}, retryErr
	}
	return ChatResult{}, err
}

type reasoningConfig struct {
	Effort  string `json:"effort,omitempty"`
	Enabled *bool  `json:"enabled,omitempty"`
}

func reasoningFor(effort string) *reasoningConfig {
	e := strings.ToLower(strings.TrimSpace(effort))
	switch e {
	case "":
		return nil
	case "none", "off", "disabled", "false":
		enabled := false
		return &reasoningConfig{Enabled: &enabled}
	default:
		return &reasoningConfig{Effort: e}
	}
}

type chatPayload struct {
	Model       string           `json:"model"`
	Messages    []ChatMessage    `json:"messages"`
	MaxTokens   int              `json:"max_tokens,omitempty"`
	Temperature *float64         `json:"temperature,omitempty"`
	Reasoning   *reasoningConfig `json:"reasoning,omitempty"`
}

func (c *Client) chatOnce(ctx context.Context, in ChatRequest) (ChatResult, error) {
	if strings.TrimSpace(in.Model) == "" {
		return ChatResult{}, &Error{Kind: "request", Message: "chat model is empty"}
	}
	if len(in.Messages) == 0 {
		return ChatResult{}, &Error{Kind: "request", Message: "chat request has no messages"}
	}
	payload := chatPayload{
		Model:       in.Model,
		Messages:    in.Messages,
		MaxTokens:   in.MaxTokens,
		Temperature: in.Temperature,
		Reasoning:   reasoningFor(in.ReasoningEffort),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return ChatResult{}, fmt.Errorf("encode chat request: %w", err)
	}

	reqCtx, cancel := c.requestContext(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.endpoint("/chat/completions"), bytes.NewReader(body))
	if err != nil {
		return ChatResult{}, fmt.Errorf("build chat request: %w", err)
	}
	c.setHeaders(req)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return ChatResult{}, transportError(reqCtx, c.timeout, err)
	}
	defer resp.Body.Close()
	if err := c.checkStatus(resp); err != nil {
		return ChatResult{}, err
	}

	raw, err := readLimited(resp.Body)
	if err != nil {
		return ChatResult{}, &Error{Kind: "network", Message: fmt.Sprintf("read chat response: %v", err)}
	}

	var parsed struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content json.RawMessage `json:"content"`
				Refusal *string         `json:"refusal"`
			} `json:"message"`
		} `json:"choices"`
		Error json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return ChatResult{}, &Error{Kind: "response", Message: fmt.Sprintf("invalid chat response: %v", err)}
	}
	if len(parsed.Error) > 0 && string(parsed.Error) != "null" {
		if detail := errorDetailFromJSON(raw); detail != "" {
			detail = c.redact(detail)
			return ChatResult{}, &Error{Kind: "response", Detail: detail, Message: "OpenRouter returned an error: " + detail}
		}
	}
	if len(parsed.Choices) == 0 {
		return ChatResult{}, &Error{Kind: "response", Message: "OpenRouter returned no choices"}
	}
	choice := parsed.Choices[0]
	text := strings.TrimSpace(extractMessageContent(choice.Message.Content))
	finishReason := strings.TrimSpace(choice.FinishReason)
	if text == "" {
		if choice.Message.Refusal != nil && strings.TrimSpace(*choice.Message.Refusal) != "" {
			refusal := c.redact(strings.TrimSpace(*choice.Message.Refusal))
			return ChatResult{}, &Error{Kind: "response", Detail: refusal, Message: "model refused the request: " + refusal}
		}
		if finishReason != "" {
			return ChatResult{}, &Error{Kind: "response", Detail: finishReason, Message: fmt.Sprintf("model returned an empty reply (finish_reason: %s)", finishReason)}
		}
		return ChatResult{}, &Error{Kind: "response", Message: "model returned an empty reply"}
	}
	return ChatResult{Text: text, FinishReason: finishReason}, nil
}

// extractMessageContent handles both a plain string content and an array of
// content parts, which some OpenRouter providers return for multimodal models.
func extractMessageContent(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parts); err == nil {
		var b strings.Builder
		for _, part := range parts {
			if part.Text == "" {
				continue
			}
			if part.Type == "" || part.Type == "text" || part.Type == "output_text" {
				b.WriteString(part.Text)
			}
		}
		return b.String()
	}
	return ""
}

// PromptDrivenInput turns a style prompt and reply text into the single input
// string expected by prompt-driven TTS models such as Qwen-Audio-3.1-TTS Next.
func PromptDrivenInput(style, text string) string {
	style = strings.TrimSpace(style)
	text = strings.TrimSpace(text)
	if style == "" {
		return text
	}
	return "Speak in this voice and style: " + style + "\n\nSay exactly the following, adding nothing and omitting nothing:\n" + text
}

type speechPayload struct {
	Model          string `json:"model"`
	Input          string `json:"input"`
	Voice          string `json:"voice,omitempty"`
	Instructions   string `json:"instructions,omitempty"`
	ResponseFormat string `json:"response_format"`
}

// Speak synthesizes text to MP3 audio through /audio/speech.
//
// For prompt-driven models, Voice/Instructions are folded into the input
// string and no voice field is sent (Qwen-Audio-3.1-TTS Next rejects it). Other
// models receive voice and instructions as separate fields when set.
func (c *Client) Speak(ctx context.Context, in SpeechRequest) ([]byte, error) {
	if strings.TrimSpace(in.Model) == "" {
		return nil, &Error{Kind: "request", Message: "speech model is empty"}
	}
	text := strings.TrimSpace(in.Text)
	if text == "" {
		return nil, &Error{Kind: "request", Message: "speech text is empty"}
	}

	payload := speechPayload{
		Model:          in.Model,
		ResponseFormat: "mp3",
	}
	if in.PromptDriven {
		style := strings.TrimSpace(in.Voice)
		if extra := strings.TrimSpace(in.Instructions); extra != "" {
			if style != "" {
				style += " " + extra
			} else {
				style = extra
			}
		}
		payload.Input = PromptDrivenInput(style, text)
	} else {
		payload.Input = text
		payload.Voice = strings.TrimSpace(in.Voice)
		payload.Instructions = strings.TrimSpace(in.Instructions)
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode speech request: %w", err)
	}

	reqCtx, cancel := c.requestContext(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.endpoint("/audio/speech"), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build speech request: %w", err)
	}
	c.setHeaders(req)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, transportError(reqCtx, c.timeout, err)
	}
	defer resp.Body.Close()
	if err := c.checkStatus(resp); err != nil {
		return nil, err
	}

	audio, err := readLimited(resp.Body)
	if err != nil {
		return nil, &Error{Kind: "network", Message: fmt.Sprintf("read speech response: %v", err)}
	}
	if len(audio) == 0 {
		return nil, &Error{Kind: "response", Message: "OpenRouter returned empty audio"}
	}
	// Errors are JSON, audio is not. If a provider returns JSON despite a 2xx
	// status, surface the error instead of writing JSON into an .mp3 file.
	if strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "application/json") {
		if detail := errorDetailFromJSON(audio); detail != "" {
			detail = c.redact(detail)
			return nil, &Error{StatusCode: resp.StatusCode, Kind: "response", Detail: detail, Message: "OpenRouter returned an error instead of audio: " + detail}
		}
		return nil, &Error{StatusCode: resp.StatusCode, Kind: "response", Message: "OpenRouter returned JSON instead of audio"}
	}
	return audio, nil
}

func (c *Client) checkStatus(resp *http.Response) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	detail := c.redact(errorDetailFromJSON(raw))
	status := resp.StatusCode

	var kind, message string
	switch {
	case status == http.StatusUnauthorized:
		kind = "auth"
		message = "OpenRouter rejected the API key (HTTP 401). Check OPENROUTER_API_KEY."
	case status == http.StatusPaymentRequired:
		kind = "credits"
		message = "OpenRouter reports insufficient credits (HTTP 402)."
	case status == http.StatusNotFound:
		kind = "model"
		message = "OpenRouter model or endpoint not found (HTTP 404)"
	case status == http.StatusTooManyRequests:
		kind = "rate_limit"
		message = "OpenRouter rate-limited the request (HTTP 429)"
	case status >= 500:
		kind = "server"
		message = fmt.Sprintf("OpenRouter server error (HTTP %d)", status)
	case status == http.StatusBadRequest:
		kind = "bad_request"
		message = "OpenRouter rejected the request (HTTP 400)"
	default:
		kind = "http"
		message = fmt.Sprintf("OpenRouter request failed (HTTP %d)", status)
	}
	if detail != "" {
		message += ": " + detail
	}
	return &Error{StatusCode: status, Kind: kind, Detail: detail, Message: message}
}

func (c *Client) redact(s string) string {
	if c.apiKey == "" {
		return s
	}
	return strings.ReplaceAll(s, c.apiKey, "[redacted]")
}

// errorDetailFromJSON extracts a human-readable message from OpenRouter's
// error payloads, falling back to the trimmed raw body for non-JSON errors.
func errorDetailFromJSON(raw []byte) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return ""
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(raw, &payload); err != nil {
		return truncate(trimmed, 500)
	}
	if rawErr, ok := payload["error"]; ok {
		if msg := stringOrMessage(rawErr); msg != "" {
			return truncate(msg, 500)
		}
	}
	for _, key := range []string{"message", "detail"} {
		if v, ok := payload[key]; ok {
			if msg := stringOrMessage(v); msg != "" {
				return truncate(msg, 500)
			}
		}
	}
	return ""
}

func stringOrMessage(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.TrimSpace(s)
	}
	var obj struct {
		Message string `json:"message"`
		Detail  string `json:"detail"`
		Code    any    `json:"code"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		if msg := strings.TrimSpace(obj.Message); msg != "" {
			return msg
		}
		if d := strings.TrimSpace(obj.Detail); d != "" {
			return d
		}
	}
	var list []struct {
		Msg string `json:"msg"`
	}
	if err := json.Unmarshal(raw, &list); err == nil && len(list) > 0 {
		var parts []string
		for _, item := range list {
			if msg := strings.TrimSpace(item.Msg); msg != "" {
				parts = append(parts, msg)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "; ")
		}
	}
	return ""
}

func truncate(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

func readLimited(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxSuccessBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxSuccessBytes {
		return nil, fmt.Errorf("response exceeds %d MB", maxSuccessBytes>>20)
	}
	return data, nil
}

func transportError(reqCtx context.Context, timeout time.Duration, err error) error {
	if errors.Is(reqCtx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(reqCtx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		msg := "OpenRouter request timed out"
		if timeout > 0 {
			msg += " after " + timeout.String()
		}
		return &Error{Kind: "timeout", Message: msg}
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Timeout() {
		return &Error{Kind: "timeout", Message: "OpenRouter request timed out"}
	}
	return &Error{Kind: "network", Message: fmt.Sprintf("could not reach OpenRouter: %v", err)}
}
