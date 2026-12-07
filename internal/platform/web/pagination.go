package web

import (
	"math"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

type Pagination struct {
	Number int64 `json:"number"`
	Size   int32 `json:"size"`
	Total  int64 `json:"total"`
}

func (p Pagination) Offset() int32 { return int32((p.Number - 1) * int64(p.Size)) }

func ParsePagination(c *gin.Context) (Pagination, bool) {
	numberRaw, sizeRaw := c.DefaultQuery("page", "1"), c.DefaultQuery("per_page", "30")
	number, numberErr := strconv.ParseInt(numberRaw, 10, 64)
	size, sizeErr := strconv.ParseInt(sizeRaw, 10, 64)
	fields := make(map[string]string)
	sizeValid := sizeErr == nil && size > 0 && strconv.FormatInt(size, 10) == sizeRaw
	if !sizeValid || size > 100 {
		fields["per_page"] = "Use a page size between 1 and 100."
	}
	if numberErr != nil || number <= 0 || strconv.FormatInt(number, 10) != numberRaw || (sizeValid && number-1 > math.MaxInt32/size) {
		fields["page"] = "Use a supported positive page number."
	}
	if len(fields) != 0 {
		c.AbortWithStatusJSON(http.StatusUnprocessableEntity, ErrorBody{Code: "validation_failed", Message: "Check the highlighted fields.", Fields: fields})
		return Pagination{}, false
	}
	return Pagination{Number: number, Size: int32(size)}, true
}
