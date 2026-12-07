package ai

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/k1-end/merge-pipeline/internal/gitremote"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/repocache"
)

var modelSelector = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_./:-]+(?:#[A-Za-z0-9_.-]+)?$`)
var gatewayHeader = regexp.MustCompile(`^x-[a-z0-9-]{1,62}$`)
var routingHeader = regexp.MustCompile(`^x-(?:forwarded|original|rewrite|http-method)(?:-|$)`)
var reasoningEfforts = []string{"none", "minimal", "low", "medium", "high", "xhigh"}
var openCodePackages = map[string]string{"chat": "@opencode/ai/providers/openai-compatible", "responses": "@opencode/ai/providers/openai-compatible/responses"}

type openCodeOptions struct {
	binary    string
	endpoints []string
	profiles  map[string]openCodeProfile
	cache     *repocache.Service
}

// A deployment profile selects a model and endpoint independently of the staff
// panel. Values are resolved in Go so only the gateway receives credentials.
type openCodeProfile struct {
	Base      string            `json:"api_base_url"`
	Transport string            `json:"transport"`
	KeyEnv    string            `json:"api_key_env"`
	HeaderEnv map[string]string `json:"headers_env"`
	Effort    string            `json:"reasoning_effort"`
}

func (s *Service) ConfigureOpenCode(binary, endpoints, profilesFile string, cache *repocache.Service) error {
	if binary == "" {
		binary = "opencode"
	}
	if endpoints == "" {
		endpoints = "https://api.openai.com/v1"
	}
	options := openCodeOptions{binary: binary, endpoints: []string{}, cache: cache}
	for raw := range strings.SplitSeq(endpoints, ",") {
		endpoint, err := gitremote.Endpoint(raw)
		if err != nil {
			return errors.New("OpenCode approved endpoints must be HTTPS API bases.")
		}
		if !slices.Contains(options.endpoints, endpoint.String()) {
			options.endpoints = append(options.endpoints, endpoint.String())
		}
	}
	if profilesFile != "" {
		file, err := os.Open(profilesFile)
		if err != nil {
			return errors.New("Could not read the OpenCode deployment profiles.")
		}
		defer file.Close()
		decoder := json.NewDecoder(io.LimitReader(file, 128<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&options.profiles); err != nil || !errors.Is(decoder.Decode(new(json.RawMessage)), io.EOF) {
			return errors.New("OpenCode deployment profiles must be a JSON object keyed by model selector.")
		}
		for selector, profile := range options.profiles {
			base, err := gitremote.Endpoint(profile.Base)
			if !validModel(selector) || err != nil || openCodePackages[profile.Transport] == "" || !validEffort(profile.Effort) || len(profile.HeaderEnv) > 10 {
				return errors.New("OpenCode deployment profile settings are invalid.")
			}
			profile.Base = base.String()
			options.profiles[selector] = profile
		}
	}
	s.openCode = options
	return nil
}

func validModel(value string) bool {
	if len(value) > 255 || !modelSelector.MatchString(value) {
		return false
	}
	provider, model, _ := strings.Cut(strings.ToLower(value), "/")
	for _, name := range []string{"__proto__", "constructor", "prototype"} {
		if provider == name || model == name {
			return false
		}
	}
	return true
}

func validEffort(value string) bool { return value == "" || slices.Contains(reasoningEfforts, value) }

func literalCredential(value string) bool {
	valueLower := strings.ToLower(value)
	return len(value) > 0 && len(value) <= 4096 && !strings.Contains(valueLower, "{env:") && !strings.Contains(valueLower, "{file:") &&
		!strings.ContainsFunc(value, func(r rune) bool { return r < ' ' || r > '~' })
}

func validateHeaders(values map[string]string) (map[string]string, error) {
	invalid := errors.New("Enter up to ten unique X- gateway headers with literal, single-line values.")
	if len(values) > 10 {
		return nil, invalid
	}
	result := make(map[string]string, len(values))
	for name, value := range values {
		name = strings.ToLower(name)
		if !gatewayHeader.MatchString(name) || routingHeader.MatchString(name) || !literalCredential(value) || result[name] != "" {
			return nil, invalid
		}
		result[name] = value
	}
	return result, nil
}

func (s *Service) applyOpenCode(row *dbsql.AiProvider, old dbsql.AiProvider, input settingsInput, fields fieldErrors) {
	assign(&row.OpencodeTransport, input.Transport)
	assign(&row.OpencodeReasoningEffort, input.Effort)
	if row.ProviderType != "opencode" {
		row.OpencodeTransport, row.OpencodeReasoningEffort, row.OpencodeHeaders = "", "", nil
		return
	}
	if !validModel(row.ModelName) {
		fields["model_name"] = "Use OpenCode's provider/model format."
	}
	if row.OpencodeTransport == "" {
		if _, ok := s.openCode.profiles[row.ModelName]; !ok {
			fields["model_name"] = "Select a deployment-configured OpenCode model."
		}
		row.ApiBaseUrl, row.OpencodeReasoningEffort, row.ApiKey, row.OpencodeHeaders = "", "", nil, nil
		return
	}
	if openCodePackages[row.OpencodeTransport] == "" {
		fields["opencode_transport"] = "Choose chat or responses."
	}
	if !validEffort(row.OpencodeReasoningEffort) {
		fields["opencode_reasoning_effort"] = "Choose a supported reasoning effort."
	}
	if strings.Contains(row.ModelName, "#") {
		fields["model_name"] = "Use provider/model without a variant for panel-managed OpenCode."
	}
	if base, err := gitremote.Endpoint(row.ApiBaseUrl); err != nil || !slices.Contains(s.openCode.endpoints, base.String()) {
		fields["api_base_url"] = "Choose a deployment-approved OpenCode endpoint."
	} else {
		row.ApiBaseUrl = base.String()
	}
	if keyBinding(*row) != keyBinding(old) {
		row.ApiKey, row.OpencodeHeaders = nil, nil
	}
	if (input.Key == nil && len(row.ApiKey) == 0) || (input.Key != nil && !literalCredential(*input.Key)) {
		fields["api_key"] = "Enter a literal API key for the approved OpenCode endpoint."
	}
	if input.Headers != nil && strings.TrimSpace(*input.Headers) != "" {
		var headers map[string]string
		if err := json.Unmarshal([]byte(*input.Headers), &headers); err != nil || headers == nil {
			fields["opencode_headers"] = "Enter gateway headers as a JSON object of strings."
		} else if _, err := validateHeaders(headers); err != nil {
			fields["opencode_headers"] = err.Error()
		}
	}
}
