package connect

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

// Factual locale/model codes from the official Google Cloud Speech-to-Text V1
// supported-language table, retrieved 2026-12-30. Only standard (non-enhanced)
// combinations are offered by this V1 integration; V2 Locations metadata
// must never be advertised as V1 recognition capability.
//
//go:embed google_speech_v1_catalog.json
var googleSpeechCatalogJSON []byte

var googleSpeechCatalog = func() map[string]map[string]bool {
	var v map[string]map[string]bool
	if err := json.Unmarshal(googleSpeechCatalogJSON, &v); err != nil {
		panic("invalid embedded Google V1 catalog")
	}
	return v
}()

// Whisper model language identifiers (official tokenizer); these are language
// hints, not an account-specific guarantee. New gpt-transcribe also accepts
// ISO 639-1 and selected ISO 639-3/Chinese regional hints; manual input remains.
const whisperLanguageCodes = "af am ar as az ba be bg bn bo br bs ca cs cy da de el en es et eu fa fi fo fr gl gu ha haw he hi hr ht hu hy id is it ja jw ka kk km kn ko la lb ln lo lt lv mg mi mk ml mn mr ms mt my ne nl nn no oc pa pl ps pt ro ru sa sd si sk sl sn so sq sr su sv sw ta te tg th tk tl tr tt uk ur uz vi yi yo yue zh"

type SpeechLanguageOption struct {
	Code  string `json:"code"`
	Label string `json:"label"`
}
type SpeechModelOption struct {
	ID         string                 `json:"id"`
	Languages  []SpeechLanguageOption `json:"languages"`
	Deprecated bool                   `json:"deprecated,omitempty"`
}
type SpeechCatalog struct {
	Provider           string              `json:"provider"`
	Source             string              `json:"source"`
	CredentialVerified bool                `json:"credentialVerified"`
	RecommendedModel   string              `json:"recommendedModel"`
	Models             []SpeechModelOption `json:"models"`
	Notice             string              `json:"notice"`
}

