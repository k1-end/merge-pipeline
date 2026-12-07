package ai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/k1-end/merge-pipeline/internal/gitremote"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/secrets"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
	"github.com/riverqueue/river"
)

type Service struct {
	pool      *pgxpool.Pool
	queries   *dbsql.Queries
	box       *secrets.Box
	transport *gitremote.Transport
	budget    float64
	openCode  openCodeOptions
}

func New(pool *pgxpool.Pool, box *secrets.Box, transport *gitremote.Transport, budget float64) *Service {
	return &Service{pool: pool, queries: dbsql.New(pool), box: box, transport: transport, budget: budget}
}

func (s *Service) Register(api *gin.RouterGroup, queue *river.Client[pgx.Tx]) {
	api.GET("/providers", s.list)
	api.POST("/providers", s.save)
	api.GET("/providers/options", s.options)
	api.GET("/providers/:id", s.detail)
	api.PATCH("/providers/:id", s.save)
	api.POST("/providers/:id/test", func(c *gin.Context) { s.enqueueTest(c, queue) })
}

type settingsInput struct {
	Name         *string  `json:"name"`
	Type         *string  `json:"provider_type"`
	Base         *string  `json:"api_base_url"`
	Key          *string  `json:"api_key"`
	Model        *string  `json:"model_name"`
	MaxTokens    *int32   `json:"max_tokens_per_request"`
	Temperature  *float64 `json:"temperature"`
	InputCost    *float64 `json:"input_cost_per_million"`
	OutputCost   *float64 `json:"output_cost_per_million"`
	System       *string  `json:"system_prompt"`
	Prompt       *string  `json:"review_prompt_template"`
	Active       *bool    `json:"is_active"`
	Default      *bool    `json:"is_default"`
	Transport    *string  `json:"opencode_transport"`
	Effort       *string  `json:"opencode_reasoning_effort"`
	Headers      *string  `json:"opencode_headers"`
	ClearHeaders bool     `json:"opencode_clear_headers"`
}

type fieldErrors map[string]string

func (fieldErrors) Error() string { return "Check the highlighted fields." }

func assign[T any](target *T, value *T) {
	if value != nil {
		*target = *value
	}
}

func (s *Service) apply(row dbsql.AiProvider, input settingsInput) (dbsql.AiProvider, error) {
	previous := row
	assign(&row.Name, input.Name)
	assign(&row.ProviderType, input.Type)
	assign(&row.ApiBaseUrl, input.Base)
	assign(&row.ModelName, input.Model)
	assign(&row.MaxTokensPerRequest, input.MaxTokens)
	assign(&row.Temperature, input.Temperature)
	assign(&row.InputCostPerMillion, input.InputCost)
	assign(&row.OutputCostPerMillion, input.OutputCost)
	assign(&row.SystemPrompt, input.System)
	assign(&row.ReviewPromptTemplate, input.Prompt)
	assign(&row.IsActive, input.Active)
	assign(&row.IsDefault, input.Default)
	row.Name = strings.TrimSpace(row.Name)
	row.ModelName = strings.TrimSpace(row.ModelName)
	fields := fieldErrors{}
	if !gitremote.ValidText(row.Name, 255) {
		fields["name"] = "Enter a provider name of up to 255 characters."
	}
	if !gitremote.ValidText(row.ModelName, 255) {
		fields["model_name"] = "Enter a model name of up to 255 characters."
	}
	if row.ProviderType != previous.ProviderType && input.Base == nil {
		row.ApiBaseUrl = ""
	}
	if strings.TrimSpace(row.ApiBaseUrl) == "" {
		switch row.ProviderType {
		case "openai":
			row.ApiBaseUrl = "https://api.openai.com/v1"
		case "anthropic":
			row.ApiBaseUrl = "https://api.anthropic.com/v1"
		}
	}
	switch row.ProviderType {
	case "anthropic", "openai", "opencode", "ollama", "vllm", "custom":
	default:
		fields["provider_type"] = "Choose a supported AI provider type."
	}
	if row.ProviderType != "opencode" {
		if base, err := gitremote.Endpoint(row.ApiBaseUrl); err != nil {
			fields["api_base_url"] = "Enter an HTTPS API base with no credentials, query, or fragment."
		} else {
			row.ApiBaseUrl = base.String()
		}
	}
	s.applyOpenCode(&row, previous, input, fields)
	if row.MaxTokensPerRequest < 1 || row.MaxTokensPerRequest > 1000000 {
		fields["max_tokens_per_request"] = "Enter a token limit between 1 and 1000000."
	}
	if row.Temperature < 0 || row.Temperature > 2 {
		fields["temperature"] = "Enter a temperature between 0 and 2."
	}
	for field, cost := range map[string]float64{"input_cost_per_million": row.InputCostPerMillion, "output_cost_per_million": row.OutputCostPerMillion} {
		if cost < 0 || cost > 1000000 {
			fields[field] = "Enter a nonnegative price up to 1000000."
		}
	}
	for field, text := range map[string]string{"system_prompt": row.SystemPrompt, "review_prompt_template": row.ReviewPromptTemplate} {
		if len(text) > 12000 || strings.ContainsRune(text, 0) {
			fields[field] = "Enter valid text of up to 12000 bytes."
		}
	}
	if input.Key != nil && (len(*input.Key) > 4096 || strings.ContainsFunc(*input.Key, func(r rune) bool { return r < ' ' || r > '~' })) {
		fields["api_key"] = "Enter a valid API key, or an empty string to clear it."
	}
	if row.IsDefault && !row.IsActive {
		if input.Default != nil && *input.Default {
			fields["is_default"] = "The default provider must be active."
		} else {
			row.IsDefault = false
		}
	}
	if len(fields) != 0 {
		return row, fields
	}
	return row, nil
}

