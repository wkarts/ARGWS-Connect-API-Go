package connect

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

type recognizer func(context.Context, []byte, string, string, string) (string, error)

type cloudRequester func(context.Context, string, string, string, io.Reader) (Object, error)

func cloudRequest(ctx context.Context, endpoint, content, token string, body io.Reader) (Object, error) {
	cli := &http.Client{Timeout: 120 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect blocked") }}
	return cloudRequestWith(cli, ctx, endpoint, content, token, body)
}
func cloudRequestWith(cli *http.Client, ctx context.Context, endpoint, content, token string, body io.Reader) (Object, error) {
	return cloudJSONRequestWith(cli, ctx, http.MethodPost, endpoint, content, token, body)
}
func cloudJSONRequestWith(cli *http.Client, ctx context.Context, method, endpoint, content, token string, body io.Reader) (Object, error) {
	req, e := http.NewRequestWithContext(ctx, method, endpoint, body)
	if e != nil {
		return nil, e
	}
	if content != "" {
		req.Header.Set("Content-Type", content)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, e := cli.Do(req)
	if e != nil {
		return nil, errors.New("CLOUD_NETWORK")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("CLOUD_HTTP_%d", resp.StatusCode)
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if e != nil || len(raw) > 2<<20 {
		return nil, errors.New("CLOUD_RESPONSE")
	}
	var out Object
	if json.Unmarshal(raw, &out) != nil {
		return nil, errors.New("CLOUD_RESPONSE")
	}
	return out, nil
}
func googleCredentials() (Object, error) {
	raw := []byte(os.Getenv("SPEECH_GOOGLE_SERVICE_ACCOUNT_JSON"))
	if len(raw) == 0 && os.Getenv("SPEECH_GOOGLE_SERVICE_ACCOUNT_FILE") != "" {
		var e error
		raw, e = os.ReadFile(os.Getenv("SPEECH_GOOGLE_SERVICE_ACCOUNT_FILE"))
		if e != nil {
			return nil, errors.New("CLOUD_CREDENTIALS")
		}
	}
	var c Object
	if json.Unmarshal(raw, &c) != nil || str(c, "type") != "service_account" || str(c, "client_email") == "" || str(c, "private_key") == "" {
		return nil, errors.New("CLOUD_CREDENTIALS")
	}
	return c, nil
}
func googleSigningKey(c Object) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(str(c, "private_key")))
	if block == nil {
		return nil, errors.New("CLOUD_CREDENTIALS")
	}
	var key *rsa.PrivateKey
	var e error
	switch block.Type {
	case "RSA PRIVATE KEY":
		key, e = x509.ParsePKCS1PrivateKey(block.Bytes)
	case "PRIVATE KEY":
		var k any
		k, e = x509.ParsePKCS8PrivateKey(block.Bytes)
		key, _ = k.(*rsa.PrivateKey)
	}
	if e != nil || key == nil {
		return nil, errors.New("CLOUD_CREDENTIALS")
	}
	return key, nil
}
func googleToken(ctx context.Context, request cloudRequester) (string, error) {
	c, e := googleCredentials()
	if e != nil {
		return "", e
	}
	key, e := googleSigningKey(c)
	if e != nil {
		return "", e
	}

	enc := func(v Object) string { b, _ := json.Marshal(v); return base64.RawURLEncoding.EncodeToString(b) }
	now := time.Now().Unix()
	const endpoint = "https://oauth2.googleapis.com/token"
	unsigned := enc(Object{"alg": "RS256", "typ": "JWT"}) + "." + enc(Object{"iss": str(c, "client_email"), "scope": "https://www.googleapis.com/auth/cloud-platform", "aud": endpoint, "iat": now, "exp": now + 3600})
	hash := sha256.Sum256([]byte(unsigned))
	signature, e := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hash[:])
	if e != nil {
		return "", errors.New("CLOUD_CREDENTIALS")
	}
	data := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {unsigned + "." + base64.RawURLEncoding.EncodeToString(signature)}}
	result, e := request(ctx, endpoint, "application/x-www-form-urlencoded", "", strings.NewReader(data.Encode()))
	if e != nil {
		return "", e
	}
	token := str(result, "access_token")
	if token == "" {
		return "", errors.New("CLOUD_CREDENTIALS")
	}
	return token, nil
}
func cloudRecognize(ctx context.Context, wav []byte, provider, model, language string) (string, error) {
	return cloudRecognizeWith(ctx, wav, provider, model, language, cloudRequest)
}
func cloudRecognizeWith(ctx context.Context, wav []byte, provider, model, language string, request cloudRequester) (string, error) {
	if provider == "openai" {
		key := strings.TrimSpace(os.Getenv("SPEECH_OPENAI_API_KEY"))
		if key == "" {
			return "", errors.New("CLOUD_CREDENTIALS")
		}
		var buf bytes.Buffer
		mp := multipart.NewWriter(&buf)
		file, e := mp.CreateFormFile("file", "audio.wav")
		if e != nil {
			return "", e
		}
		_, _ = file.Write(wav)
		_ = mp.WriteField("model", model)
		_ = mp.WriteField("response_format", "json")
		if strings.HasPrefix(model, "gpt-4o-transcribe-diarize") {
			_ = mp.WriteField("chunking_strategy", "auto")
		}
		if language != "" && language != "auto" {
			hint := strings.ToLower(strings.TrimSpace(language))
			if currentOpenAITranscriptionModel(model) {
				if !strings.HasPrefix(hint, "zh-") {
					hint = strings.Split(hint, "-")[0]
				}
				_ = mp.WriteField("languages[]", hint)
			} else {
				_ = mp.WriteField("language", strings.Split(hint, "-")[0])
			}
		}
		_ = mp.Close()
		out, e := request(ctx, "https://api.openai.com/v1/audio/transcriptions", mp.FormDataContentType(), key, &buf)
		if e != nil {
			return "", e
		}
		v, ok := out["text"].(string)
		if !ok {
			return "", errors.New("CLOUD_RESPONSE")
		}
		return v, nil
	}
	if provider == "google" {
		token, e := googleToken(ctx, request)
		if e != nil {
			return "", e
		}
		language = googleSpeechLanguage(model, language)
		b, _ := json.Marshal(Object{"config": Object{"encoding": "LINEAR16", "sampleRateHertz": 16000, "languageCode": language, "model": model, "enableAutomaticPunctuation": googleSpeechPunctuation(model, language)}, "audio": Object{"content": base64.StdEncoding.EncodeToString(wav)}})
		out, e := request(ctx, "https://speech.googleapis.com/v1/speech:recognize", "application/json", token, bytes.NewReader(b))
		if e != nil {
			return "", e
		}
		parts := []string{}
		if rows, ok := out["results"].([]any); ok {
			for _, x := range rows {
				row, _ := x.(map[string]any)
				alternatives, _ := row["alternatives"].([]any)
				if len(alternatives) > 0 {
					a, _ := alternatives[0].(map[string]any)
					parts = append(parts, str(a, "transcript"))
				}
			}
		}
		return strings.Join(parts, " "), nil
	}
	return "", errors.New("CLOUD_PROVIDER")
}
func makeWAV(pcm []byte) []byte {
	b := make([]byte, 44+len(pcm))
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], 16000)
	binary.LittleEndian.PutUint32(b[28:], 32000)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(len(pcm)))
	copy(b[44:], pcm)
	return b
}