func speechLanguageOptions(codes []string) []SpeechLanguageOption {
	out := make([]SpeechLanguageOption, 0, len(codes))
	seen := map[string]bool{}
	for _, code := range codes {
		if seen[code] {
			continue
		}
		seen[code] = true
		label := display.Tags(language.BrazilianPortuguese).Name(language.Make(code))
		if label == "" {
			label = code
		}
		out = append(out, SpeechLanguageOption{Code: code, Label: label})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out
}

var openAITranscriptionModel = regexp.MustCompile(`^(gpt-transcribe|gpt-4o-transcribe|gpt-4o-mini-transcribe|gpt-4o-transcribe-diarize)(-[0-9]{4}-[0-9]{2}-[0-9]{2})?$`)

func currentOpenAITranscriptionModel(model string) bool {
	return model == "gpt-transcribe" || strings.HasPrefix(model, "gpt-transcribe-")
}

func cloudCatalogGET(ctx context.Context, endpoint, token string) (Object, error) {
	cli := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect blocked") }}
	return cloudJSONRequestWith(cli, ctx, http.MethodGet, endpoint, "", token, nil)
}

type catalogGET func(context.Context, string, string) (Object, error)

// DiscoverSpeechCatalog reads provider metadata only: no audio, message,
// database, queue or inference. Google V1 has no catalog endpoint; obtaining
// an OAuth token checks identity while the embedded official V1 table supplies
// model/locale pairs. A successful catalog read is not a recognition test.
func DiscoverSpeechCatalog(ctx context.Context) (SpeechCatalog, error) {
	return discoverSpeechCatalog(ctx, cloudCatalogGET, cloudRequest)
}
func discoverSpeechCatalog(ctx context.Context, get catalogGET, request cloudRequester) (SpeechCatalog, error) {
	c := inspectSpeechConfig()
	cat := SpeechCatalog{Provider: c.provider, Models: []SpeechModelOption{}}
	if c.provider == "openai" {
		key := strings.TrimSpace(os.Getenv("SPEECH_OPENAI_API_KEY"))
		if key == "" {
			return cat, errors.New("SPEECH_OPENAI_CREDENTIAL_MISSING")
		}
		seen := map[string]bool{}
		after := ""
		for page := 0; page < 10; page++ {
			q := url.Values{"limit": {"100"}}
			if after != "" {
				q.Set("after", after)
			}
			res, e := get(ctx, "https://api.openai.com/v1/models?"+q.Encode(), key)
			if e != nil {
				return cat, e
			}
			rows, ok := res["data"].([]any)
			if !ok {
				return cat, errors.New("CLOUD_RESPONSE")
			}
			for _, r := range rows {
				row, _ := r.(map[string]any)
				id := str(row, "id")
				if id != "whisper-1" && !openAITranscriptionModel.MatchString(id) || seen[id] {
					continue
				}
				seen[id] = true
				codes := strings.Fields(whisperLanguageCodes)
				if currentOpenAITranscriptionModel(id) {
					codes = append(codes, "zh-cn", "zh-tw", "zh-hk", "cmn")
				}
				cat.Models = append(cat.Models, SpeechModelOption{ID: id, Languages: speechLanguageOptions(codes), Deprecated: !currentOpenAITranscriptionModel(id)})
			}
			if !boolv(res, "has_more") {
				break
			}
			next := str(res, "last_id")
			if next == "" || next == after || len(next) > 200 || page == 9 {
				return SpeechCatalog{}, errors.New("CLOUD_RESPONSE")
			}
			after = next
		}
		sort.Slice(cat.Models, func(i, j int) bool {
			if cat.Models[i].Deprecated != cat.Models[j].Deprecated {
				return !cat.Models[i].Deprecated
			}
			return cat.Models[i].ID < cat.Models[j].ID
		})
		if len(cat.Models) > 0 {
			cat.RecommendedModel = cat.Models[0].ID
		}
		for _, m := range cat.Models {
			if m.ID == "gpt-transcribe" {
				cat.RecommendedModel = m.ID
			}
		}
		cat.Source = "openai-models"
		cat.CredentialVerified = true
		cat.Notice = "Modelos visíveis para esta chave. Idiomas são sugestões de reconhecimento; a disponibilidade de inferência é confirmada somente durante um trabalho. Modelos legados estão em descontinuação."
		return cat, nil
	}
	if c.provider == "google" {
		if _, e := googleToken(ctx, request); e != nil {
			return cat, e
		}
		for model, locales := range googleSpeechCatalog {
			codes := make([]string, 0, len(locales))
			for code := range locales {
				codes = append(codes, code)
			}
			cat.Models = append(cat.Models, SpeechModelOption{ID: model, Languages: speechLanguageOptions(codes)})
		}
		sort.Slice(cat.Models, func(i, j int) bool { return cat.Models[i].ID < cat.Models[j].ID })
		cat.Source = "google-v1-documented-catalog"
		cat.CredentialVerified = true
		cat.RecommendedModel = "latest_long"
		cat.Notice = "A conta de serviço autenticou. Modelos e idiomas vêm da tabela oficial Google Speech-to-Text V1; o acesso efetivo à API é confirmado durante a transcrição."
		return cat, nil
	}
	return cat, errors.New("SPEECH_PROVIDER_INVALID")
}

// Free-text Configurator and historical jobs may contain a display name, not
// a provider code. Resolve known English/Portuguese names on the wire only;
// do not change the saved setting or silently switch the configured model.
var speechLanguageNames = func() map[string]string {
	names := map[string]string{"portugues": "pt", "brazilian portuguese": "pt-BR", "português do brasil": "pt-BR", "português brasileiro": "pt-BR", "european portuguese": "pt-PT"}
	for _, code := range strings.Fields(whisperLanguageCodes) {
		tag := language.Make(code)
		for _, lang := range []language.Tag{language.English, language.BrazilianPortuguese} {
			label := strings.ToLower(display.Tags(lang).Name(tag))
			if label != "" && label != code {
				if _, ok := names[label]; !ok {
					names[label] = code
				}
			}
		}
	}
	return names
}()

var speechLocaleCode = regexp.MustCompile(`(?i)^[a-z]{2,3}(-[a-z0-9]{2,8})*$`)

func normalizedSpeechLanguage(provider, model, raw string) (string, bool) {
	code := strings.TrimSpace(raw)
	if strings.EqualFold(code, "auto") {
		return "auto", provider != "google"
	}
	if named, ok := speechLanguageNames[strings.ToLower(code)]; ok {
		code = named
	}
	code = strings.ReplaceAll(code, "_", "-")
	if code != "" && !speechLocaleCode.MatchString(code) {
		return "", false
	}
	if provider == "google" {
		return googleSpeechLanguage(model, code), true
	}
	return code, true
}

// Keep language mapping for legacy two-letter callers while ensuring Google
// receives an actual BCP-47 locale. Preserve explicitly configured locales.
func googleSpeechLanguage(model, code string) string {
	code = strings.TrimSpace(code)
	switch strings.ToLower(code) {
	case "", "pt":
		return "pt-BR"
	case "en":
		return "en-US"
	case "es":
		return "es-ES"
	case "fr":
		return "fr-FR"
	case "de":
		return "de-DE"
	case "it":
		return "it-IT"
	case "ja":
		return "ja-JP"
	case "zh":
		return "cmn-Hans-CN"
	}
	return code
}

func googleSpeechPunctuation(model, locale string) bool {
	return googleSpeechCatalog[model][locale]
}

func (s *SpeechService) catalogAction(w http.ResponseWriter, r *http.Request) {
	if !s.s.managerAdmin(w, r) {
		return
	}
	if !s.catalogMu.TryLock() {
		w.Header().Set("Retry-After", "15")
		writeError(w, &ResponseError{429, "Consulta de catálogo já em andamento."})
		return
	}
	defer s.catalogMu.Unlock()
	if s.catalogCached != nil && time.Since(s.catalogLast) < time.Minute {
		write(w, 200, s.catalogCached)
		return
	}
	if time.Since(s.catalogLast) < 15*time.Second {
		w.Header().Set("Retry-After", "15")
		writeError(w, &ResponseError{429, "Aguarde antes de consultar novamente."})
		return
	}
	s.catalogLast = time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	catalog, err := s.catalogDiscover(ctx)
	if err != nil {
		message := speechReadinessMessage(err.Error())
		if !strings.HasPrefix(err.Error(), "SPEECH_") {
			_, message = speechFailureReason(err)
		}
		writeError(w, &ResponseError{503, message})
		return
	}
	s.catalogCached = &catalog
	write(w, 200, catalog)
}