func keyBinding(row dbsql.AiProvider) string {
	if row.ProviderType == "opencode" {
		return "ai-provider:" + strconv.FormatInt(row.ID, 10) + ":opencode:" + row.OpencodeTransport + ":" + row.ApiBaseUrl + ":api_key"
	}
	return "ai-provider:" + strconv.FormatInt(row.ID, 10) + ":" + row.ProviderType + ":" + row.ApiBaseUrl + ":api_key"
}

func (s *Service) sealCredentials(row *dbsql.AiProvider, input settingsInput) error {
	if row.ProviderType == "opencode" && row.OpencodeTransport == "" {
		return nil
	}
	if input.Key != nil {
		row.ApiKey = s.box.Seal(*input.Key, keyBinding(*row))
	}
	if row.OpencodeTransport != "" {
		if input.ClearHeaders {
			row.OpencodeHeaders = nil
		} else if input.Headers != nil && strings.TrimSpace(*input.Headers) != "" {
			var raw map[string]string
			if err := json.Unmarshal([]byte(*input.Headers), &raw); err != nil {
				return err
			}
			headers, err := validateHeaders(raw)
			if err != nil {
				return err
			}
			if len(headers) == 0 {
				row.OpencodeHeaders = nil
				return nil
			}
			data, err := json.Marshal(headers)
			if err != nil {
				return err
			}
			row.OpencodeHeaders = s.box.Seal(string(data), keyBinding(*row)+":headers")
		}
	}
	return nil
}

func (s *Service) store(ctx context.Context, id int64, input settingsInput) (dbsql.AiProvider, error) {
	var stored dbsql.AiProvider
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := q.LockAIProviderSettings(ctx); err != nil {
			return err
		}
		row := dbsql.AiProvider{ProviderType: "openai", MaxTokensPerRequest: 2000, Temperature: 0.2, IsActive: true}
		if id != 0 {
			var err error
			row, err = q.GetAIProvider(ctx, id)
			if err != nil {
				return err
			}
		}
		next, err := s.apply(row, input)
		if err != nil {
			return err
		}
		if next.IsDefault {
			if err := q.ReleaseDefaultAIProvider(ctx, id); err != nil {
				return err
			}
		}
		if id == 0 {
			stored, err = q.CreateAIProvider(ctx, dbsql.CreateAIProviderParams{Name: next.Name, ProviderType: next.ProviderType, ApiBaseUrl: next.ApiBaseUrl,
				ModelName: next.ModelName, MaxTokensPerRequest: next.MaxTokensPerRequest, Temperature: next.Temperature, InputCostPerMillion: next.InputCostPerMillion,
				OutputCostPerMillion: next.OutputCostPerMillion, SystemPrompt: next.SystemPrompt, ReviewPromptTemplate: next.ReviewPromptTemplate, IsActive: next.IsActive, IsDefault: next.IsDefault,
				OpencodeTransport: next.OpencodeTransport, OpencodeReasoningEffort: next.OpencodeReasoningEffort})
			if err != nil {
				return err
			}
			if err := s.sealCredentials(&stored, input); err != nil {
				return err
			}
			if len(stored.ApiKey) == 0 && len(stored.OpencodeHeaders) == 0 {
				return nil
			}
			return q.SetAIProviderKey(ctx, dbsql.SetAIProviderKeyParams{ID: stored.ID, ApiKey: stored.ApiKey, OpencodeHeaders: stored.OpencodeHeaders})
		}
		if keyBinding(next) != keyBinding(row) {
			next.ApiKey = nil
		}
		if err := s.sealCredentials(&next, input); err != nil {
			return err
		}
		stored, err = q.EditAIProvider(ctx, dbsql.EditAIProviderParams{ID: id, Name: next.Name, ProviderType: next.ProviderType, ApiBaseUrl: next.ApiBaseUrl,
			ModelName: next.ModelName, MaxTokensPerRequest: next.MaxTokensPerRequest, Temperature: next.Temperature, InputCostPerMillion: next.InputCostPerMillion,
			OutputCostPerMillion: next.OutputCostPerMillion, SystemPrompt: next.SystemPrompt, ReviewPromptTemplate: next.ReviewPromptTemplate,
			IsActive: next.IsActive, IsDefault: next.IsDefault, ApiKey: next.ApiKey, OpencodeTransport: next.OpencodeTransport,
			OpencodeReasoningEffort: next.OpencodeReasoningEffort, OpencodeHeaders: next.OpencodeHeaders})
		return err
	})
	return stored, err
}