// No models or provider calls during startup. Normalize privately through FFmpeg, restricted to pipe input.
func transcribeAudio(ctx context.Context, data []byte, mode, provider, model, language string, recognize recognizer, progress func(int, int)) (string, int, error) {
	maxSeconds := 3600
	if mode == "dictation" {
		maxSeconds = 60
	}
	f, e := os.CreateTemp("", "connect-pcm-*")
	if e != nil {
		return "", 0, e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	cmd := exec.CommandContext(ctx, ffmpegExecutable(), "-nostdin", "-v", "error", "-protocol_whitelist", "pipe", "-i", "pipe:0", "-vn", "-sn", "-dn", "-t", fmt.Sprint(maxSeconds+1), "-ac", "1", "-ar", "16000", "-f", "s16le", "pipe:1")
	cmd.Stdin = bytes.NewReader(data)
	cmd.Stdout = f
	cmd.Stderr = io.Discard
	if e = cmd.Run(); e != nil {
		if ctx.Err() != nil {
			return "", 0, ctx.Err()
		}
		return "", 0, errors.New("INVALID_AUDIO")
	}
	stat, e := f.Stat()
	if e != nil {
		return "", 0, e
	}
	size := stat.Size()
	if size == 0 || size > int64(maxSeconds)*32000 || size%2 != 0 {
		return "", 0, errors.New("AUDIO_DURATION_LIMIT")
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return "", 0, e
	}
	chunk := make([]byte, 30*32000)
	parts := []string{}
	done := 0
	for {
		n, e := io.ReadFull(f, chunk)
		if n > 0 {
			if ctx.Err() != nil {
				return "", 0, ctx.Err()
			}
			text, x := recognize(ctx, makeWAV(chunk[:n]), provider, model, language)
			if x != nil {
				return "", 0, x
			}
			parts = append(parts, strings.TrimSpace(text))
			done += n
			progress(done/32, int(size)/32)
		}
		if e == io.EOF || e == io.ErrUnexpectedEOF {
			break
		}
		if e != nil {
			return "", 0, e
		}
	}
	return strings.TrimSpace(strings.Join(parts, " ")), int(size) / 32, nil
}
