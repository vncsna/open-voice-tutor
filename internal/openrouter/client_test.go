package openrouter

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testKey = "sk-or-test-secret-key"

func TestTranscribeMultipart(t *testing.T) {
	var gotModel, gotFormat, gotLanguage, gotPrompt string
	var gotFile []byte
	var gotAuth, gotTitle, gotContentType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/audio/transcriptions" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Method != http.MethodPost {
			t.Errorf("method = %s", r.Method)
		}
		gotAuth = r.Header.Get("Authorization")
		gotTitle = r.Header.Get("X-Title")
		gotContentType = r.Header.Get("Content-Type")
		mediaType, params, err := mime.ParseMediaType(gotContentType)
		if err != nil || mediaType != "multipart/form-data" {
			t.Errorf("content type = %q (%v)", gotContentType, err)
			http.Error(w, "bad content type", 400)
			return
		}
		mr := multipart.NewReader(r.Body, params["boundary"])
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Errorf("NextPart: %v", err)
				break
			}
			data, _ := io.ReadAll(part)
			switch part.FormName() {
			case "file":
				gotFile = data
				if part.FileName() == "" {
					t.Error("file part has no filename")
				}
				if ct := part.Header.Get("Content-Type"); ct != "audio/wav" {
					t.Errorf("file part content type = %q", ct)
				}
			case "model":
				gotModel = string(data)
			case "response_format":
				gotFormat = string(data)
			case "language":
				gotLanguage = string(data)
			case "prompt":
				gotPrompt = string(data)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"text":"  Hello from Rio.  ","usage":{"seconds":2.5}}`)
	}))
	defer srv.Close()

	wavPath := filepath.Join(t.TempDir(), "recording.wav")
	wantAudio := []byte("RIFF-some-wave-bytes")
	if err := os.WriteFile(wavPath, wantAudio, 0o600); err != nil {
		t.Fatal(err)
	}
	c := NewClient(testKey, srv.URL, 5*time.Second)
	text, err := c.Transcribe(context.Background(), TranscriptionRequest{
		Model:     "qwen/qwen-audio-3.1-asr-flash",
		AudioPath: wavPath,
		Language:  "en",
		Prompt:    "System design terms: Excalidraw, Redis",
	})
	if err != nil {
		t.Fatalf("Transcribe: %v", err)
	}
	if text != "Hello from Rio." {
		t.Errorf("text = %q", text)
	}
	if gotAuth != "Bearer "+testKey {
		t.Errorf("Authorization = %q", gotAuth)
	}
	if gotTitle != AppTitle {
		t.Errorf("X-Title = %q", gotTitle)
	}
	if string(gotFile) != string(wantAudio) {
		t.Errorf("uploaded audio = %q", gotFile)
	}
	if gotModel != "qwen/qwen-audio-3.1-asr-flash" || gotFormat != "json" || gotLanguage != "en" || gotPrompt == "" {
		t.Errorf("fields: model=%q format=%q language=%q prompt=%q", gotModel, gotFormat, gotLanguage, gotPrompt)
	}
}

func TestChatVisionAndReasoning(t *testing.T) {
	var body map[string]any
	var gotAuth, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("content type = %q", r.Header.Get("Content-Type"))
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"  What happens when the cache is cold?  "}}]}`)
	}))
	defer srv.Close()

	png := []byte("\x89PNG\r\n\x1a\nfake-png-data")
	msg := NewUserMessage("Add a read replica for the database.", &Image{Data: png, MIME: "image/png"})
	if msg.Role != "user" {
		t.Errorf("role = %q", msg.Role)
	}
	parts, ok := msg.Content.([]ContentPart)
	if !ok || len(parts) != 2 {
		t.Fatalf("multimodal content = %#v", msg.Content)
	}
	if parts[0].Type != "text" || parts[0].Text != "Add a read replica for the database." {
		t.Errorf("text part = %+v", parts[0])
	}
	wantURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	if parts[1].Type != "image_url" || parts[1].ImageURL == nil || parts[1].ImageURL.URL != wantURL {
		t.Errorf("image part = %+v, want url %q", parts[1], wantURL)
	}

	temp := 0.3
	c := NewClient(testKey, srv.URL+"/", 5*time.Second)
	reply, err := c.Chat(context.Background(), ChatRequest{
		Model: "qwen/qwen3-vl-235b-a22b-instruct",
		Messages: []ChatMessage{
			{Role: "system", Content: "You are a tutor."},
			{Role: "user", Content: "Earlier question"},
			{Role: "assistant", Content: "Earlier answer"},
			msg,
		},
		ReasoningEffort: "low",
		MaxTokens:       300,
		Temperature:     &temp,
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if reply != "What happens when the cache is cold?" {
		t.Errorf("reply = %q", reply)
	}
	if gotAuth != "Bearer "+testKey || gotPath != "/chat/completions" {
		t.Errorf("auth=%q path=%q", gotAuth, gotPath)
	}
	if body["model"] != "qwen/qwen3-vl-235b-a22b-instruct" {
		t.Errorf("model = %v", body["model"])
	}
	if body["max_tokens"].(float64) != 300 || body["temperature"].(float64) != 0.3 {
		t.Errorf("generation fields: max_tokens=%v temperature=%v", body["max_tokens"], body["temperature"])
	}
	reasoning, ok := body["reasoning"].(map[string]any)
	if !ok || reasoning["effort"] != "low" {
		t.Errorf("reasoning = %#v", body["reasoning"])
	}
	messages := body["messages"].([]any)
	if len(messages) != 4 {
		t.Fatalf("messages len = %d", len(messages))
	}
	last := messages[3].(map[string]any)
	content := last["content"].([]any)
	if len(content) != 2 {
		t.Fatalf("last user content = %#v", content)
	}
	imagePart := content[1].(map[string]any)
	imageURL := imagePart["image_url"].(map[string]any)["url"].(string)
	if imageURL != wantURL {
		t.Errorf("sent image url = %q", imageURL)
	}
}

func TestChatDisablesReasoning(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		// Also exercise array-form content parts.
		io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":[{"type":"text","text":"Part one. "},{"type":"text","text":"Part two."}]}}]}`)
	}))
	defer srv.Close()
	c := NewClient(testKey, srv.URL, 5*time.Second)
	reply, err := c.Chat(context.Background(), ChatRequest{
		Model:           "qwen/qwen3.8-flash",
		Messages:        []ChatMessage{{Role: "user", Content: "hi"}},
		ReasoningEffort: "none",
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if reply != "Part one. Part two." {
		t.Errorf("reply = %q", reply)
	}
	reasoning, ok := body["reasoning"].(map[string]any)
	if !ok || reasoning["enabled"] != false {
		t.Errorf("reasoning = %#v, want enabled false", body["reasoning"])
	}
	if _, exists := reasoning["effort"]; exists {
		t.Errorf("reasoning should not include effort when disabled: %#v", reasoning)
	}
}

func TestChatOmitsReasoningWhenUnset(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srv.Close()
	c := NewClient(testKey, srv.URL, 5*time.Second)
	if _, err := c.Chat(context.Background(), ChatRequest{Model: "m", Messages: []ChatMessage{{Role: "user", Content: "hi"}}}); err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if _, exists := body["reasoning"]; exists {
		t.Errorf("reasoning unexpectedly sent: %#v", body["reasoning"])
	}
	if _, exists := body["max_tokens"]; exists {
		t.Error("max_tokens should be omitted when zero")
	}
	if _, exists := body["temperature"]; exists {
		t.Error("temperature should be omitted when nil")
	}
}

func TestChatCompletionReturnsFinishReason(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"choices":[{"finish_reason":"length","message":{"role":"assistant","content":"Wait — let's check if"}}]}`)
	}))
	defer srv.Close()
	c := NewClient(testKey, srv.URL, 5*time.Second)
	result, err := c.ChatCompletion(context.Background(), ChatRequest{
		Model:    "m",
		Messages: []ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("ChatCompletion: %v", err)
	}
	if result.Text != "Wait — let's check if" || result.FinishReason != "length" {
		t.Errorf("result = %+v, want partial text with finish_reason length", result)
	}
	// The legacy Chat wrapper still returns just the text.
	text, err := c.Chat(context.Background(), ChatRequest{Model: "m", Messages: []ChatMessage{{Role: "user", Content: "hi"}}})
	if err != nil || text != "Wait — let's check if" {
		t.Errorf("Chat wrapper = %q, %v", text, err)
	}
}

func TestChatRetriesWithoutReasoningOn400(t *testing.T) {
	var attempts int32
	var secondBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&attempts, 1)
		if n == 1 {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":{"message":"reasoning is not supported for this model","code":400}}`)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&secondBody)
		io.WriteString(w, `{"choices":[{"message":{"content":"recovered"}}]}`)
	}))
	defer srv.Close()
	c := NewClient(testKey, srv.URL, 5*time.Second)
	reply, err := c.Chat(context.Background(), ChatRequest{
		Model:           "qwen/qwen3-vl-235b-a22b-instruct",
		Messages:        []ChatMessage{{Role: "user", Content: "hi"}},
		ReasoningEffort: "none",
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if reply != "recovered" || atomic.LoadInt32(&attempts) != 2 {
		t.Errorf("reply=%q attempts=%d", reply, attempts)
	}
	if _, exists := secondBody["reasoning"]; exists {
		t.Errorf("retry should omit reasoning: %#v", secondBody)
	}
}

func TestChatDoesNotRetryUnrelated400(t *testing.T) {
	var attempts int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&attempts, 1)
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"message":"invalid image data"}}`)
	}))
	defer srv.Close()
	c := NewClient(testKey, srv.URL, 5*time.Second)
	_, err := c.Chat(context.Background(), ChatRequest{
		Model:           "m",
		Messages:        []ChatMessage{{Role: "user", Content: "hi"}},
		ReasoningEffort: "low",
	})
	if err == nil || !strings.Contains(err.Error(), "invalid image data") {
		t.Fatalf("err = %v", err)
	}
	if atomic.LoadInt32(&attempts) != 1 {
		t.Errorf("attempts = %d, want 1", attempts)
	}
}

func TestChatEmptyReplyShowsFinishReason(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"choices":[{"finish_reason":"length","message":{"content":"   "}}]}`)
	}))
	defer srv.Close()
	c := NewClient(testKey, srv.URL, 5*time.Second)
	_, err := c.Chat(context.Background(), ChatRequest{Model: "m", Messages: []ChatMessage{{Role: "user", Content: "hi"}}})
	if err == nil || !strings.Contains(err.Error(), "finish_reason: length") {
		t.Fatalf("err = %v", err)
	}
}

func TestChatRefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"choices":[{"message":{"content":null,"refusal":"I cannot help with that."}}]}`)
	}))
	defer srv.Close()
	c := NewClient(testKey, srv.URL, 5*time.Second)
	_, err := c.Chat(context.Background(), ChatRequest{Model: "m", Messages: []ChatMessage{{Role: "user", Content: "hi"}}})
	if err == nil || !strings.Contains(err.Error(), "refused") || !strings.Contains(err.Error(), "cannot help") {
		t.Fatalf("err = %v", err)
	}
}

func TestSpeakPromptDriven(t *testing.T) {
	var body map[string]any
	var gotPath, gotAuth string
	wantAudio := []byte("ID3fake-mp3-audio")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode: %v", err)
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write(wantAudio)
	}))
	defer srv.Close()
	c := NewClient(testKey, srv.URL, 5*time.Second)
	audio, err := c.Speak(context.Background(), SpeechRequest{
		Model:        "qwen/qwen-audio-3.1-tts-next",
		Text:         "Tell me more about your cache.",
		Voice:        "Patient, calm tutor.",
		Instructions: "Keep it brisk.",
		PromptDriven: true,
	})
	if err != nil {
		t.Fatalf("Speak: %v", err)
	}
	if string(audio) != string(wantAudio) {
		t.Errorf("audio = %q", audio)
	}
	if gotPath != "/audio/speech" || gotAuth != "Bearer "+testKey {
		t.Errorf("path=%q auth=%q", gotPath, gotAuth)
	}
	if body["model"] != "qwen/qwen-audio-3.1-tts-next" || body["response_format"] != "mp3" {
		t.Errorf("payload model/format = %v/%v", body["model"], body["response_format"])
	}
	if _, exists := body["voice"]; exists {
		t.Errorf("prompt-driven TTS must not send voice: %#v", body["voice"])
	}
	if _, exists := body["instructions"]; exists {
		t.Errorf("prompt-driven TTS must not send instructions: %#v", body["instructions"])
	}
	input := body["input"].(string)
	for _, want := range []string{"Patient, calm tutor.", "Keep it brisk.", "Tell me more about your cache."} {
		if !strings.Contains(input, want) {
			t.Errorf("input missing %q: %q", want, input)
		}
	}
}

func TestSpeakFixedVoice(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "audio/mpeg")
		io.WriteString(w, "mp3")
	}))
	defer srv.Close()
	c := NewClient(testKey, srv.URL, 5*time.Second)
	if _, err := c.Speak(context.Background(), SpeechRequest{
		Model:        "qwen/qwen-audio-3.1-tts-flash",
		Text:         "Hello there.",
		Voice:        "longanhuan_v3.1",
		Instructions: "Speak warmly.",
	}); err != nil {
		t.Fatalf("Speak: %v", err)
	}
	if body["input"] != "Hello there." || body["voice"] != "longanhuan_v3.1" || body["instructions"] != "Speak warmly." {
		t.Errorf("payload = %#v", body)
	}
	if body["response_format"] != "mp3" {
		t.Errorf("response_format = %v", body["response_format"])
	}
}

func TestSpeakRejectsJSONSuccessBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"error":{"message":"voice not supported"}}`)
	}))
	defer srv.Close()
	c := NewClient(testKey, srv.URL, 5*time.Second)
	_, err := c.Speak(context.Background(), SpeechRequest{Model: "m", Text: "hello"})
	if err == nil || !strings.Contains(err.Error(), "voice not supported") {
		t.Fatalf("err = %v", err)
	}
}