type providerSummary struct {
	ID      int64  `json:"id,string"`
	Name    string `json:"name"`
	Type    string `json:"provider_type"`
	Model   string `json:"model_name"`
	Active  bool   `json:"is_active"`
	Default bool   `json:"is_default"`
}

func view(row dbsql.AiProvider) gin.H {
	return gin.H{"id": strconv.FormatInt(row.ID, 10), "name": row.Name, "provider_type": row.ProviderType, "model_name": row.ModelName,
		"is_active": row.IsActive, "is_default": row.IsDefault, "api_base_url": optionalPrompt(row.ApiBaseUrl), "has_api_key": len(row.ApiKey) != 0,
		"max_tokens_per_request": row.MaxTokensPerRequest, "temperature": row.Temperature, "input_cost_per_million": row.InputCostPerMillion,
		"output_cost_per_million": row.OutputCostPerMillion, "system_prompt": optionalPrompt(row.SystemPrompt), "review_prompt_template": optionalPrompt(row.ReviewPromptTemplate),
		"opencode_transport": optionalPrompt(row.OpencodeTransport), "opencode_reasoning_effort": optionalPrompt(row.OpencodeReasoningEffort),
		"has_opencode_headers": len(row.OpencodeHeaders) != 0, "last_test": nil}
}

func optionalPrompt(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func (s *Service) list(c *gin.Context) {
	page, ok := web.ParsePagination(c)
	if !ok {
		return
	}
	active := c.Query("active") == "true"
	ctx := c.Request.Context()
	rows, err := s.queries.ListAIProviders(ctx, dbsql.ListAIProvidersParams{ActiveOnly: active, Limit: page.Size, Offset: page.Offset()})
	if err == nil {
		page.Total, err = s.queries.CountAIProviders(ctx, active)
	}
	if err != nil {
		providerError(c, err)
		return
	}
	items := make([]providerSummary, 0, len(rows))
	for _, row := range rows {
		items = append(items, providerSummary{row.ID, row.Name, row.ProviderType, row.ModelName, row.IsActive, row.IsDefault})
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "page": page})
}

func (s *Service) options(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"provider_types": []string{"anthropic", "openai", "opencode", "ollama", "vllm", "custom"},
		"opencode_endpoints": s.openCode.endpoints, "opencode_transports": []string{"responses", "chat"}, "reasoning_efforts": reasoningEfforts})
}

func providerID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != raw {
		providerError(c, pgx.ErrNoRows)
		return 0, false
	}
	return id, true
}

func (s *Service) detail(c *gin.Context) {
	id, ok := providerID(c)
	if !ok {
		return
	}
	provider, err := s.queries.GetAIProvider(c.Request.Context(), id)
	if err != nil {
		providerError(c, err)
		return
	}
	response := view(provider)
	test, err := s.queries.GetLatestAIProviderTest(c.Request.Context(), dbsql.GetLatestAIProviderTestParams{ProviderID: id, ConfigVersion: provider.ConfigVersion})
	if err == nil {
		response["last_test"] = gin.H{"job_id": strconv.FormatInt(test.JobID, 10), "status": test.Status, "error_message": test.ErrorMessage,
			"created_at": test.CreatedAt.Time.UTC(), "completed_at": test.CompletedAt}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		providerError(c, err)
		return
	}
	c.JSON(http.StatusOK, response)
}

func (s *Service) save(c *gin.Context) {
	status, id := http.StatusCreated, int64(0)
	if c.Request.Method == http.MethodPatch {
		var ok bool
		id, ok = providerID(c)
		if !ok {
			return
		}
		status = http.StatusOK
	}
	input, ok := web.ReadJSON[settingsInput](c)
	if !ok {
		return
	}
	row, err := s.store(c.Request.Context(), id, *input)
	if err != nil {
		providerError(c, err)
		return
	}
	c.JSON(status, view(row))
}

func providerError(c *gin.Context, err error) {
	var fields fieldErrors
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		web.Fail(c, http.StatusNotFound, "not_found", "AI provider not found.")
	case errors.As(err, &fields):
		c.AbortWithStatusJSON(http.StatusUnprocessableEntity, web.ErrorBody{Code: "validation_failed", Message: err.Error(), Fields: fields})
	case errors.As(err, &pgErr) && pgErr.ConstraintName == "ai_providers_name_key":
		web.Fail(c, http.StatusConflict, "provider_name_taken", "An AI provider already uses that name.")
	default:
		web.Fail(c, http.StatusServiceUnavailable, "provider_unavailable", "AI provider settings are unavailable.")
	}
}
