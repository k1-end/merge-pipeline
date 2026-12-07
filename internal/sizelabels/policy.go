package sizelabels

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/k1-end/merge-pipeline/internal/gitcatalog"
	"github.com/k1-end/merge-pipeline/internal/platform/database"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
	"github.com/riverqueue/river"
)

type Service struct {
	pool    *pgxpool.Pool
	queries *dbsql.Queries
	catalog *gitcatalog.Catalog
}

func New(pool *pgxpool.Pool, catalog *gitcatalog.Catalog) *Service {
	return &Service{pool: pool, queries: dbsql.New(pool), catalog: catalog}
}

type policyInput struct {
	Enabled *bool  `json:"enabled"`
	XS      *int64 `json:"xs_max"`
	S       *int64 `json:"s_max"`
	M       *int64 `json:"m_max"`
	L       *int64 `json:"l_max"`
}

func (s *Service) Register(api *gin.RouterGroup, queue *river.Client[pgx.Tx]) {
	api.GET("/size-labels", s.detail)
	api.PATCH("/size-labels", func(c *gin.Context) { s.edit(c, queue) })
	api.POST("/size-labels/relabel", func(c *gin.Context) { s.relabel(c, queue) })
}

func (s *Service) detail(c *gin.Context) {
	policy, err := s.queries.GetSizePolicy(c.Request.Context())
	if err != nil {
		sizeError(c, err)
		return
	}
	s.reply(c, policy)
}

func (s *Service) reply(c *gin.Context, policy dbsql.SizeLabelPolicy) {
	count, err := s.queries.CountAppliedSizes(c.Request.Context())
	if err != nil {
		sizeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"policy": gin.H{"revision": strconv.FormatInt(policy.Revision, 10), "enabled": policy.Enabled,
		"xs_max": policy.XsMax, "s_max": policy.SMax, "m_max": policy.MMax, "l_max": policy.LMax}, "counts": gin.H{"applied": count}})
}

func (s *Service) edit(c *gin.Context, queue *river.Client[pgx.Tx]) {
	var input policyInput
	if c.ShouldBindJSON(&input) != nil {
		sizeError(c, invalidPolicy{"enabled": "Enter valid size policy settings."})
		return
	}
	ctx := c.Request.Context()
	var updated dbsql.SizeLabelPolicy
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		current, err := q.LockSizePolicy(ctx)
		if err != nil {
			return err
		}
		params, err := input.params(current)
		if err != nil {
			return err
		}
		if params.Enabled == current.Enabled && params.XsMax == current.XsMax && params.SMax == current.SMax && params.MMax == current.MMax && params.LMax == current.LMax {
			updated = current
			return nil
		}
		updated, err = q.UpdateSizePolicy(ctx, params)
		if err != nil || !updated.Enabled {
			return err
		}
		_, err = enqueueBackfill(ctx, tx, queue, updated, true)
		if errors.Is(err, database.ErrWriteFenceClosed) {
			return nil
		}
		return err
	})
	if err != nil {
		sizeError(c, err)
		return
	}
	s.reply(c, updated)
}

func (p policyInput) params(current dbsql.SizeLabelPolicy) (dbsql.UpdateSizePolicyParams, error) {
	params := dbsql.UpdateSizePolicyParams{Enabled: current.Enabled, XsMax: current.XsMax, SMax: current.SMax, MMax: current.MMax, LMax: current.LMax}
	if p.Enabled != nil {
		params.Enabled = *p.Enabled
	}
	input := []*int64{p.XS, p.S, p.M, p.L}
	stored := []*int64{&params.XsMax, &params.SMax, &params.MMax, &params.LMax}
	fields := []string{"xs_max", "s_max", "m_max", "l_max"}
	validation := invalidPolicy{}
	var previous int64 = -1
	for i, value := range input {
		if value != nil {
			*stored[i] = *value
		}
		n := *stored[i]
		if n < 0 || n > 4294967295 {
			validation[fields[i]] = "Enter a whole number from 0 to 4,294,967,295."
		} else if n <= previous {
			validation[fields[i]] = fmt.Sprintf("Enter a limit greater than %s.", fields[i-1])
		}
		previous = n
	}
	if len(validation) != 0 {
		return params, validation
	}
	return params, nil
}

func (s *Service) relabel(c *gin.Context, queue *river.Client[pgx.Tx]) {
	id, err := s.EnqueueBackfill(c.Request.Context(), queue, true)
	if err != nil {
		sizeError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"job_id": strconv.FormatInt(id, 10)})
}

var errDisabled = errors.New("The size label policy is disabled.")

func (s *Service) EnqueueBackfill(ctx context.Context, queue *river.Client[pgx.Tx], force bool) (int64, error) {
	var id int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		policy, err := s.queries.WithTx(tx).ReadSizePolicyForWrite(ctx)
		if err != nil {
			return err
		}
		if !policy.Enabled {
			return errDisabled
		}
		id, err = enqueueBackfill(ctx, tx, queue, policy, force)
		return err
	})
	return id, err
}

type invalidPolicy map[string]string

func (invalidPolicy) Error() string { return "Check the highlighted fields." }

func sizeError(c *gin.Context, err error) {
	var invalid invalidPolicy
	switch {
	case errors.As(err, &invalid):
		c.AbortWithStatusJSON(http.StatusUnprocessableEntity, web.ErrorBody{Code: "validation_failed", Message: invalid.Error(), Fields: invalid})
	case errors.Is(err, database.ErrWriteFenceClosed):
		web.Fail(c, http.StatusConflict, "upstream_writes_fenced", err.Error())
	case errors.Is(err, errDisabled):
		web.Fail(c, http.StatusConflict, "size_labels_disabled", err.Error())
	default:
		web.Fail(c, http.StatusServiceUnavailable, "size_labels_unavailable", "The size label operation is unavailable.")
	}
}