func TestPromptDrivenInput(t *testing.T) {
	got := PromptDrivenInput(" Calm voice. ", " Hello. ")
	if !strings.HasPrefix(got, "Speak in this voice and style: Calm voice.") || !strings.HasSuffix(got, "Hello.") {
		t.Errorf("PromptDrivenInput = %q", got)
	}
	if got := PromptDrivenInput("", "Hello."); got != "Hello." {
		t.Errorf("empty style = %q", got)
	}
}

func TestStatusErrors(t *testing.T) {
	cases := []struct {
		status int
		body   string
		kind   string
		want   string
	}{
		{401, `{"error":{"message":"No auth credentials found"}}`, "auth", "rejected the API key"},
		{402, `{"error":{"message":"Insufficient credits"}}`, "credits", "insufficient credits"},
		{404, `{"error":{"message":"No endpoints found for model"}}`, "model", "No endpoints found"},
		{429, `{"error":{"message":"Rate limit exceeded"}}`, "rate_limit", "rate-limited"},
		{500, `{"error":{"message":"upstream exploded"}}`, "server", "HTTP 500"},
		{503, `upstream unavailable`, "server", "upstream unavailable"},
		{400, `{"error":"bad audio format"}`, "bad_request", "bad audio format"},
		{403, `{"detail":"forbidden"}`, "http", "HTTP 403"},
	}
	for _, tc := range cases {
		t.Run(strings.ReplaceAll(http.StatusText(tc.status), " ", "_"), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			c := NewClient(testKey, srv.URL, 5*time.Second)
			_, err := c.Chat(context.Background(), ChatRequest{Model: "m", Messages: []ChatMessage{{Role: "user", Content: "hi"}}})
			if err == nil {
				t.Fatal("expected error")
			}
			var apiErr *Error
			if !errors.As(err, &apiErr) {
				t.Fatalf("error type = %T", err)
			}
			if apiErr.Kind != tc.kind {
				t.Errorf("Kind = %q, want %q (%v)", apiErr.Kind, tc.kind, err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("message = %q, want substring %q", err.Error(), tc.want)
			}
			if apiErr.StatusCode != tc.status {
				t.Errorf("StatusCode = %d, want %d", apiErr.StatusCode, tc.status)
			}
		})
	}
}

func TestErrorRedactsAPIKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"message":"bad key `+testKey+`"}}`)
	}))
	defer srv.Close()
	c := NewClient(testKey, srv.URL, 5*time.Second)
	_, err := c.Chat(context.Background(), ChatRequest{Model: "m", Messages: []ChatMessage{{Role: "user", Content: "hi"}}})
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), testKey) {
		t.Errorf("error leaked API key: %v", err)
	}
	if !strings.Contains(err.Error(), "[redacted]") {
		t.Errorf("error should be redacted: %v", err)
	}
}

func TestTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	c := NewClient(testKey, srv.URL, 50*time.Millisecond)
	_, err := c.Chat(context.Background(), ChatRequest{Model: "m", Messages: []ChatMessage{{Role: "user", Content: "hi"}}})
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.Kind != "timeout" {
		t.Fatalf("err = %v, want timeout", err)
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Errorf("message = %q", err.Error())
	}
}

func TestParentCancellationReturnsContextCanceled(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	c := NewClient(testKey, srv.URL, 5*time.Second)
	go func() {
		<-entered
		cancel()
	}()
	_, err := c.Chat(ctx, ChatRequest{Model: "m", Messages: []ChatMessage{{Role: "user", Content: "hi"}}})
	close(release)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestMissingKeySendsEmptyBearer(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"error":{"message":"missing key"}}`)
	}))
	defer srv.Close()
	c := NewClient("", srv.URL, 5*time.Second)
	_, err := c.Chat(context.Background(), ChatRequest{Model: "m", Messages: []ChatMessage{{Role: "user", Content: "hi"}}})
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.Kind != "auth" {
		t.Fatalf("err = %v", err)
	}
	if gotAuth != "" {
		t.Errorf("Authorization = %q, want no header for an empty key", gotAuth)
	}
}

func TestNewUserMessageWithoutImage(t *testing.T) {
	msg := NewUserMessage("hello", nil)
	if msg.Content != "hello" {
		t.Errorf("content = %#v", msg.Content)
	}
	msg = NewUserMessage("hello", &Image{})
	if msg.Content != "hello" {
		t.Errorf("empty image content = %#v", msg.Content)
	}
}
