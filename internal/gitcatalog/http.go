package gitcatalog

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime"
	"net/http"
	"strconv"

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

type Catalog struct {
	pool    *pgxpool.Pool
	queries *dbsql.Queries
	secrets *secrets.Box
	remote  *gitremote.Transport
}

func New(pool *pgxpool.Pool, box *secrets.Box, transport *gitremote.Transport) *Catalog {
	return &Catalog{pool: pool, queries: dbsql.New(pool), secrets: box, remote: transport}
}

func (s *Catalog) Register(api *gin.RouterGroup, queue *river.Client[pgx.Tx]) {
	api.GET("/sources", s.listSources)
	api.POST("/sources", s.createSource)
	sources := api.Group("/sources/:id")
	sources.GET("", s.getSource)
	sources.PATCH("", s.editSource)
	sources.POST("/test", s.testSource)
	sources.POST("/discover", s.enqueueDiscovery(queue))
	api.GET("/projects", s.listProjects)
	api.POST("/projects", s.createProject)
	api.GET("/projects/:id", s.getProject)
	api.PATCH("/projects/:id", s.editProject)
}

type invalidFields map[string]string

func (invalidFields) Error() string { return "Check the highlighted fields." }

type conflict struct{ code, message string }

func (e conflict) Error() string { return e.message }

func fail(c *gin.Context, err error) {
	var fields invalidFields
	var state conflict
	var dbErr *pgconn.PgError
	var remote *gitremote.Failure
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		web.Fail(c, http.StatusNotFound, "not_found", "Resource not found.")
	case errors.As(err, &fields):
		c.AbortWithStatusJSON(http.StatusUnprocessableEntity, web.ErrorBody{Code: "validation_failed", Message: err.Error(), Fields: fields})
	case errors.As(err, &state):
		web.Fail(c, http.StatusConflict, state.code, state.message)
	case errors.As(err, &dbErr) && dbErr.ConstraintName == "git_sources_name_key":
		web.Fail(c, http.StatusConflict, "source_name_taken", "A Git source already uses that name.")
	case errors.As(err, &dbErr) && dbErr.Code == "23505":
		web.Fail(c, http.StatusConflict, "project_exists", "This source already has a project with that external ID.")
	case errors.As(err, &remote):
		web.Fail(c, http.StatusBadGateway, "git_connection_failed", remote.Message)
	default:
		web.Fail(c, http.StatusServiceUnavailable, "catalog_unavailable", "The Git catalog is unavailable.")
	}
}

func id(c *gin.Context) (int64, bool) {
	id, ok := positiveID(c.Param("id"))
	if !ok {
		web.Fail(c, http.StatusNotFound, "not_found", "Resource not found.")
	}
	return id, ok
}

func positiveID(value string) (int64, bool) {
	id, err := strconv.ParseInt(value, 10, 64)
	return id, err == nil && id > 0 && strconv.FormatInt(id, 10) == value
}

func readJSON[T any](c *gin.Context) (*T, bool) {
	media, _, _ := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if media != "application/json" {
		web.Fail(c, http.StatusUnsupportedMediaType, "unsupported_media_type", "Send an application/json request body.")
		return nil, false
	}
	var input *T
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&input)
	if err == nil && input != nil {
		err = decoder.Decode(new(json.RawMessage))
		if errors.Is(err, io.EOF) {
			return input, true
		}
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		web.Fail(c, http.StatusRequestEntityTooLarge, "body_too_large", "The request body is too large.")
	} else {
		web.Fail(c, http.StatusBadRequest, "invalid_json", "Send a single JSON object with supported fields.")
	}
	return nil, false
}

type pagination struct {
	Number int64 `json:"number"`
	Size   int32 `json:"size"`
	Total  int64 `json:"total"`
}

func (p pagination) offset() int32 { return int32((p.Number - 1) * int64(p.Size)) }

func parsePagination(c *gin.Context) (pagination, bool) {
	number, pageOK := positiveID(c.DefaultQuery("page", "1"))
	size, sizeOK := positiveID(c.DefaultQuery("per_page", "30"))
	fields := make(invalidFields)
	if !sizeOK || size > 100 {
		fields["per_page"] = "Use a page size between 1 and 100."
	}
	if !pageOK || (sizeOK && number-1 > math.MaxInt32/size) {
		fields["page"] = "Use a supported positive page number."
	}
	if len(fields) != 0 {
		fail(c, fields)
		return pagination{}, false
	}
	return pagination{Number: number, Size: int32(size)}, true
}

func set[T any](target *T, value *T) {
	if value != nil {
		*target = *value
	}
}
